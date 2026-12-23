// The ACP session host (docs/AGENT_APP.md §7, M3).
//
// agentd launches an adapter, owns the session, and answers what the agent
// asks. The permission request is the whole point: it lands in the *same*
// queue a terminal's request lands in (ask.go), so the sidebar renders it
// with no idea which tier produced it.
//
// Three properties, in order of importance:
//
//   - **Defer is still the floor.** Every failure — no policy, no desktop,
//     an expired question, a dead adapter — answers ACP's `cancelled`,
//     which hands the decision back to the agent. This host never invents
//     an allow, exactly as the terminal tier never did.
//   - **One rule language.** ACP describes a tool call in its own
//     vocabulary; §"toolRequest" translates it into the matcher's, so a
//     user's existing `Bash(git push*)` rule governs both tiers.
//   - **Liveness is a fact, not an inference.** We own the process, so a
//     session ends when it ends. The roster sweep stays as a backstop for
//     the terminal tier, not for this one.
package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// stderrTailBytes is how much of the adapter's stderr a session keeps for
// the moment it dies: enough for the stack trace's last lines or the
// "not logged in" it printed on the way out, small enough to sit on every
// session for its lifetime.
const stderrTailBytes = 2048

// hostedAskTTL bounds how long the agent waits on a human. Slightly longer
// than the queue's own ceiling so the queue's expiry is what fires, and the
// agent hears "cancelled" once rather than racing two deadlines.
//
// It tracks askHardTTL rather than askTTL because askTTL now pauses while
// no desktop is attached (§ask.go). Keeping this at askTTL+5s would put the
// backstop *inside* the pause and hand the agent a cancel at 35 seconds
// regardless — the exact behaviour the pause exists to remove.
const hostedAskTTL = askHardTTL + 5*time.Second

// reasonAskOff is the hosted tier's own defer reason, alongside ask.go's
// three. Kept distinct because it is the one refusal the user configured
// on purpose, and telling them "nobody answered" would be a lie.
const reasonAskOff = "ask_desktop off"

// hosted is one ACP session this process owns.
type hosted struct {
	sourceUnavailable string
	sourceBound       atomic.Bool
	memberEnv         []string
	// Immutable for the lifetime of this provider connection.
	capability      string
	workspaceMember bool
	sessionMeta     map[string]any
	// adapterInfo is how the adapter introduced itself at initialize:
	// its package name and version (adapter memory, reviewer contract).
	adapterInfo acp.Implementation
	// applied is what this adapter made of a workspace member's advisory
	// launch settings (reviewer enforcement, subagents); spawn records it
	// on the member with the settings it did not take.
	applied swarm.Applied
	// conn is the service connection, used to push transcript events to
	// the windows watching this session.
	conn *sdk.Conn
	// key is the roster key, "acp:<n>". Deliberately not shaped like the
	// terminal tier's "<instance>:<channel>" so the two can never collide.
	key   string
	agent string
	// connection, catalog and model are how it was launched (sessionLaunch).
	connection, catalog, model string
	selection                  *agentproto.LaunchSelection
	cwd                        string

	client *acp.Client
	// authMethods is what the adapter said it offers, kept only so a
	// failed session call can name them in its error.
	authMethods []acp.AuthMethod
	// sessionID is the agent's own id — what history stores and what
	// session/load resumes.
	sessionID string
	stop      func()

	// mu guards the fields from here to the lifecycle signals. It is a leaf
	// lock: nothing that takes another lock or talks to another subsystem
	// (the roster state, transcripts, the workspace store, the bus, the
	// journal) runs while it is held. Decide under it, act after it. The
	// roster state lock may take it (publishRow), never the reverse.
	mu sync.Mutex
	// used / size are the agent's context accounting; title is its own
	// name for the session. Both arrive as session/update variants that
	// nothing else consumes.
	used, size int64
	title      string
	// userTitle is the person's name for the session (session_admin.go).
	// It wins over title wherever the title is shown; title is kept so
	// clearing it falls back to the agent's own.
	userTitle string
	// modes are the agent's own approval presets, and mode is the one in
	// force. Changing it is ACP's answer to "stop asking me" — the AGENT's
	// setting, visible to it and reversible from either side, rather than a
	// blanket allow wash keeps to itself.
	modes []acp.SessionMode
	mode  string
	// yolo is HOST-side auto-approval: wash answers this session's
	// permission questions with "allow" rather than asking. Deliberately
	// separate from `mode` above, which is the agent's own setting —
	// visible to it and reversible from either side. This one is a blanket
	// allow wash keeps to itself, which is why it is per-session, off by
	// default, announced in the transcript every time it fires, and shown
	// on the roster row rather than hidden in a menu.
	//
	// It replaces ASKING, not deciding: an explicit deny rule still denies.
	// A standing "never let anything run rm -rf" is a decision the user
	// already made, and a convenience toggle must not quietly reverse it.
	yolo bool
	// showThinking is whether the transcript opens this session's thinking
	// by default: the catalog's choice for the model at launch, switched
	// from the Session menu after. Display only, held here rather than in
	// a window so every window showing the session agrees.
	showThinking bool
	// configs is the agent's generic settings block — model, reasoning
	// effort, plan mode, and whatever an adapter adds. One shape, so one
	// control renders all of them.
	configs []acp.ConfigOption
	// commands are the agent's own slash commands.
	commands []acp.AvailableCommand
	// toolKinds retains the kind from a tool's opening notification. ACP
	// completion updates commonly omit it; without this, completed reads
	// would be mistaken for mutations and needlessly invalidate Git.
	toolKinds map[string]string
	// detached means no window is pointing at this session. It keeps
	// running; the roster row is how the user gets back to it.
	detached bool
	// tail is the adapter's last stderr bytes (see stderrTail).
	tail []byte
	// rowState and rowReason are the roster state this session has decided
	// on. Every roster write reads them (publishRow), so the latest decision
	// wins however the writes interleave: the response that ends a turn can
	// overtake the tail of that turn's own session/update stream, and a late
	// chunk's write must not put a finished row back to working.
	rowState, rowReason string
	// turnLive is a prompt of Wash's in flight. Working is only inferred
	// from narration while a turn is open: late chunks still land in the
	// transcript, they no longer claim the agent is busy.
	turnLive bool
	// agentRunning is the agent's own run state, as Claude Code reports it;
	// ownTurn is a turn it started itself, with no prompt of Wash's open
	// (agent_turn.go). turnEnd closes when the current turn, either kind, is
	// over; turnAbort gives up Wash's session/prompt call and turnMail is
	// the mail it carries.
	agentRunning bool
	ownTurn      bool
	// trailing is a check armed when Wash's turn ends while the agent
	// still says running (trailingRunLocked).
	trailing  *time.Timer
	turnEnd   chan struct{}
	turnAbort context.CancelFunc
	turnMail  []string
	// interrupted marks a cancel the orchestrator asked for: the turn ends
	// as a normal one and the member stays available, rather than being
	// paused like a turn the human stopped. abandoned marks a turn Wash
	// stopped waiting for (cancelTurn).
	interrupted, abandoned bool
	// Transient activity, never inferred from a saved transcript.
	// Concurrent tools stay active until each reports completion.
	activityPhase string
	activityTools map[string]string
	activityAsks  int
	// bgTasks is the background work the adapter reported still running
	// (background.go), by task id.
	bgTasks map[string]string
	// pending are prompts typed while a turn was open, in order. They run
	// one after another when the turn ends — messenger semantics — rather
	// than as concurrent session/prompt calls, which the protocol does not
	// allow.
	pending []turn
	// A controller can send one last message as a fresh run takes over.
	// Route it to the replacement instead of stranding it on the old queue.
	replacement *hosted
	// extraRoots are folders allowed beyond cwd (roots.go).
	extraRoots []string

	// Lock-free lifecycle signals, read by the exit watcher, dispatch and
	// the supervisor. closing is set the moment retire starts, before the
	// adapter is killed, so the exit watcher can tell "we ended it" from
	// "it died". heard is when the agent last sent anything (unix ms).
	closing      atomic.Bool
	sessionReady atomic.Bool
	unprompted   atomic.Bool // true only between session/new and the first turn
	switching    atomic.Bool // reserved for an access-program change
	staging      atomic.Bool // ignore history replay while reopening a live conversation
	heard        atomic.Int64
	// pid is the adapter's process (workspace_supervisor.go).
	pid int
	// stderrDone closes when the adapter's stderr reader has drained. The
	// exit watcher wakes on stdout closing, which routinely beats the last
	// stderr line — the crash reason — through the pipe.
	stderrDone chan struct{}
	// exited is closed when watchExit has finished its cleanup, and idle
	// receives one value each time the turn goroutine returns. Both nil in
	// production (nothing waits); tests set them so they can wait for the
	// goroutines rather than poll their side effects — and so nothing of a
	// test's session outlives the test.
	exited chan struct{}
	idle   chan struct{}
	// mcp are the MCP servers this session was opened with (agents.json).
	// Held so a RESUME offers the same set: session/load takes the list
	// too, and a resumed session that silently lost its tools is worse
	// than one that never had them.
	mcp []acp.McpServer
}

// turn is one submitted prompt: what was typed, plus whatever was attached
// to it. Attachments ride WITH the text rather than as a prompt of their
// own — a screenshot with "what is wrong here?" is one message, and
// splitting it into two turns would make the agent answer the first
// without the second.
type turn struct {
	// Preparation and report share the same turn reservation. Only a
	// successful preparation proceeds to follow. finished runs once.
	finished func(string)
	follow   *turn
	// id names a turn while it waits in pending, for cancel and steer.
	id          string
	origin      string
	displayText string
	mailIDs     []string
	text        string
	blocks      []acp.ContentBlock
}

