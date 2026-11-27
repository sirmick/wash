package agentd

import (
	"context"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
)

// state sends Claude Code's run state as claude-agent-acp forwards it.
func (a *scriptedAdapter) state(s string) {
	_, _ = io.WriteString(a.out, `{"jsonrpc":"2.0","method":"_claude/sdkMessage","params":{"sessionId":"x","message":{"type":"system","subtype":"session_state_changed","state":"`+s+`"}}}`+"\n")
}

func newTurnSession(t *testing.T, key string) (*hosted, *scriptedAdapter) {
	t.Helper()
	withStateDir(t)
	reset()
	withState(t, 1)
	h := &hosted{key: key, agent: "claude", sessionID: "sess-" + key, cwd: t.TempDir(), idle: make(chan struct{}, 4)}
	a := newScriptedAdapter(t, h)
	bindTranscript(h.key, h.sessionID, h.record(), h.cwd, time.Now())
	h.register()
	return h, a
}

// waitRunning waits until the agent's run state has landed. A response
// overtakes the notifications before it (turnMu), so a test that sends a
// state and then ends the turn must wait in between; the real CLI reports
// running long before a turn's result.
func waitRunning(t *testing.T, h *hosted, want bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		h.mu.Lock()
		got := h.agentRunning
		h.mu.Unlock()
		if got == want {
			return
		}
	}
	t.Fatalf("agentRunning never became %t", want)
}

// A background task finishing wakes Claude Code into a turn of its own. A
// prompt sent into that turn is swallowed by the adapter (the Redoubt FMT1
// hang), so it is held until the agent says it is idle.
func TestPromptWaitsForTheAgentsOwnTurn(t *testing.T) {
	h, a := newTurnSession(t, "acp:own")

	a.state("running")
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "working" })
	if !h.isBusy() {
		t.Fatal("the agent's own turn does not count as busy")
	}
	if !h.submitPrompt(turn{text: "held"}) {
		t.Fatal("a prompt during the agent's own turn was sent rather than held")
	}
	a.none(t, 50*time.Millisecond)

	a.state("idle")
	p := a.next(t)
	if p.text != "held" {
		t.Fatalf("released prompt = %q", p.text)
	}
	a.end(p, "end_turn")
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "done" && r.Reason == "end_turn" })
	waitIdle(t, h)
}

// Claude Code reports running for Wash's own prompts too, and idle a moment
// after the prompt's answer. Neither opens a turn of the agent's, and the
// idle does not rewrite how Wash's turn ended.
func TestRunStateDuringOurTurnChangesNothing(t *testing.T) {
	h, a := newTurnSession(t, "acp:ours")

	h.submitPrompt(turn{text: "one"})
	p := a.next(t)
	a.state("running")
	waitRunning(t, h, true)
	a.end(p, "max_tokens")
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "done" && r.Reason == "max_tokens" })
	waitIdle(t, h)
	a.state("idle")
	time.Sleep(30 * time.Millisecond)
	r := waitRow(t, h.key, func(agentproto.Row) bool { return true })
	if r.State != "done" || r.Reason != "max_tokens" {
		t.Errorf("the idle after our turn rewrote its outcome: %+v", r)
	}
	if h.isBusy() {
		t.Error("busy after our turn and the idle")
	}
}

// A prompt typed between Wash's turn ending and the agent's idle waits for
// the idle rather than racing it.
func TestPromptBeforeTheIdleGoesAtTheIdle(t *testing.T) {
	h, a := newTurnSession(t, "acp:tail")

	h.submitPrompt(turn{text: "one"})
	p := a.next(t)
	a.state("running")
	waitRunning(t, h, true)
	a.end(p, "end_turn")
	waitIdle(t, h)
	if !h.submitPrompt(turn{text: "two"}) {
		t.Fatal("sent while the agent still reported running")
	}
	a.none(t, 30*time.Millisecond)
	a.state("idle")
	p2 := a.next(t)
	if p2.text != "two" {
		t.Fatalf("prompt = %q", p2.text)
	}
	a.end(p2, "end_turn")
	waitIdle(t, h)
}

// The idle that should follow Wash's turn never comes. That used to leave
// the session looking idle while every claim was refused, so queued mail
// never went and an interrupt found no turn (WASH-R25). After the grace
// it is the agent's own turn: busy, and an interrupt ends it so mail can go.
func TestRunningWithNoIdleAfterOurTurnBecomesItsOwnTurn(t *testing.T) {
	h, a := newTurnSession(t, "acp:noidle")
	oldGrace, oldCancel := trailingGrace, cancelDeadline
	trailingGrace, cancelDeadline = 30*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { trailingGrace, cancelDeadline = oldGrace, oldCancel })

	h.submitPrompt(turn{text: "one"})
	p := a.next(t)
	a.state("running")
	waitRunning(t, h, true)
	a.end(p, "end_turn")
	waitIdle(t, h)
	if h.claim() {
		t.Fatal("claimed while the agent still says running")
	}
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "working" })
	if !h.isBusy() {
		t.Fatal("a run with no idle after our turn is not counted as busy")
	}
	running, abandoned, _ := h.cancelTurn()
	if !running || !abandoned {
		t.Fatalf("cancelTurn = running %t abandoned %t, want both", running, abandoned)
	}
	if !h.claim() {
		t.Fatal("no claim after the interrupt: mail still cannot go")
	}
	h.release()
}

