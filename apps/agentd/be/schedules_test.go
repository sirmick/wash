package agentd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/workspacemcp"
)

func TestScheduleTimes(t *testing.T) {
	for _, tc := range []struct{ name, every, cron, zone, want string }{
		{"elapsed", "90m", "", "", "2026-07-29T10:30:00Z"},
		{"weekday", "", "0 8 * * 1-5", "America/New_York", "2026-07-29T12:00:00Z"},
		{"past", "", "0 8 * * *", "Europe/London", "2026-07-30T07:00:00Z"},
		{"both", "1h", "0 8 * * *", "", ""},
		{"neither", "", "", "", ""},
		{"subminute", "30s", "", "", ""},
		{"invalid zone", "", "0 0 * * *", "bad/zone", ""},
		{"invalid calendar", "", "0 0 31 2 *", "UTC", ""},
		{"bad expression", "", "60 * * * *", "UTC", ""},
		{"seconds", "", "0 0 0 * * *", "UTC", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := agentproto.Schedule{Prompt: "report", Mode: "continue", Every: tc.every, Cron: tc.cron, Timezone: tc.zone}
			n, err := nextOccurrence(v, t0)
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid schedule accepted")
				}
				return
			}
			if err != nil || time.UnixMilli(n).UTC().Format(time.RFC3339) != tc.want {
				t.Fatalf("%v %v", n, err)
			}
		})
	}
}