// empty reports a turn with nothing in it, which is what the queue drain
// stops on.
func (t turn) empty() bool { return t.text == "" && len(t.blocks) == 0 }

// submitPrompt is the one entry for a prompt on a live session. Inside a
// turn it is queued and the row says so; otherwise it claims the turn
// under the lock and runs. Claiming here — not in beginTurn — is what
// stops two prompts arriving in the same instant from both seeing a
// closed turn and both starting one.
//
// A prompt is also held while the agent is running a turn of its own, and
// goes when the agent says it is idle (agent_turn.go).
func (h *hosted) submitPrompt(t turn) (queued bool) {
	h.mu.Lock()
	if next := h.replacement; next != nil {
		h.mu.Unlock()
		return next.submitPrompt(t)
	}
	if h.turnLive || h.agentRunning {
		if t.id == "" {
			t.id = pendingID()
		}
		h.pending = append(h.pending, t)
		n := len(h.pending)
		h.mu.Unlock()
		log.Printf("agentd: acp prompt queued key=%s queued=%d", h.key, n)
		h.publishRow()
		return true
	}
	h.turnLive = true
	h.mu.Unlock()
	h.run(t)
	return false
}

// claim reserves the next turn for a caller that is about to fill it
// (workspace dispatch). Refused while a turn is open or the agent is
// running one of its own: a prompt sent into that is swallowed
// (agent_turn.go).
func (h *hosted) claim() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.turnLive || h.agentRunning {
		return false
	}
	h.turnLive = true
	return true
}

// release gives back a claim that found nothing to send. A prompt typed
// meanwhile was queued behind the claim, and runs now.
func (h *hosted) release() {
	h.mu.Lock()
	var next turn
	if len(h.pending) > 0 {
		next, h.pending = h.pending[0], h.pending[1:]
	} else {
		h.turnLive = false
		h.trailingRunLocked()
	}
	h.mu.Unlock()
	if !next.empty() {
		h.run(next)
	}
}

// isBusy is busy for a caller not holding mu.
func (h *hosted) isBusy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.busy()
}

// run runs a claimed turn and the queued prompts after it.
func (h *hosted) run(t turn) {
	go func() {
		if h.idle != nil {
			defer func() { h.idle <- struct{}{} }()
		}
		for next := t; !next.empty(); {
			next = promptHosted(h, next)
		}
	}()
}

// beginTurn opens a turn: narration counts as "working" from here. abort
// gives up this prompt's call (cancelTurn).
func (h *hosted) beginTurn(t turn, abort context.CancelFunc) {
	h.unprompted.Store(false)
	h.mu.Lock()
	h.turnLive = true
	if h.turnEnd == nil {
		h.turnEnd = make(chan struct{})
	}
	h.turnAbort = abort
	h.turnMail = t.mailIDs
	h.heard.Store(time.Now().UnixMilli())
	h.activityPhase = "working"
	h.activityTools = map[string]string{}
	h.rowState, h.rowReason = "working", ""
	h.mu.Unlock()
	h.publishRow()
}

// endTurn closes a turn and records how it ended. The decision is made
// under mu, so a SessionUpdate racing this either runs entirely before
// (and is overwritten here) or sees a closed turn; publishRow then paints
// whatever was decided last.
//
// It returns the next queued prompt, if the turn ended in a way that
// should run one: a turn that finished normally hands over to the next
// message with the turn still claimed (so nothing can slip in between,
// and the row does not flash done→working). A turn that failed or was
// stopped drops the queue — the error would repeat, and Stop means stop
// — and the transcript lists what was dropped so nothing typed is lost
// from view.
func (h *hosted) endTurn(state, reason string) (next turn) {
	h.mu.Lock()
	clean := state == "done" && reason != "cancelled"
	if clean && len(h.pending) > 0 {
		next, h.pending = h.pending[0], h.pending[1:]
		h.rowState, h.rowReason = "working", ""
		h.mu.Unlock()
		h.publishRow()
		return next
	}
	dropped := h.pending
	h.pending = nil
	wasLive := h.turnLive
	h.turnLive = false
	h.turnAbort, h.turnMail = nil, nil
	if h.turnEnd != nil && !h.ownTurn {
		close(h.turnEnd)
		h.turnEnd = nil
	}
	h.rowState, h.rowReason = state, reason
	h.trailingRunLocked()
	h.mu.Unlock()

	flushTranscript(h.key)
	h.publishRow()
	if wasLive {
		switch {
		case state == "done":
			h.journal("agent.turn", "turn done")
		case reason == "cancelled":
			h.journal("agent.turn", "turn stopped")
		case state == "failed":
			h.journal("agent.turn", "turn failed: "+reason)
		}
	}
	if len(dropped) > 0 {
		why := "the error"
		if reason == "cancelled" {
			why = "Stop"
		}
		text := "Dropped " + itoa(uint64(len(dropped))) + " queued prompt(s) after " + why + ":"
		for _, d := range dropped {
			text += "\n> " + strings.ReplaceAll(d.text, "\n", "\n> ")
		}
		log.Printf("agentd: acp prompts dropped key=%s n=%d reason=%s", h.key, len(dropped), reason)
		h.note(text)
	}
	return turn{}
}

// narrated reports that the agent said or did something. It only moves the
// row to working inside an open turn.
func (h *hosted) narrated() {
	h.mu.Lock()
	busy := h.busy()
	if busy {
		h.rowState, h.rowReason = "working", ""
	}
	h.mu.Unlock()
	if busy {
		h.publishRow()
	}
}

// hostedMu guards the registry only: which sessions exist, by key. A
// session's own state is under its hosted.mu, and no session's lock is
// taken while this one is held.
var (
	hostedMu  sync.Mutex
	hostedAll = map[string]*hosted{}
	hostedSeq uint64
)

// claimDetached atomically reserves a detached session for one reattach.
// Browser dblclick dispatches two click events before its dblclick event;
// frontend guards improve the interaction, but this service is the final
// authority that prevents two Agent windows from being spawned.
func claimDetached(key string) *hosted {
	h := lookupHosted(key)
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.detached {
		return nil
	}
	h.detached = false
	return h
}

// restoreDetached makes a failed reattach actionable again in the rail.
func restoreDetached(key string) {
	if h := lookupHosted(key); h != nil {
		h.setDetached(true)
	}
}

// setDetached records whether a window is pointing at this session.
func (h *hosted) setDetached(on bool) {
	h.mu.Lock()
	h.detached = on
	h.mu.Unlock()
	h.publishRow()
}

// register puts a started session in the registry and on the roster.
func (h *hosted) register() {
	hostedMu.Lock()
	hostedAll[h.key] = h
	hostedMu.Unlock()
	h.setState("running", "")
	h.journal("agent.start", h.agent+" started in "+dirLabel(h.cwd))
}

// journal notes a fact about this session in the router's activity
// journal (docs/COMMANDER.md §3.2): one line and the way back — resume by
// session id, or focus by roster key while it runs. A note the router
// refuses is its concern; here it is fire-and-forget.
func (h *hosted) journal(kind, line string) {
	if h.conn == nil {
		return
	}
	sid, title := h.sessionID, h.shownTitle()
	_ = noteActivity(h.conn, wire.EvtActivityNote{
		Kind: kind, Title: title, Line: line,
		Ref:    map[string]any{"session_id": sid, "row_key": h.key},
		Intent: &wire.ActivityIntent{Kind: "resume", SessionID: sid, RowKey: h.key},
	})
}

// noteActivity is the journal seam: the test that guards journal's lock
// discipline captures notes here instead of needing a live connection.
var noteActivity = func(c *sdk.Conn, n wire.EvtActivityNote) error { return c.Note(n) }

// retire ends a session: off the roster, out of the registry, adapter
// stopped. Safe to call twice.
//
// "Ends" means everything the session owns, in this order:
//
//  1. its pending questions — answered cancelled toward the agent while
//     it can still hear, and off every rail that was showing them;
//  2. the adapter, as a process group, so an `npx` wrapper's node child
//     does not outlive the adapter it wrapped;
//  3. the terminals it created, which have no agent left to release them.
//
// Killing only the adapter (what this did before) left the rail asking a
// question for a dead session, "Always allow" writing a rule for it, and
// any `sleep 600` the agent had started still running with its channel
// mounted in a transcript nobody could act on.
func (h *hosted) retire() {
	hostedMu.Lock()
	_, live := hostedAll[h.key]
	delete(hostedAll, h.key)
	hostedMu.Unlock()
	if !live {
		return
	}
	h.closing.Store(true)
	if workspaces != nil {
		workspaces.retired(h)
	}
	h.journal("agent.end", "session ended")
	h.releaseOwned(ReasonSessionEnded)
	forgetTranscriptWatchers(h.key)
	// Seal the history entry before the events are freed: the count comes
	// from the in-memory transcript, which is about to go.
	h.noteSession("ended", time.Now())
	// The conversation is on disk, so it no longer has to be held in
	// memory. Nothing used to free these: `trans` grew for the router's
	// lifetime, which on a long-lived box is every transcript it ever saw.
	releaseTranscript(h.key)
	now := time.Now()
	mutateState(func(s *agentproto.State) {
		delete(rows, h.key)
		s.Rows = publish(now)
		s.Recent = publishHistory()
	})
	saveHistory()
	log.Printf("agentd: acp session ended key=%s agent=%s session=%s", h.key, h.agent, h.sessionID)
}