// The idle arriving inside the grace changes nothing: the row keeps how
// Wash's turn ended and no own turn opens later.
func TestIdleInsideTheGraceOpensNoTurn(t *testing.T) {
	h, a := newTurnSession(t, "acp:graceidle")
	old := trailingGrace
	trailingGrace = 40 * time.Millisecond
	t.Cleanup(func() { trailingGrace = old })

	h.submitPrompt(turn{text: "one"})
	p := a.next(t)
	a.state("running")
	waitRunning(t, h, true)
	a.end(p, "end_turn")
	waitIdle(t, h)
	a.state("idle")
	waitRunning(t, h, false)
	time.Sleep(80 * time.Millisecond)
	if h.isBusy() {
		t.Fatal("an own turn opened although the idle came in time")
	}
	if r := waitRow(t, h.key, func(agentproto.Row) bool { return true }); r.State != "done" {
		t.Fatalf("row = %+v, want done", r)
	}
}

// A cancel the agent never answers no longer wedges the session: after
// cancelDeadline Wash gives up the call, and the next prompt runs.
func TestUnansweredCancelAbandonsTheTurn(t *testing.T) {
	h, a := newTurnSession(t, "acp:hang")
	old := cancelDeadline
	cancelDeadline = 50 * time.Millisecond
	t.Cleanup(func() { cancelDeadline = old })

	h.submitPrompt(turn{text: "stuck"})
	p1 := a.next(t)
	running, abandoned, err := h.cancelTurn()
	if err != nil || !running || !abandoned {
		t.Fatalf("cancelTurn = %t %t %v, want running and abandoned", running, abandoned, err)
	}
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "done" && r.Reason == "cancelled" })
	waitIdle(t, h)
	waitForTranscriptWrites()
	found := false
	for _, e := range snapshot(h.key) {
		found = found || strings.HasPrefix(e.Text, "Wash stopped waiting for this turn")
	}
	if !found {
		t.Error("the transcript does not say the turn was abandoned")
	}

	if h.submitPrompt(turn{text: "next"}) {
		t.Fatal("the prompt after an abandoned turn was queued")
	}
	p2 := a.next(t)
	// The adapter answers the abandoned call late; nobody is waiting on it.
	a.end(p1, "cancelled")
	a.end(p2, "end_turn")
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "done" && r.Reason == "end_turn" })
	waitIdle(t, h)
}

// A cancel the agent answers in time is not abandoned.
func TestAnsweredCancelIsNotAbandoned(t *testing.T) {
	h, a := newTurnSession(t, "acp:ok")

	h.submitPrompt(turn{text: "one"})
	p := a.next(t)
	go func() {
		time.Sleep(20 * time.Millisecond)
		a.end(p, "cancelled")
	}()
	if _, abandoned, err := h.cancelTurn(); err != nil || abandoned {
		t.Fatalf("cancelTurn abandoned=%t err=%v", abandoned, err)
	}
	waitIdle(t, h)
}

// No turn, nothing to cancel.
func TestCancelWithNoTurn(t *testing.T) {
	h, _ := newTurnSession(t, "acp:none")
	if running, _, _ := h.cancelTurn(); running {
		t.Fatal("reported a turn on an idle session")
	}
}

// The agent's own turn that does not stop on a cancel is forgotten, so
// held prompts can go.
func TestUnansweredCancelForgetsTheAgentsOwnTurn(t *testing.T) {
	h, a := newTurnSession(t, "acp:ownhang")
	old := cancelDeadline
	cancelDeadline = 50 * time.Millisecond
	t.Cleanup(func() { cancelDeadline = old })

	a.state("running")
	waitRow(t, h.key, func(r agentproto.Row) bool { return r.State == "working" })
	if _, abandoned, _ := h.cancelTurn(); !abandoned {
		t.Fatal("the agent's own turn was not abandoned")
	}
	if h.isBusy() {
		t.Fatal("still busy after abandoning the agent's own turn")
	}
	if h.submitPrompt(turn{text: "go"}) {
		t.Fatal("held after the own turn was abandoned")
	}
	p := a.next(t)
	a.end(p, "end_turn")
	waitIdle(t, h)
}

func TestClaudeStateMetaKeepsWhatWasThere(t *testing.T) {
	in := map[string]any{"claudeCode": map[string]any{"options": map[string]any{"disallowedTools": []string{"Task"}}}}
	out := claudeStateMeta(in)
	cc := out["claudeCode"].(map[string]any)
	if !reflect.DeepEqual(cc["options"], in["claudeCode"].(map[string]any)["options"]) {
		t.Errorf("options lost: %v", cc)
	}
	if _, ok := in["claudeCode"].(map[string]any)["emitRawSDKMessages"]; ok {
		t.Error("the input was modified")
	}
	if cc["emitRawSDKMessages"] == nil {
		t.Error("no emitRawSDKMessages")
	}
	if claudeStateMeta(nil)["claudeCode"] == nil {
		t.Error("nil meta got nothing")
	}
}