func testSchedules(t *testing.T) *scheduleStore {
	t.Helper()
	s, err := openSchedules(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	old := schedules
	schedules = s
	t.Cleanup(func() { schedules = old; s.lock.Close() })
	return s
}

func addSchedule(t *testing.T, s *scheduleStore, h *hosted, mode string) agentproto.Schedule {
	t.Helper()
	v, err := s.edit("save", agentproto.Schedule{SessionID: h.sessionID, Prompt: "report", Every: "15m", Mode: mode}, h, t0)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestScheduleStore(t *testing.T) {
	s := testSchedules(t)
	h := &hosted{sessionID: "one", agent: "codex", cwd: "/project", yolo: true}
	v := addSchedule(t, s, h, "continue")
	if v.Next != t0.Add(15*time.Minute).UnixMilli() || s.tasks[v.ID].Start.Yolo {
		t.Fatal(v)
	}
	if _, err := openSchedules(s.path); err == nil {
		t.Fatal("duplicate owner")
	}
	if _, err := s.edit("save", agentproto.Schedule{SessionID: "one"}, h, t0); err == nil {
		t.Fatal("stale create")
	}
	bad := v
	bad.Prompt = " "
	if _, err := s.edit("save", bad, h, t0); err == nil || s.views("one")[0] != v {
		t.Fatal("invalid edit overwrote task")
	}
	if _, err := s.edit("pause", v, nil, t0); err != nil {
		t.Fatal(err)
	}
	s.lock.Close()
	reopened, err := openSchedules(s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.lock.Close()
	if !reopened.views("one")[0].Paused {
		t.Fatal("lost pause")
	}
	r, err := reopened.edit("resume", v, nil, t0.Add(47*time.Minute))
	if err != nil || r.Next != t0.Add(time.Hour).UnixMilli() {
		t.Fatal(r, err)
	}
	if _, err := reopened.edit("remove", r, nil, t0); err != nil || len(reopened.views("")) != 0 {
		t.Fatal(err)
	}
}

func TestScheduleCrash(t *testing.T) {
	s := testSchedules(t)
	v := addSchedule(t, s, &hosted{sessionID: "s"}, "continue")
	task := s.tasks[v.ID]
	task.Result = "Running"
	if err := s.putLocked(task, false); err != nil {
		t.Fatal(err)
	}
	s.lock.Close()
	r, err := openSchedules(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.views("s")[0]; got.Result != "Interrupted" || got.Next != v.Next {
		t.Fatal(got)
	}
	r.lock.Close()
	os.WriteFile(s.path, []byte("{"), 0600)
	if _, err := openSchedules(s.path); err == nil {
		t.Fatal("silently lost saved tasks")
	}
}

func TestScheduleMCP(t *testing.T) {
	s := testSchedules(t)
	h := &hosted{sessionID: "one"}
	call := workspacemcp.Call{Name: "schedule", Arguments: json.RawMessage(`{"action":"save","prompt":"daily","cron":"0 8 * * *","timezone":"UTC"}`)}
	if _, err := scheduleCall(h, call); err != nil {
		t.Fatal(err)
	}
	if len(s.views("one")) != 1 || len(s.views("two")) != 0 {
		t.Fatal("wrong target")
	}
	h.workspaceMember = true
	if _, err := scheduleCall(h, call); err == nil {
		t.Fatal("member scheduled")
	}
	h.workspaceMember = false
	call.Arguments = json.RawMessage(`{"action":"remove","session_id":"two"}`)
	if _, err := scheduleCall(h, call); err == nil {
		t.Fatal("target override accepted")
	}
	state := agentproto.State{Rows: []agentproto.Row{{Key: "a", SessionID: "one"}, {Key: "b", SessionID: "two"}}}
	if len(managerView(state).Schedules) != 1 || len(sessionView(state, "a").Schedules) != 1 || len(sessionView(state, "b").Schedules) != 0 {
		t.Fatal("schedule visibility")
	}
}

func scheduledAdapter(t *testing.T) (*scheduleStore, *hosted, *scriptedAdapter) {
	t.Helper()
	withStateDir(t)
	reset()
	withState(t, 1)
	s := testSchedules(t)
	h := &hosted{key: "acp:schedule", agent: "codex", sessionID: "report", cwd: t.TempDir(), idle: make(chan struct{}, 4)}
	a := newScriptedAdapter(t, h)
	bindTranscript(h.key, h.sessionID, h.record(), h.cwd, time.Now())
	h.register()
	h.sessionReady.Store(true)
	t.Cleanup(h.retire)
	return s, h, a
}

func TestScheduleDefersAndCoalesces(t *testing.T) {
	s, h, a := scheduledAdapter(t)
	v := addSchedule(t, s, h, "continue")
	if !strings.Contains(holdReason(t0), "scheduled") {
		t.Fatal("missing idle hold")
	}
	h.submitPrompt(turn{text: "question"})
	q := a.next(t)
	now := t0.Add(47 * time.Minute)
	if err := s.dispatch(v, now, nil); err != nil {
		t.Fatal(err)
	}
	if s.views("report")[0].Next != v.Next {
		t.Fatal("deadline consumed while busy")
	}
	a.end(q, "end_turn")
	waitIdle(t, h)
	if err := s.dispatch(v, now, nil); err != nil {
		t.Fatal(err)
	}
	p := a.next(t)
	if p.text != "report" {
		t.Fatal(p)
	}
	if _, err := s.edit("run", v, h, now); err == nil {
		t.Fatal("duplicate dispatch")
	}
	h.submitPrompt(turn{text: "follow up"})
	a.end(p, "end_turn")
	next := a.next(t)
	if next.text != "follow up" {
		t.Fatal(next)
	}
	a.end(next, "end_turn")
	waitIdle(t, h)
	got := s.views("report")[0]
	if got.Next != t0.Add(time.Hour).UnixMilli() || got.Result != "Completed" || !got.Unread {
		t.Fatal(got)
	}
	s.read("report")
	if s.views("report")[0].Unread {
		t.Fatal("still unread")
	}
}

func TestSchedulePreparation(t *testing.T) {
	for _, tc := range []struct{ mode, command, stop string }{
		{"compact", "compact", "end_turn"}, {"compact", "compact", "cancelled"},
	} {
		t.Run(tc.command+tc.stop, func(t *testing.T) {
			s, h, a := scheduledAdapter(t)
			h.commands = []acp.AvailableCommand{{Name: tc.command}}
			v := addSchedule(t, s, h, tc.mode)
			if _, err := s.edit("run", v, h, t0); err != nil {
				t.Fatal(err)
			}
			if err := s.dispatch(v, t0, nil); err != nil {
				t.Fatal(err)
			}
			p := a.next(t)
			if p.text != "/"+tc.command {
				t.Fatal(p)
			}
			a.end(p, tc.stop)
			if tc.stop != "cancelled" {
				task := a.next(t)
				if task.text != "report" {
					t.Fatal(task)
				}
				a.end(task, "end_turn")
			}
			waitIdle(t, h)
			got := s.views("report")[0]
			if got.Next != v.Next || (got.Result == "Cancelled") != (tc.stop == "cancelled") {
				t.Fatal(got)
			}
		})
	}
}

// Run the test executable as an adapter to cover real launch, retirement,
// transcript storage and session/load without an account or model call.
func TestScheduleACPHelper(t *testing.T) {
	if os.Getenv("WASH_SCHEDULE_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var m struct {
			ID     int
			Method string
		}
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			os.Exit(2)
		}
		result := "{}"
		switch m.Method {
		case "initialize":
			result = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true},"agentInfo":{"name":"fake","version":"1"}}`
		case "session/new":
			result = fmt.Sprintf(`{"sessionId":"new-%d"}`, os.Getpid())
		case "session/prompt":
			result = `{"stopReason":"end_turn"}`
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", m.ID, result)
	}
	os.Exit(0)
}

func scheduleWithFakeAdapter(t *testing.T) (*scheduleStore, *hosted) {
	t.Helper()
	s, h, _ := scheduledAdapter(t)
	t.Setenv("WASH_SCHEDULE_HELPER", "1")
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	orig := adapters
	adapters = append(adapters, adapterDef{ID: "schedule-test", Command: bin, Args: []string{"-test.run=^TestScheduleACPHelper$"}})
	t.Cleanup(func() { adapters = orig })
	h.agent = "schedule-test"
	return s, h
}

func waitScheduleCompleted(t *testing.T, s *scheduleStore, v agentproto.Schedule, h *hosted) (agentproto.Schedule, *hosted) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	got := s.views("")[0]
	for time.Now().Before(end) {
		got = s.views("")[0]
		if got.Result != "Running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	live := hostedBySession(got.SessionID)
	if live != nil {
		t.Cleanup(live.retire)
	}
	if got.Result != "Completed" || live == nil || live == h || got.ID != v.ID {
		t.Fatalf("run: %+v", got)
	}
	return got, live
}

func TestScheduleRestartIncompleteTranscript(t *testing.T) {
	s, h := scheduleWithFakeAdapter(t)
	v := addSchedule(t, s, h, "continue")
	h.retire()
	waitForTranscriptWrites()
	path := transcriptPath(v.SessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "restart"} {
		if _, err := s.edit(action, v, nil, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.dispatch(v, t0, nil); err != nil {
		t.Fatal(err)
	}
	got, live := waitScheduleCompleted(t, s, v, h)
	live.retire()
	waitForTranscriptWrites()
	if got.SessionID == v.SessionID || got.Mode != "continue" || got.Next != v.Next || !got.Paused || got.Pending {
		t.Fatalf("restart changed schedule: %+v", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatal("old transcript changed", err)
	}
	if _, err := s.edit("resume", got, nil, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(got, time.UnixMilli(got.Next), nil); err != nil {
		t.Fatal(err)
	}
	next, _ := waitScheduleCompleted(t, s, got, live)
	if next.SessionID != got.SessionID || next.Last != got.Next {
		t.Fatalf("next run did not continue new chat: %+v", next)
	}
}

func TestScheduleFreshAndResume(t *testing.T) {
	for _, mode := range []string{"fresh", "reset", "continue"} {
		t.Run(mode, func(t *testing.T) {
			s, h := scheduleWithFakeAdapter(t)
			h.commands = []acp.AvailableCommand{{Name: "clear"}, {Name: "reset"}}
			v := addSchedule(t, s, h, mode)
			if mode == "continue" {
				h.retire()
			}
			if err := s.dispatch(v, t0.Add(time.Hour), nil); err != nil {
				t.Fatal(err)
			}
			got, live := waitScheduleCompleted(t, s, v, h)
			if (v.SessionID == got.SessionID) != (mode == "continue") {
				t.Fatalf("unexpected session identity: %s", got.SessionID)
			}
			if lookupHosted(h.key) != nil {
				t.Fatal("old process still registered")
			}
			live.retire()
			waitForTranscriptWrites()
			events, err := loadTranscript(got.SessionID)
			if err != nil || len(events) < 2 {
				t.Fatalf("report missing from history: %v %v", events, err)
			}
			if err := deleteStoredSession(got.SessionID); err == nil {
				t.Fatal("removed scheduled session")
			}
		})
	}
}