// stderrTail is an io.Writer that keeps the last stderrTailBytes of what
// the adapter wrote to stderr.
func (h *hosted) stderrTail() *tailWriter { return &tailWriter{h: h} }

type tailWriter struct{ h *hosted }

func (w *tailWriter) Write(p []byte) (int, error) {
	w.h.mu.Lock()
	w.h.tail = append(w.h.tail, p...)
	if over := len(w.h.tail) - stderrTailBytes; over > 0 {
		w.h.tail = append([]byte(nil), w.h.tail[over:]...)
	}
	w.h.mu.Unlock()
	return len(p), nil
}

// stderrText is the kept tail, trimmed for a transcript note.
// stderrGrace bounds the wait for a dying adapter's last words. Short: an
// adapter whose stderr is held open by a child it left behind must not
// hold the exit — the row still turns red, only the reason is missing.
var stderrGrace = 2 * time.Second

// awaitStderr waits for the stderr reader to finish, so the tail read after
// it holds the line that explains the exit. Without it agentd logged
// stderr="" and the transcript note said only "the agent exited", while the
// adapter's "fatal: token expired" arrived a moment later.
func (h *hosted) awaitStderr() {
	if h.stderrDone == nil {
		return
	}
	t := time.NewTimer(stderrGrace)
	defer t.Stop()
	select {
	case <-h.stderrDone:
	case <-t.C:
	}
}

func (h *hosted) stderrText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.TrimSpace(string(h.tail))
}

// watchExit is the per-session goroutine that turns an adapter exit into
// a fact the desktop can see. Nothing used to select on client.Done()
// outside acpterm: a crashed adapter kept its roster row and its
// idle-hold, its pending question outlived it, and the next prompt failed
// with nothing on screen to say why.
//
// On exit — unless retire already claimed the session, in which case the
// exit is ours — the row goes to failed/exited (it lingers on the roster
// for the sweep's dropAfter, then goes), the transcript gets a note with
// the reason and the adapter's last stderr lines, the pending asks are
// cancelled and the terminals closed, and the session leaves the
// registry. The HISTORY entry and the transcript file are kept as they
// are, so the row in History remains something to resume.
func (h *hosted) watchExit() {
	if h.exited != nil {
		defer close(h.exited)
	}
	if h.client == nil {
		return
	}
	<-h.client.Done()
	if h.closing.Load() {
		return
	}
	hostedMu.Lock()
	live := hostedAll[h.key] == h
	if live {
		delete(hostedAll, h.key)
	}
	hostedMu.Unlock()
	if !live {
		return
	}
	h.closing.Store(true)
	err := h.client.Err()
	h.awaitStderr()
	tail := h.stderrText()
	log.Printf("agentd: acp adapter exited key=%s agent=%s session=%s err=%v stderr=%q",
		h.key, h.agent, h.sessionID, err, truncate([]byte(tail), 300))

	// The row first, so the status line changes colour before the note
	// lands; then the note, which is what explains the colour.
	if workspaces != nil {
		_ = workspaces.store.TurnEnded(h.sessionID, nil, true)
		workspaces.signal()
	}
	h.endTurn("failed", "exited")
	text := "The agent exited unexpectedly"
	if err != nil && err != acp.ErrClosed {
		text += " (" + err.Error() + ")"
	}
	text += "."
	if tail != "" {
		text += "\n\nIts last output:\n```\n" + tail + "\n```"
	}
	text += "\n\nThis session can be reopened from History."
	h.note(text)

	h.releaseOwned(ReasonAgentExited)
	h.noteSession("exited", time.Now())
	releaseTranscript(h.key)
	mutateState(func(s *agentproto.State) {
		s.Recent = publishHistory()
	})
	saveHistory()
}

// releaseOwned cancels the session's questions, stops its adapter and
// closes its terminals — the part of ending a session that is the same
// whether a human ended it or the adapter died under it.
func (h *hosted) releaseOwned(why string) {
	if n := cancelAsksFor(h.key, why); n > 0 {
		log.Printf("agentd: acp session %s key=%s asks_cancelled=%d", why, h.key, n)
	}
	cancelQuestionsFor(h.key, why)
	if h.stop != nil {
		h.stop()
	}
	if n := closeTerminalsFor(h.key, why); n > 0 {
		log.Printf("agentd: acp session %s key=%s terminals_closed=%d", why, h.key, n)
	}
}

// stopAllHosted is the shutdown sweep, registered with sdk.OnTerminate:
// when agentd itself goes down — the router's SIGTERM, or its connection
// closing under us — every adapter it launched and every terminal those
// adapters opened go with it. Without this they orphan to PID 1: the
// adapter keeps its stdio to a dead process and its node children keep
// running, which is the child-process leak class the audit already cost
// us once (docs/CORE_AUDIT.md).
func stopAllHosted() {
	stopUsagePatches()
	stopPreviewPatches()
	hostedMu.Lock()
	all := make([]*hosted, 0, len(hostedAll))
	for _, h := range hostedAll {
		all = append(all, h)
	}
	hostedMu.Unlock()
	for _, h := range all {
		h.closing.Store(true)
		if h.stop != nil {
			h.stop()
		}
		log.Printf("agentd: acp session stopped on shutdown key=%s agent=%s session=%s", h.key, h.agent, h.sessionID)
	}
	closeAllTerminals("agentd shutting down")
}

// setState decides this session's roster state and publishes it. Same
// wire states the terminal tier publishes, so the sidebar cannot tell the
// tiers apart — which is the M3 acceptance criterion.
func (h *hosted) setState(state, reason string) {
	h.mu.Lock()
	h.rowState, h.rowReason = state, reason
	h.mu.Unlock()
	h.publishRow()
}

// rowSnapshot is what a roster row says about this session, read in one
// go under mu. Slices are copied, not aliased: a published row outlives
// this call, and a later append would rewrite it from under its readers.
type rowSnapshot struct {
	state, reason     string
	detached, yolo    bool
	showThinking      bool
	queued            int
	pending           []agentproto.PendingPrompt
	canSteer          bool
	used, size        int64
	title, agentTitle string
	mode              string
	modes             []acp.SessionMode
	configs           []acp.ConfigOption
	commands          []acp.AvailableCommand
	background        string
	roots             []string
}

func (h *hosted) snapshot() rowSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return rowSnapshot{
		state: h.rowState, reason: h.rowReason,
		detached: h.detached, yolo: h.yolo,
		showThinking: h.showThinking,
		queued:       len(h.pending),
		pending:      pendingView(h.pending),
		canSteer:     h.client != nil && h.client.CanSteer(),
		used:         h.used, size: h.size,
		title: h.shownTitleLocked(), agentTitle: h.title,
		mode:       h.mode,
		modes:      append([]acp.SessionMode(nil), h.modes...),
		configs:    append([]acp.ConfigOption(nil), h.configs...),
		commands:   append([]acp.AvailableCommand(nil), h.commands...),
		background: backgroundLabel(h.bgTasks),
		roots:      append([]string(nil), h.extraRoots...),
	}
}

// publishRow writes this session's roster row from its current state. The
// snapshot is taken inside the roster lock, so of two racing writes the
// later one publishes the later decision. A session with no state yet
// (not registered) or being ended has no row to write.
func (h *hosted) publishRow() {
	now := time.Now()
	var wantGit, state string
	var changed bool
	mutateStateIf(func(s *agentproto.State) bool {
		snap := h.snapshot()
		state = snap.state
		r := rows[h.key]
		if r == nil {
			// A session being ended has had its row deleted by retire;
			// the turn it killed then reports "failed" through endTurn
			// and used to put the row straight back, where it lingered
			// until the sweep. Ended is ended.
			if snap.state == "" || h.closing.Load() {
				return false
			}
			r = &row{}
			rows[h.key] = r
		}
		before := r.Row
		if r.State != snap.state || r.Reason != snap.reason {
			r.stateSince = now
			changed = true
		}
		r.lastSeen = now
		r.Stale = false
		r.Key = h.key
		r.Agent = h.agent
		r.State, r.Reason = snap.state, snap.reason
		r.SessionID = h.sessionID
		r.Detached = snap.detached
		r.Queued = snap.queued
		r.Pending = snap.pending
		r.CanSteer = snap.canSteer
		r.Used, r.Size = snap.used, snap.size
		r.Title = snap.title
		r.Mode, r.Modes = snap.mode, publicModes(snap.modes)
		r.Yolo = snap.yolo
		r.ShowThinking = snap.showThinking
		r.Configs = publicConfigs(snap.configs)
		r.DaybreakBlue = h.daybreakState(snap.configs, s.Adapters)
		if h.selection != nil {
			if a, ok := adapterByID(h.agent); ok && a.driver != nil {
				a.driver.Decorate(*h.selection, r.Configs)
			}
		}
		r.Commands = publicCommands(snap.commands)
		r.Background = snap.background
		r.Roots = snap.roots
		if h.cwd != "" && h.cwd != r.Cwd {
			r.Cwd = h.cwd
			r.Dir = dirLabel(h.cwd)
			r.Branch, r.Dirty = "", false
			wantGit = h.cwd
		}
		remembered := rememberSession(h.record(), h.sessionID, h.cwd, snap.agentTitle, now)
		if remembered {
			historyDirty = true
		}
		// Publish only what moved. Narration re-asserts an unchanged row
		// several times a second during a turn; rebuilding the roster and
		// the whole session history for each of those, and then putting
		// it on the wire, is the Interactive flood this guards.
		moved := !sameRow(before, r.Row)
		if moved {
			s.Rows = publish(now)
		}
		if remembered {
			s.Recent = publishHistory()
		}
		changed = moved
		return moved || remembered
	})
	if changed {
		log.Printf("agentd: acp row key=%s agent=%s state=%s session=%s dir=%s",
			h.key, h.agent, state, h.sessionID, dirLabel(h.cwd))
		// Persist on every state change. Waiting for the session to end
		// meant a detached session — or a reboot — was never remembered.
		saveHistorySoon()
	}
	if wantGit != "" {
		go resolveGit(wantGit)
	}
}