// A chunk that arrives as its turn ends must not leave the row working:
// whichever write lands last, it publishes the decision made last.
func TestLateNarrationCannotResurrectAFinishedTurn(t *testing.T) {
	withStateDir(t)
	reset()
	withState(t, 1)
	h := &hosted{key: "acp:late", agent: "claude", sessionID: "sess-late", cwd: t.TempDir()}
	h.register()
	for range 200 {
		h.mu.Lock()
		h.turnLive = true
		h.mu.Unlock()
		done := make(chan struct{})
		go func() { h.narrated(); close(done) }()
		h.endTurn("done", "end_turn")
		<-done
		h.publishRow()
		r := waitRow(t, h.key, func(agentproto.Row) bool { return true })
		if r.State != "done" {
			t.Fatalf("row = %s after the turn ended", r.State)
		}
	}
}

// Everything a roster row shows is read under the session's lock, however
// many writers there are (run with -race).
func TestRowFieldsAreReadUnderTheSessionLock(t *testing.T) {
	withStateDir(t)
	reset()
	withState(t, 1)
	h := &hosted{key: "acp:rw", agent: "claude", sessionID: "sess-rw", cwd: t.TempDir()}
	h.register()
	// setUsage starts the usage-patch timer; it must not fire after the test.
	t.Cleanup(stopUsagePatches)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				switch (i + j) % 5 {
				case 0:
					h.setMode("plan")
				case 1:
					h.setYolo(j%2 == 0, "test")
				case 2:
					h.applyConfigs([]acp.ConfigOption{{ID: "model", CurrentValue: "m" + itoa(uint64(j))}})
				case 3:
					h.setDetached(j%2 == 0)
				default:
					h.setUsage(int64(j), 100)
				}
				h.publishRow()
			}
		}()
	}
	wg.Wait()
}

// A message typed mid-turn waits as a pending prompt the row lists by id
// and text. It can be dropped before it goes, or steered into the running
// turn where the adapter advertises steering; a steer the adapter cannot
// deliver (no turn of the adapter's running) goes back to the head of the
// queue and on as an ordinary prompt.
func TestPendingPromptsShowAndCanBeCancelledOrSteered(t *testing.T) {
	h, a := newTurnSession(t, "acp:steer")
	if _, err := h.client.Initialize(context.Background(), acp.ClientCapabilities{}, acp.Implementation{Name: "t", Version: "0"}); err != nil {
		t.Fatal(err)
	}
	h.submitPrompt(turn{text: "first"})
	p1 := a.next(t)
	h.submitPrompt(turn{text: "drop me"})
	h.submitPrompt(turn{text: "steer me"})
	r := waitRow(t, h.key, func(r agentproto.Row) bool { return len(r.Pending) == 2 })
	if !r.CanSteer || r.Pending[0].Text != "drop me" || r.Pending[1].Text != "steer me" || r.Pending[0].ID == "" {
		t.Fatalf("row = can_steer %t pending %+v", r.CanSteer, r.Pending)
	}

	if _, ok := h.takePending(r.Pending[0].ID); !ok {
		t.Fatal("could not drop the first pending prompt")
	}
	h.publishRow()
	waitRow(t, h.key, func(r agentproto.Row) bool { return len(r.Pending) == 1 })

	go h.steerPending(r.Pending[1].ID)
	var st promptSeen
	select {
	case st = <-a.steers:
	case <-time.After(2 * time.Second):
		t.Fatal("no steer reached the adapter")
	}
	if st.text != "steer me" {
		t.Fatalf("steered %q", st.text)
	}
	_, _ = io.WriteString(a.out, `{"jsonrpc":"2.0","id":`+st.id.String()+`,"result":{"outcome":"injected"}}`+"\n")
	waitRow(t, h.key, func(r agentproto.Row) bool { return len(r.Pending) == 0 })
	a.none(t, 50*time.Millisecond)
	a.end(p1, "end_turn")
	waitIdle(t, h)
	a.none(t, 50*time.Millisecond) // neither the dropped nor the steered prompt runs again

	// Steered with no turn of the adapter's own: it says promptRequired,
	// and the message goes as an ordinary prompt.
	h.submitPrompt(turn{text: "busy"})
	p2 := a.next(t)
	h.submitPrompt(turn{text: "later"})
	r = waitRow(t, h.key, func(r agentproto.Row) bool { return len(r.Pending) == 1 })
	go h.steerPending(r.Pending[0].ID)
	st = <-a.steers
	_, _ = io.WriteString(a.out, `{"jsonrpc":"2.0","id":`+st.id.String()+`,"result":{"outcome":"promptRequired","reason":"noRunningTurn"}}`+"\n")
	waitRow(t, h.key, func(r agentproto.Row) bool { return len(r.Pending) == 1 })
	a.end(p2, "end_turn")
	p3 := a.next(t)
	if p3.text != "later" {
		t.Fatalf("after promptRequired the prompt sent was %q", p3.text)
	}
	a.end(p3, "end_turn")
	waitIdle(t, h)
}