// applyModes records what the agent will let us switch between.
func (h *hosted) applyModes(m acp.SessionModes) {
	h.mu.Lock()
	h.modes = m.AvailableModes
	if m.CurrentModeID != "" {
		h.mode = m.CurrentModeID
	}
	h.mu.Unlock()
}

// setMode records the mode in force and publishes it.
func (h *hosted) setMode(mode string) {
	h.mu.Lock()
	h.mode = mode
	h.mu.Unlock()
	h.publishRow()
}

// applyConfigs records the agent's settings block. The agent's answer is
// authoritative: setting one option can change another (a model that does
// not support an effort level resets it), so a set replaces the whole
// list rather than patching one entry.
//
// A value that changed is logged with what it was: an adapter may move a
// setting on its own (a model swapped after launch was the shakedown's
// finding 3), and this is the line that says when it happened.
func (h *hosted) applyConfigs(in []acp.ConfigOption) {
	if len(in) == 0 {
		return
	}
	h.mu.Lock()
	before := map[string]string{}
	for _, o := range h.configs {
		before[o.ID] = o.CurrentValue
	}
	h.configs = in
	h.mu.Unlock()
	for _, o := range in {
		if was, seen := before[o.ID]; seen && was != o.CurrentValue {
			log.Printf("agentd: acp config changed key=%s %s=%s was=%s", h.key, o.ID, o.CurrentValue, was)
		}
	}
	h.publishRow()
}

// configsSnapshot is the agent's settings block as it stands.
func (h *hosted) configsSnapshot() []acp.ConfigOption {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]acp.ConfigOption(nil), h.configs...)
}

// autoApproved is whether host-side auto-approval (yolo) is on.
func (h *hosted) autoApproved() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.yolo
}

// shownTitle is the title every surface renders: the person's name for
// the session when they gave one, else the agent's own.
func (h *hosted) shownTitle() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shownTitleLocked()
}

func (h *hosted) shownTitleLocked() string {
	if h.userTitle != "" {
		return h.userTitle
	}
	return h.title
}

// sameRow reports whether two published rows say the same thing.
//
// SinceMS is excluded deliberately: it is derived from the clock at
// publish time, so two otherwise identical rows always differ by a few
// milliseconds. Comparing it would defeat every dedupe — which is also
// why the elapsed clock is refreshed by the 10s sweep rather than by
// whatever happens to touch a row next.
func sameRow(a, b agentproto.Row) bool {
	a.SinceMS, b.SinceMS = 0, 0
	return reflect.DeepEqual(a, b)
}

// ---- acp.SessionHandler ----

// SessionUpdate maps the agent's narration onto the roster. The transcript
// consumes the same notifications in M4; this milestone renders none of
// them, which is what makes it testable without a frontend.
func (h *hosted) SessionUpdate(_ context.Context, n acp.SessionNotification) {
	if h.staging.Load() {
		return
	}
	h.heard.Store(time.Now().UnixMilli())
	h.observeWorkspaceActivity(n.Update)
	// The transcript first: it is what the app renders, and it must record
	// what the agent said even for variants the roster ignores.
	if h.conn != nil {
		for _, e := range appendUpdate(h.key, n.Update, time.Now()) {
			pushEvent(h.conn, h.key, e)
		}
		if n.Update.SessionUpdate == acp.UpdateAgentMessageChunk {
			queuePreviewPatch(h.key)
		}
	}

	switch n.Update.SessionUpdate {
	case acp.UpdateAgentMessageChunk, acp.UpdateAgentThoughtChunk, acp.UpdatePlan:
		// Anything the agent says or does means it is working — but only
		// while a turn is open. A response can overtake the tail of its
		// own notification stream, so an unconditional write here left
		// finished sessions stuck on "working…" (see rowState).
		h.narrated()
	case acp.UpdateToolCall, acp.UpdateToolCallUpdate:
		h.narrated()
		if h.toolMayChangeCheckout(n.Update) {
			refreshGitAfterTool(h.cwd)
		}
		if n.Update.Title != "" && (n.Update.Status == acp.ToolStatusCompleted || n.Update.Status == acp.ToolStatusFailed) {
			h.journal("agent.tool", n.Update.Title+" — "+string(n.Update.Status))
		}
	case acp.UpdateUsage:
		if n.Update.Size > 0 || n.Update.Used > 0 {
			h.setUsage(n.Update.Used, n.Update.Size)
		}

	case updateAsyncTaskSpawned, updateAsyncTaskState, updateAsyncTaskProgress:
		h.trackAsyncTask(n.Update.Raw)

	case acp.UpdateCurrentMode:
		// The agent can change its own mode (a slash command, its own
		// policy), so the UI follows the wire rather than assuming the
		// last set_mode stuck.
		if n.Update.ModeID != "" {
			h.setMode(n.Update.ModeID)
		}

	case acp.UpdateConfigOption:
		// The agent changed a setting itself; follow the wire.
		if len(n.Update.ConfigOptions) > 0 {
			h.applyConfigs(n.Update.ConfigOptions)
		}

	case acp.UpdateAvailableCommands:
		h.mu.Lock()
		h.commands = n.Update.AvailableCommands
		h.mu.Unlock()
		h.publishRow()

	case acp.UpdateSessionInfo:
		// The agent names its own session once it works out what the work
		// is — which is the summary a human would otherwise have to write.
		// Nothing extra is asked of any model for this; it arrives.
		// FIRST title wins. Verified against codex-acp 1.1.9 that it does
		// not re-title on later turns — but an adapter that did would
		// otherwise rename the window and the history entry after every
		// exchange, which is precisely what makes a name useless. The
		// session is named for what it set out to do.
		h.mu.Lock()
		fresh := h.title == "" && n.Update.Title != ""
		if fresh {
			h.title = n.Update.Title
		}
		h.mu.Unlock()
		if fresh {
			h.publishRow()
			// Remembered immediately: a title that only reached the
			// history when the session ended would be missing from
			// exactly the sessions you most want to find again.
			mutateState(func(s *agentproto.State) {
				if rememberSession(h.record(), h.sessionID, h.cwd, n.Update.Title, time.Now()) {
					historyDirty = true
				}
				s.Recent = publishHistory()
			})
			saveHistorySoon()
		}

	case "":
		// A variant that did not decode. Logged rather than dropped: on a
		// protocol under active development this is the early warning
		// that a payload shape moved (AGENT_APP.md §12b).
		log.Printf("agentd: acp update undecoded key=%s raw=%s", h.key, truncate(n.Update.Raw, 200))
	}
}

func (h *hosted) toolMayChangeCheckout(u acp.SessionUpdate) bool {
	kind := u.Kind
	h.mu.Lock()
	if h.toolKinds == nil {
		h.toolKinds = map[string]string{}
	}
	if u.ToolCallID != "" {
		if kind != "" {
			h.toolKinds[u.ToolCallID] = kind
		} else {
			kind = h.toolKinds[u.ToolCallID]
		}
	}
	terminal := u.Status == acp.ToolStatusCompleted || u.Status == acp.ToolStatusFailed
	if terminal && u.ToolCallID != "" {
		delete(h.toolKinds, u.ToolCallID)
	}
	h.mu.Unlock()

	if !terminal {
		return false
	}
	switch kind {
	case acp.ToolKindRead, acp.ToolKindSearch, acp.ToolKindFetch, acp.ToolKindThink:
		return false
	default:
		// A completion with no known opening event is conservatively treated
		// like execute/edit: failed tools can still leave partial changes.
		return true
	}
}

// RequestPermission is the reason this file exists.
//
// Order: policy first (an allow/deny rule answers without troubling
// anyone), then the human via the shared queue, then defer. The agent is
// blocked throughout, which is why every branch below terminates.
func (h *hosted) RequestPermission(ctx context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	pol := hostedPolicy()
	preq := toolRequest(req.ToolCall, h.cwd)
	sourceCall, trustedSource := h.sourcePermissionCall(req.ToolCall)
	if trustedSource {
		preq = toolRequest(sourceTool(sourceCall), h.cwd)
	}
	_, _, wpol := workspaceApprovalPolicy(h.sessionID)
	res, scope := decideWithWorkspace(pol, wpol, preq)
	// Leaving plan mode is the orchestrator's decision, not the member's:
	// under auto-approval wash would otherwise pick the adapter's first
	// "allow", which on claude-agent-acp 0.81.1 can clear the member's
	// context and switch it to auto or bypass mode. Checked before every
	// rule and before yolo, so neither can grant it.
	//
	// claude-agent-acp answers that refusal with deny+interrupt, which ends
	// the turn; it offers no refusal that lets the turn go on. So the stop is
	// marked as one wash asked for (the member stays available and its mail
	// counts as delivered, rather than paused and "uncertain"), and wash
	// hands the plan in the request to the orchestrator itself.
	if h.workspaceMember && req.ToolCall.Kind == acp.ToolKindSwitchMode {
		log.Printf("agentd: acp decide key=%s tool=%s decision=deny reason=plan-exit-is-orchestrators", h.key, preq.ToolName)
		h.decision(DecisionDeny, "leaving plan mode is the orchestrator's call; wash sent it your plan", preq.ToolName, "")
		h.mu.Lock()
		h.interrupted = true
		h.mu.Unlock()
		var in struct {
			Plan string `json:"plan"`
		}
		_ = json.Unmarshal(req.ToolCall.RawInput, &in)
		if workspaces != nil {
			go workspaces.planExitDenied(h, in.Plan)
		}
		return pick(req.Options, acp.OptionRejectOnce, acp.OptionRejectAlways), nil
	}
	if trustedSource && ctx.Value(sourceAuthorizationKey{}) == nil {
		if res.Decision == agentpolicy.DecisionDeny || h.capability == "reviewer" && !sourceRead(sourceCall.Operation, sourceCall.Arguments) {
			return pick(req.Options, acp.OptionRejectOnce, acp.OptionRejectAlways), nil
		}
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	}
	if h.capability == "reviewer" {
		if res.Decision == agentpolicy.DecisionDeny || !h.reviewerPermission(req.ToolCall) {
			return pick(req.Options, acp.OptionRejectOnce, acp.OptionRejectAlways), nil
		}
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	}

	switch res.Decision {
	case agentpolicy.DecisionAllow:
		log.Printf("agentd: acp decide key=%s tool=%s decision=allow rule=%q scope=%s", h.key, preq.ToolName, res.Rule, scope)
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	case agentpolicy.DecisionDeny:
		log.Printf("agentd: acp decide key=%s tool=%s decision=deny rule=%q scope=%s", h.key, preq.ToolName, res.Rule, scope)
		return pick(req.Options, acp.OptionRejectOnce, acp.OptionRejectAlways), nil
	}

	// Wash's own coordination bridge. After the policy, so an explicit deny
	// still wins; before yolo, so it is quiet rather than narrated.
	if coordinationPermission(req.ToolCall) {
		log.Printf("agentd: acp decide key=%s tool=%s decision=allow reason=coordination", h.key, preq.ToolName)
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	}

	// Host-side yolo: the user asked wash to stop asking. Checked AFTER the
	// policy, never before — an explicit deny rule is a decision the user
	// already made, and a convenience toggle must not quietly reverse it.
	// Logged, not narrated: a row per call ("Auto-approved · yolo") was
	// most of some transcripts and said nothing new. That the session is
	// auto-approved is announced once, when yolo is switched on (setYolo),
	// and the tool call's own row shows what ran.
	if h.autoApproved() {
		subject := agentpolicy.ToolSubject(preq.ToolName, preq.ToolInput)
		log.Printf("agentd: acp decide key=%s tool=%s decision=allow reason=yolo subject=%q",
			h.key, preq.ToolName, subject)
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	}

	// No rule: ask the human.
	//
	// **Asking is the floor for a hosted session, not an opt-in.** The
	// terminal tier could safely decline to answer because deferring
	// returned control to an agent with its own prompt in a pty. A hosted
	// session has no such UI — wash IS the UI — so declining means the
	// tool silently never runs and the turn ends. Observed on the first
	// real Codex session: `decision=defer reason="policy off"` followed
	// immediately by `state=done`, with nothing on screen to explain it.
	//
	// So an absent policy file no longer disables asking here. A policy
	// that exists and explicitly turns ask_desktop off still means what it
	// says, and "nobody home" (§ask.go) is still a defer — that one is
	// unavoidable, and the agent hears `cancelled` rather than waiting on
	// a desktop that is not attached.
	if pol.Enabled && !pol.AskDesktopOrDefault() {
		h.narrateUnanswered(reasonAskOff, preq.ToolName, agentpolicy.ToolSubject(preq.ToolName, preq.ToolInput))
		return acp.Cancelled(), nil
	}

	subject := agentpolicy.ToolSubject(preq.ToolName, preq.ToolInput)
	v := h.askHuman(ctx, preq.ToolName, subject, askDetail(preq.ToolName, req.ToolCall))
	switch v.decision {
	case DecisionAllow:
		return pick(req.Options, acp.OptionAllowOnce, acp.OptionAllowAlways), nil
	case DecisionDeny:
		return pick(req.Options, acp.OptionRejectOnce, acp.OptionRejectAlways), nil
	}
	if v.why == ReasonAgentExited {
		// The adapter is gone; there is nobody left to explain it to.
		return acp.Cancelled(), nil
	}
	h.narrateUnanswered(v.why, preq.ToolName, subject)
	return acp.Cancelled(), nil
}

// askHuman puts one question in the desktop queue and waits for it.
//
// The shared half of every path that needs a person: the tool-call
// awaitingHuman marks the session as waiting on a person (a permission ask
// or a question) and returns what undoes it: back to working once
// answered — through the turn gate, so an answer that lands after the turn
// already ended cannot resurrect it.
func (h *hosted) awaitingHuman(reason string) (done func()) {
	h.mu.Lock()
	h.activityAsks++
	h.mu.Unlock()
	h.setState("needs-input", reason)
	return func() {
		h.mu.Lock()
		h.activityAsks--
		h.mu.Unlock()
		h.narrated()
	}
}

// approval above, and "this path is outside every folder you gave me"
// (roots.go). Returns the verdict rather than an ACP response, because
// the two callers answer their agents in different protocols.
//
// subject is what a rule matches and is empty for a tool wash does not know;
// detail is what the person reads when it is (askDetail), and may be "".
func (h *hosted) askHuman(ctx context.Context, tool, subject, detail string) verdict {
	defer h.awaitingHuman("permission")()

	answer := make(chan verdict, 1)
	workspaceID, workspaceName, _ := workspaceApprovalPolicy(h.sessionID)
	queued := enqueueAsk(askSpec{
		Agent:         h.agent,
		Tool:          tool,
		Subject:       subject,
		Detail:        detail,
		Cwd:           h.cwd,
		RowKey:        h.key,
		WorkspaceID:   workspaceID,
		WorkspaceName: workspaceName,
	}, func(decision, why string) error {
		select {
		case answer <- verdict{decision: decision, why: why}:
		default:
		}
		return nil
	})
	if !queued {
		// enqueueAsk already answered with defer, and the buffered channel
		// is holding *which* defer. Read it so the refusal can say which
		// one rather than becoming an anonymous cancel.
		v := verdict{decision: DecisionDefer, why: ReasonNoDesktop}
		select {
		case v = <-answer:
		default:
		}
		return v
	}

	select {
	case <-ctx.Done():
		// The adapter went away under the question (ctx is the ACP
		// conn's, cancelled when its read loop ends). The question must
		// go with it — nothing else will delete it for up to 30 minutes.
		log.Printf("agentd: acp decide key=%s tool=%s decision=cancelled reason=%q", h.key, tool, ReasonAgentExited)
		cancelAsksFor(h.key, ReasonAgentExited)
		return verdict{decision: DecisionDefer, why: ReasonAgentExited}
	case v := <-answer:
		return v
	case <-time.After(hostedAskTTL):
		// Backstop only: the queue owns expiry and should always have
		// answered by now. Reaching here means the queue lost the ask.
		return verdict{decision: DecisionDefer, why: ReasonTimeout}
	}
}

// askOutside is the question a path outside every root raises. Same
// queue, same row, same buttons — the person is being asked about a
// FOLDER rather than a command, and nothing else about it differs.
//
// A yes allows that path for that call. It does not widen the session:
// widening is addRoot, a deliberate act with a visible result, and an
// approval buried in a stream of tool calls must not perform one.
func (h *hosted) askOutside(ctx context.Context, tool, path string) bool {
	pol := hostedPolicy()
	if pol.Enabled && !pol.AskDesktopOrDefault() {
		h.narrateUnanswered(reasonAskOff, tool, path)
		return false
	}
	if h.autoApproved() {
		h.decision(DecisionAllow, "yolo, outside this session's folders", tool, path)
		return true
	}
	v := h.askHuman(ctx, tool, path+" (outside this session's folders)", "")
	if v.decision == DecisionAllow {
		h.decision(DecisionAllow, "allowed once, outside this session's folders", tool, path)
		return true
	}
	if v.decision != DecisionDeny && v.why != ReasonAgentExited {
		h.narrateUnanswered(v.why, tool, path)
	}
	return false
}

// verdict is an answer plus why it is that answer. The `why` is the whole
// difference between "the user said no" and "a timer said no", which the
// wire cannot carry: ACP v1's outcome discriminator is `selected` or
// `cancelled` and nothing else (internal/acp/types.go), so an unanswered
// question is *indistinguishable to the agent* from the user hitting
// cancel. Since the protocol cannot tell them apart, the transcript must.
type verdict struct{ decision, why string }

// unansweredReasons turns an internal defer reason into something a human
// reading the transcript can act on. Anything unmapped falls through
// verbatim rather than being swallowed — an unexplained refusal is the bug
// this function exists to prevent, so a clumsy explanation beats none.
func unansweredReason(why string) string {
	switch why {
	case ReasonTimeout:
		return "nobody answered in time"
	case ReasonNoDesktop:
		return "no desktop was attached to ask"
	case ReasonTooMany:
		return "too many questions already waiting on this agent"
	case reasonAskOff:
		return "asking is switched off in agents.json"
	case ReasonSessionEnded:
		return "the session was ended"
	case ReasonTurnCancelled:
		return "the turn was stopped"
	case ReasonAgentExited:
		return "the agent exited"
	}
	if why == "" {
		return "no answer"
	}
	return why
}

// note is wash speaking in its own transcript — an auto-approval, a
// refusal nobody chose, a capability it does not have.
//
// It uses appendEvent rather than appendPrompt on purpose. These callers
// all used to borrow appendPrompt, which stores what the HUMAN typed: the
// stored event kept Kind=user while only the pushed copy carried
// agentproto.EventMessage, so a live window and a reloaded one showed the same note
// differently. appendEvent's own doc comment names that trap; these were
// the callers still in it.
func (h *hosted) note(text string) {
	e := appendEvent(h.key, agentproto.Event{Kind: agentproto.EventMessage, Text: text}, time.Now())
	if h.conn != nil {
		pushEvent(h.conn, h.key, e)
	}
}

// narrateUnanswered puts a refusal nobody chose into the transcript.
//
// It mirrors the yolo line above deliberately. That path narrates itself
// on the principle that "an agent that is being auto-approved must not
// look like one that is being watched"; the inverse was never written, so
// an auto-refused tool call simply failed with nothing on screen to say
// why. The loud path was narrated and the silent one was not.
func (h *hosted) narrateUnanswered(why, tool, subject string) {
	log.Printf("agentd: acp decide key=%s tool=%s decision=cancelled reason=%q subject=%q",
		h.key, tool, why, subject)
	h.decision("cancelled", unansweredReason(why), tool, subject)
}

// pick chooses the option to select for a decision, preferring the
// one-shot kind over the durable one.
//
// wash deliberately never picks `allow_always`: "remember this" is already
// recorded on OUR side, as a rule in agents.json written by the answer
// handler. Selecting the agent's durable option too would put the same
// consent in two places that can then disagree — and only one of them is
// visible in the Agents window's Permissions tab.
//
// An agent that offered neither kind gets `cancelled`, which is honest:
// we could not express the answer in the options it gave us.
func pick(options []acp.PermissionOption, want, fallback string) acp.RequestPermissionResponse {
	for _, o := range options {
		if o.Kind == want {
			return acp.Selected(o.OptionID)
		}
	}
	for _, o := range options {
		if o.Kind == fallback {
			return acp.Selected(o.OptionID)
		}
	}
	return acp.Cancelled()
}

// toolRequest translates ACP's description of a tool call into the
// matcher's vocabulary, so one rule file governs both tiers and a user's
// existing `Bash(git push*)` keeps working when the session moves to ACP.
//
// Lossy on purpose: ACP classifies by *kind* (what sort of thing this is)
// where the rule language names a *tool* (Claude Code's own names, which
// the syntax was built to mirror). The mapping is the obvious one, and an
// unmapped kind becomes a tool name no rule will match — so a new ACP kind
// can only ever fall through to asking, never to allowing.
func toolRequest(tc acp.ToolCall, cwd string) agentpolicy.Request {
	name := map[string]string{
		acp.ToolKindExecute: "Bash",
		acp.ToolKindRead:    "Read",
		acp.ToolKindEdit:    "Edit",
		acp.ToolKindDelete:  "Delete",
		acp.ToolKindMove:    "Move",
		acp.ToolKindSearch:  "Grep",
		acp.ToolKindFetch:   "WebFetch",
	}[tc.Kind]
	if name == "" {
		// Unmapped kind: a tool name no rule can match, so a new ACP
		// kind falls through to asking rather than to allowing.
		name = "Acp:" + tc.Kind
		// Except an MCP call, which the adapter names exactly. As
		// "Acp:other" every MCP tool of every server looked the same: the
		// prompt could not say what it was asking about, and "always"
		// wrote a rule that allowed all of them. Only the mcp__ namespace
		// is taken, so a call cannot borrow a built-in's rules this way.
		if meta, ok := claudeToolMeta(tc); ok && strings.HasPrefix(meta.Tool, "mcp__") {
			name = meta.Tool
		}
	}

	// The subject is what a rule's pattern matches. rawInput is the real
	// thing when the adapter sends it; the title is a human-facing string
	// and only a fallback.
	input := map[string]any{}
	if len(tc.RawInput) > 0 {
		_ = json.Unmarshal(tc.RawInput, &input)
	}
	if agentpolicy.ToolSubject(name, input) == "" && tc.Title != "" {
		input = map[string]any{subjectKeyFor(name): tc.Title}
	}
	return agentpolicy.Request{ToolName: name, ToolInput: input, Cwd: cwd}
}

// subjectKeyFor is the input key ToolSubject reads for a given tool, used
// when falling back to the title.
func subjectKeyFor(tool string) string {
	switch tool {
	case "Read", "Edit", "Delete", "Move":
		return "file_path"
	case "Grep":
		return "pattern"
	case "WebFetch":
		return "url"
	}
	return "command"
}

// askDetail is what the prompt shows when the subject is empty: the
// adapter's own words for the call. ToolSubject is deliberately blank for a
// tool wash does not know (so no pattern rule can match it), but a person
// still has to know what they are approving. Observed: every prompt from an
// adapter that sends kind "other" read as a bare "Acp:other".
//
// The title ("Run git push", an MCP tool's description) when the adapter
// sends one that says more than the tool's name; otherwise the raw input,
// compacted and cut, which is the real thing. Display only — never matched.
func askDetail(tool string, tc acp.ToolCall) string {
	const maxDetail = 240
	if t := strings.TrimSpace(tc.Title); t != "" && t != tool {
		return cutRunes(t, maxDetail)
	}
	if len(tc.RawInput) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, tc.RawInput); err != nil {
		return ""
	}
	in := buf.String()
	if in == "{}" || in == "null" || in == `""` {
		return ""
	}
	return cutRunes(in, maxDetail)
}

// cutRunes ends s at n runes with an ellipsis, on a rune boundary.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// hostedPolicy reads the rule file fresh. One stat per permission request
// is not a cost worth a stale answer — this is the moment a user is
// watching for a rule to take effect (AGENT_TERM §9.6).
// Indirected like the queue's state hooks, so the decision logic above is
// reachable in a unit test without a policy file on disk.
var hostedPolicy = func() agentpolicy.Policy {
	return agentpolicy.Load(agentpolicy.Path())
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}

// ---- bus verbs ----

// registerACPHandlers installs the verbs the agent app drives. They exist
// in M3, before the app does, because the milestone's acceptance is that
// the *backend* works — a Codex permission request reaching the sidebar
// with no frontend change at all.
func registerACPHandlers(bus *sdk.Bus, svcConn *sdk.Conn) {
	// agent_default prompt: read the stored default prompt. Answered to the
	// asker rather than pushed on the roster's state, for the same reason
	// agent_history is: it is one window's question, and a page of text
	// on every roster push would reach every subscriber — including the
	// desktop rail — several times a second during a turn.
	sdk.HandleFromVoid(bus, "agent_default_prompt", func(conn *sdk.Conn, _ string, _ agentproto.AgentDefaultPrompt, from wire.Sender) error {
		if from.InstanceID == "" {
			return nil
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, agentproto.DefaultPrompt{Text: loadDefaultPrompt()})
	})

	// agent_set_default prompt: store it. Empty removes the file.
	sdk.HandleFromVoid(bus, "agent_set_default_prompt", func(conn *sdk.Conn, _ string, req agentproto.AgentSetDefaultPrompt, from wire.Sender) error {
		if err := saveDefaultPrompt(req.Text); err != nil {
			log.Printf("agentd: save default prompt: %v", err)
			desktop(conn, agentproto.Notify{Title: "Could not save the default prompt", Body: err.Error(), Level: wire.NotifyLevelError})
			return nil
		}
		stored := loadDefaultPrompt()
		log.Printf("agentd: default prompt saved bytes=%d", len(stored))
		// Republish so every window's launcher agrees about whether one
		// is set — including the window that did not make the change.
		mutateState(func(s *agentproto.State) { s.HasDefaultPrompt = stored != "" })
		if from.InstanceID == "" {
			return nil
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, agentproto.DefaultPrompt{Text: stored})
	})

	// Launches retain arrival order and one active start, but must not block
	// SDK dispatch: Source provisioning awaits a reply on this same bus.
	launches := newLaunchQueue(svcConn.Done())
	start := func(conn *sdk.Conn, req agentproto.AgentStart, from wire.Sender) error {
		h, err := startSession(req, svcConn)
		if err != nil {
			log.Printf("agentd: acp start catalog=%s model=%s agent=%s cwd=%s: %v", req.Catalog, req.Model, req.Agent, req.Cwd, err)
			if from.InstanceID != "" {
				return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, agentproto.AgentStarted{Error: err.Error(), ReqID: req.ReqID})
			}
			return nil
		}
		select {
		case <-svcConn.Done():
			h.retire()
			return nil
		default:
		}
		// The stored default prompt goes first, ahead of whatever the
		// launcher was given (default prompt.go). Applied HERE rather than in
		// the FE so it holds however a session was started — the
		// launcher, `wash ai --agent`, or anything else that lands on
		// agent_start — and so the one place that reads the file is the
		// one process that owns sessions.
		first := withDefaultPrompt(loadDefaultPrompt(), req.Prompt)
		if first != "" {
			h.submitPrompt(turn{text: first})
		}
		if req.Open {
			openHosted(conn, h.key)
		} else if req.Claim && from.InstanceID != "" {
			claimController(h.key, from.InstanceID)
		}
		if from.InstanceID == "" {
			return nil
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, agentproto.AgentStarted{Key: h.key, SessionID: h.sessionID, ReqID: req.ReqID})
	}
	sdk.HandleFromVoid(bus, "agent_start", func(conn *sdk.Conn, _ string, req agentproto.AgentStart, from wire.Sender) error {
		if !launches.submit(func() {
			if err := start(conn, req, from); err != nil {
				log.Printf("agentd: agent_started req_id=%s: %v", req.ReqID, err)
			}
		}) && from.InstanceID != "" {
			return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, agentproto.AgentStarted{Error: "Agent launch queue is full or shutting down; retry shortly.", ReqID: req.ReqID})
		}
		return nil
	})

	// agent_prompt: another turn on a live session.
	sdk.HandleFromVoid(bus, "agent_prompt", func(conn *sdk.Conn, _ string, req agentproto.AgentPrompt, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil {
			// A window still pointed at a session whose adapter exited (or
			// that was ended elsewhere). Say so where the person is,
			// rather than in a log they never see.
			log.Printf("agentd: acp prompt for unknown session key=%s", req.Key)
			desktop(conn, agentproto.Notify{Title: "That session has ended", Body: "Its agent is no longer running. Reopen it from History to continue.", Level: wire.NotifyLevelWarn})
			return nil
		}
		// A second Resume can focus this window during session/load. Do
		// not record attachments or start a turn against partial history.
		if !h.sessionReady.Load() {
			desktop(conn, agentproto.Notify{Title: "Session still opening", Body: "Your message was not sent. Please retry when the session is ready.", Level: wire.NotifyLevelWarn})
			return nil
		}
		if strings.TrimSpace(req.Text) == "/reset" {
			if len(req.Blocks) > 0 {
				h.note("Send /reset without attachments.")
			} else {
				h.requestReset()
			}
			return nil
		}
		// Queued inside a turn, run otherwise — never a second concurrent
		// session/prompt, which the protocol does not allow and which
		// flipped beginTurn/endTurn out of order.
		h.submitPrompt(turn{text: req.Text, blocks: h.attachmentBlocks(req.Blocks)})
		return nil
	})

	// agent_detach: the window closed but the session is to keep running.
	// The roster row stays and gains a Reattach affordance.
	sdk.HandleFromVoid(bus, "agent_detach", func(conn *sdk.Conn, _ string, req agentproto.AgentDetach, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil {
			return nil
		}
		log.Printf("agentd: acp detached key=%s agent=%s session=%s", h.key, h.agent, h.sessionID)
		h.setDetached(true)
		// A detach requested from the desktop rail must also close the window.
		// Only the controller owns this window. Transcript watchers may be
		// editor tabs and must not be closed with it.
		if instanceID := controllerFor(h.key); instanceID != "" {
			_ = agentproto.Send(conn, wire.Recipient{InstanceID: instanceID}, agentproto.Detach{Key: h.key})
		}
		return nil
	})

	// agent_reattach: open a window onto a session that is still running.
	sdk.HandleFromVoid(bus, "agent_reattach", func(conn *sdk.Conn, _ string, req agentproto.AgentReattach, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil {
			return nil
		}
		openHosted(conn, h.key)
		h.publishRow()
		return nil
	})

	// agent_set_yolo: turn HOST-side auto-approval on or off for one
	// session. Not global and not in agents.json — it dies with the job, so
	// "yolo for this one job" cannot silently become how the desktop
	// behaves tomorrow. For an ordinary session the job is the session; for
	// a workspace member it is the workspace (see below). The transition
	// itself is announced in the transcript.
	sdk.HandleFromVoid(bus, "agent_set_yolo", func(_ *sdk.Conn, _ string, req agentproto.AgentSetYolo, _ wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil {
			h.toggleYolo(req.On)
		}
		return nil
	})

	// agent_set_thinking: open or collapse this session's thinking in the
	// transcript by default. Per session and in memory, like yolo; the
	// catalog's choice is what a fresh launch gets.
	sdk.HandleFromVoid(bus, "agent_set_thinking", func(_ *sdk.Conn, _ string, req agentproto.AgentSetThinking, _ wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil {
			h.setShowThinking(req.On)
		}
		return nil
	})

	sdk.HandleFromVoid(bus, "agent_set_daybreak", func(_ *sdk.Conn, _ string, req agentproto.AgentSetDaybreak, from wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil && from.InstanceID != "" && controllerFor(h.key) == from.InstanceID {
			h.requestDaybreak(req.On)
		}
		return nil
	})

	// agent_set_mode: switch the session's approval preset.
	sdk.HandleFromVoid(bus, "agent_set_mode", func(_ *sdk.Conn, _ string, req agentproto.AgentSetMode, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil || h.switching.Load() || req.Mode == "" || h.capability == "reviewer" {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := h.client.SetMode(ctx, h.sessionID, req.Mode); err != nil {
			log.Printf("agentd: acp set_mode key=%s mode=%s: %v", h.key, req.Mode, err)
			return nil
		}
		// Optimistic: current_mode_update confirms it if the agent sends
		// one, and this is what the UI shows meanwhile.
		h.setMode(req.Mode)
		log.Printf("agentd: acp mode key=%s mode=%s", h.key, req.Mode)
		return nil
	})

	// agent_set_config: change one of the agent's own settings (model,
	// reasoning effort, plan mode, …).
	sdk.HandleFromVoid(bus, "agent_set_config", func(_ *sdk.Conn, _ string, req agentproto.AgentSetConfig, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil || h.switching.Load() || req.ID == "" || h.capability == "reviewer" && req.ID == "mode" {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if h.blueRequested() {
			for _, opt := range h.configsSnapshot() {
				if opt.Category == "model" && opt.ID == req.ID && req.Value != h.selection.Model {
					h.note("Turn off Daybreak Blue before changing models.")
					return nil
				}
			}
		}
		res, err := h.client.SetConfigOption(ctx, h.sessionID, req.ID, req.Value)
		if err != nil {
			log.Printf("agentd: acp set_config key=%s id=%s value=%s: %v", h.key, req.ID, req.Value, err)
			return nil
		}
		log.Printf("agentd: acp config key=%s %s=%s", h.key, req.ID, req.Value)
		h.applyConfigs(res.ConfigOptions)
		return nil
	})

	// agent_pending_cancel: drop a prompt that has not been sent yet.
	sdk.HandleFromVoid(bus, "agent_pending_cancel", func(_ *sdk.Conn, _ string, req agentproto.AgentPendingCancel, _ wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil {
			if t, ok := h.takePending(req.ID); ok {
				log.Printf("agentd: acp pending prompt dropped key=%s id=%s", h.key, t.id)
				h.publishRow()
			}
		}
		return nil
	})

	// agent_pending_steer: send a waiting prompt into the running turn.
	sdk.HandleFromVoid(bus, "agent_pending_steer", func(_ *sdk.Conn, _ string, req agentproto.AgentPendingSteer, _ wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil {
			// Not on the bus goroutine: the adapter's answer can take a moment.
			go h.steerPending(req.ID)
		}
		return nil
	})

	// agent_cancel: abort the running turn. A notification, not a request:
	// the agent acknowledges by ending the turn with stopReason=cancelled,
	// which promptHosted already handles. Without this there is no stop
	// button at all — a runaway turn could only be waited out or killed
	// along with its session.
	sdk.HandleFromVoid(bus, "agent_cancel", func(_ *sdk.Conn, _ string, req agentproto.AgentCancel, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil {
			return nil
		}
		// Recorded here as well as when the turn ends, for an adapter that
		// ends a cancelled turn as end_turn. Only with a turn running: Stop
		// racing a turn that just ended paused an idle member and told the
		// orchestrator it had failed.
		h.mu.Lock()
		live := h.turnLive
		h.mu.Unlock()
		if workspaces != nil && live {
			_ = workspaces.store.TurnStopped(h.sessionID, nil)
		}
		log.Printf("agentd: acp cancel key=%s session=%s", h.key, h.sessionID)
		// A question the turn was blocked on goes with the turn: the
		// agent hears cancelled on it and then ends the turn, and the
		// rail stops asking about a turn that is over.
		cancelAsksFor(h.key, ReasonTurnCancelled)
		cancelQuestionsFor(h.key, ReasonTurnCancelled)
		// Not waited for here: this is the bus handler's goroutine, and
		// cancelTurn can take cancelDeadline.
		go func() {
			if _, _, err := h.cancelTurn(); err != nil {
				log.Printf("agentd: acp cancel key=%s: %v", h.key, err)
			}
		}()
		return nil
	})

	// agent_add_root / agent_remove_root: widen or narrow which folders a
	// session may reach (roots.go). Deliberate and visible — the row
	// publishes the set, so every surface showing the session can say how
	// wide it is — rather than something a stream of tool approvals can
	// quietly accumulate.
	sdk.HandleFromVoid(bus, "agent_add_root", func(_ *sdk.Conn, _ string, req agentproto.AgentAddRoot, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil || req.Path == "" {
			return nil
		}
		if h.addRoot(req.Path) {
			h.note("Also allowed: " + req.Path)
			h.publishRow()
		}
		return nil
	})

	sdk.HandleFromVoid(bus, "agent_remove_root", func(_ *sdk.Conn, _ string, req agentproto.AgentRemoveRoot, _ wire.Sender) error {
		h := lookupHosted(req.Key)
		if h == nil || req.Path == "" {
			return nil
		}
		if h.removeRoot(req.Path) {
			h.note("No longer allowed: " + req.Path)
			h.publishRow()
		}
		return nil
	})

	// agent_stop: end a session and its adapter.
	sdk.HandleFromVoid(bus, "agent_stop", func(_ *sdk.Conn, _ string, req agentproto.AgentStop, _ wire.Sender) error {
		if h := lookupHosted(req.Key); h != nil {
			h.retire()
		}
		return nil
	})
}

// Elicit answers elicitation/create — the agent asking the HUMAN a
// structured question ("which of these?"), not permission ("may I?").
// Claude Code's AskUserQuestion arrives this way. The form becomes a
// question set in the panel above the composer, and the call waits for the
// human: no timeout, since a question is not a permission that can fall
// back to a default. A URL elicitation (sign in somewhere) is declined.
func (h *hosted) Elicit(ctx context.Context, req acp.ElicitRequest) (acp.ElicitResponse, error) {
	if req.Mode != "" && req.Mode != "form" {
		log.Printf("agentd: acp elicitation key=%s mode=%s declined", h.key, req.Mode)
		h.note("The agent asked for " + req.Mode + " input (" + req.Message + "), which wash cannot show; declined.")
		return acp.ElicitResponse{Action: acp.ElicitDecline}, nil
	}
	set, fields, err := elicitationQuestions(req)
	if err != nil {
		log.Printf("agentd: acp elicitation key=%s: %v", h.key, err)
		h.note("The agent asked: " + req.Message + "\n(wash could not show this form: " + err.Error() + "; declined.)")
		return acp.ElicitResponse{Action: acp.ElicitDecline}, nil
	}
	reply, ok := h.askQuestions(ctx, "elicitation", set)
	switch {
	case !ok:
		return acp.ElicitResponse{Action: acp.ElicitCancel}, nil
	case reply.declined:
		return acp.ElicitResponse{Action: acp.ElicitDecline}, nil
	}
	content, err := elicitationContent(fields, reply.answers)
	if err != nil {
		h.note("Your answer could not be sent: " + err.Error())
		return acp.ElicitResponse{Action: acp.ElicitDecline}, nil
	}
	return acp.ElicitResponse{Action: acp.ElicitAccept, Content: content}, nil
}

// publicConfigs / publicCommands copy for the wire (copy-on-write: a
// snapshot may outlive this call).
func publicConfigs(in []acp.ConfigOption) []agentproto.Config {
	if len(in) == 0 {
		return nil
	}
	out := make([]agentproto.Config, 0, len(in))
	for _, o := range in {
		vals := make([]agentproto.ConfigValue, 0, len(o.Options))
		for _, v := range o.Options {
			vals = append(vals, agentproto.ConfigValue{Value: v.Value, Name: v.Name, Description: v.Description})
		}
		out = append(out, agentproto.Config{ID: o.ID, Name: o.Name, Description: o.Description, Category: o.Category, Current: o.CurrentValue, Values: vals})
	}
	return out
}

func publicCommands(in []acp.AvailableCommand) []agentproto.Command {
	out := []agentproto.Command{{Name: "reset", Description: "Start a clean conversation here and keep this one in History"}}
	for _, c := range in {
		if c.Name == "reset" {
			continue
		}
		out = append(out, agentproto.Command{Name: c.Name, Description: c.Description})
	}
	return out
}

// publicModes copies the mode list for the wire (copy-on-write: a
// snapshot may outlive this call).
func publicModes(in []acp.SessionMode) []agentproto.Mode {
	if len(in) == 0 {
		return nil
	}
	out := make([]agentproto.Mode, 0, len(in))
	for _, m := range in {
		out = append(out, agentproto.Mode{ID: m.ID, Name: m.Name, Description: m.Description})
	}
	return out
}

// modelName is the agent's current model, read out of its generic
// settings block. Adapters name the option differently (claude-agent-acp
// calls it "model"; others prefix or title-case it), so the id is matched
// first and the display name second rather than assuming one spelling.
// Empty when the adapter exposes no model setting at all, which is a fact
// about that agent and not an error.
func (h *hosted) modelName() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.configs {
		if strings.EqualFold(c.ID, "model") {
			return configLabel(c)
		}
	}
	for _, c := range h.configs {
		if strings.Contains(strings.ToLower(c.ID), "model") ||
			strings.Contains(strings.ToLower(c.Name), "model") {
			return configLabel(c)
		}
	}
	return ""
}

// configLabel prefers the human name of the selected value over its id:
// history should say "Claude Opus 4.5", not "claude-opus-4-5-20260101".
func configLabel(c acp.ConfigOption) string {
	for _, o := range c.Options {
		if o.Value == c.CurrentValue && o.Name != "" {
			return o.Name
		}
	}
	return c.CurrentValue
}

// noteSession appends what is known about a session right now: the model
// and title at the start, the ending at the end. The index reads the last
// summary, so a session killed with the router still carries its model.
func (h *hosted) noteSession(endReason string, now time.Time) {
	h.mu.Lock()
	agent, sid, cwd, title, userTitle := h.agent, h.sessionID, h.cwd, h.title, h.userTitle
	h.mu.Unlock()
	// A failed resume must not append its teardown summary to the original.
	if sid == "" || transcriptSessionID(h.key) != sid {
		return
	}
	s := transcriptSummary{
		Agent: agent, Model: h.modelName(), Cwd: cwd, Dir: dirLabel(cwd),
		Title: title, AtMS: now.UnixMilli(),
		// Restated on every summary so the final record — the one the
		// index reads first — carries the name; a clear is its own record
		// (renameSession) and must not be undone by a later blank.
		UserTitle: userTitle, UserTitleSet: userTitle != "",
	}
	if endReason != "" {
		s.EndReason = endReason
		s.EndedMS = now.UnixMilli()
		s.Events = transcriptLen(h.key)
	}
	writeSummary(sid, s)
}

// setYolo turns host-side auto-approval on or off and says so in the
// transcript, so the record shows when the guard came off. why, when set,
// names who turned it on for a session nobody toggled by hand. Reports
// whether anything changed.
func (h *hosted) setYolo(on bool, why string) bool {
	h.mu.Lock()
	changed := h.yolo != on
	h.yolo = on
	h.mu.Unlock()
	if !changed {
		return false
	}
	log.Printf("agentd: acp yolo key=%s on=%v why=%q", h.key, on, why)
	msg := "Auto-approval (yolo) is OFF — wash will ask before tools run."
	if on {
		msg = "Auto-approval (yolo) is ON — wash will approve tool requests without asking."
	}
	if why != "" {
		msg += " (" + why + ")"
	}
	h.note(msg)
	h.publishRow()
	return true
}

// setShowThinking sets whether the transcript opens this session's thinking
// by default, and tells every window showing it. Nothing in the transcript:
// unlike yolo it changes what is seen, not what runs.
func (h *hosted) setShowThinking(on bool) {
	h.mu.Lock()
	changed := h.showThinking != on
	h.showThinking = on
	h.mu.Unlock()
	if changed {
		h.publishRow()
	}
}

// toggleYolo is the human's switch. A workspace member's answer is also
// remembered on its member record, where a restart (which pauses a member,
// not ends it) finds it again, and which ends with the workspace.
//
// The orchestrator's switch is the workspace's: every live member that did
// not choose an `approval` of its own follows it (spawn gives a new member
// the same default), each told in its own transcript. A member with an
// explicit "ask" or "auto", or a reviewer, keeps what it has.
func (h *hosted) toggleYolo(on bool) {
	if !h.setYolo(on, "") || workspaces == nil {
		return
	}
	var followers []string
	_ = workspaces.store.Mutate(h.sessionID, false, func(w *swarm.Workspace, m *swarm.Member) error {
		m.AutoApprove = on
		if m.ID != w.Lead {
			return nil
		}
		for i := range w.Members {
			v := &w.Members[i]
			if v.ID == m.ID || v.State == "ended" || v.LaunchSettings.Approval != "" || v.LaunchSettings.Capability == "reviewer" {
				continue
			}
			v.AutoApprove = on
			if v.Session != "" {
				followers = append(followers, v.Session)
			}
		}
		return nil
	})
	for _, session := range followers {
		if f := hostedBySession(session); f != nil {
			f.setYolo(on, "the orchestrator's auto-approval changed")
		}
	}
}

// noteSubject is a tool subject as a transcript note shows it: the first line,
// at most noteSubjectMax runes. The note sits directly under the tool call's
// own row, which already shows the whole command; pasting it again made one
// multi-line heredoc into two screens of transcript. The log keeps it whole.
func noteSubject(s string) string {
	line, rest, multi := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	cut := multi && strings.TrimSpace(rest) != ""
	if r := []rune(line); len(r) > noteSubjectMax {
		line, cut = strings.TrimSpace(string(r[:noteSubjectMax])), true
	}
	if cut {
		line += " …"
	}
	return line
}

const noteSubjectMax = 80

// decision puts wash's approval verdict in the transcript as its own event,
// which the Agent window renders as a coloured row.
func (h *hosted) decision(status, reason, tool, subject string) {
	e := appendEvent(h.key, agentproto.Event{Kind: agentproto.EventDecision, Status: status, Title: tool, Detail: noteSubject(subject), Reason: reason}, time.Now())
	if h.conn != nil {
		pushEvent(h.conn, h.key, e)
	}
}
