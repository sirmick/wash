package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/pkg/wire"
)

// withStateDir points the store at a throwaway XDG_STATE_HOME and clears
// the process-global binding table, so tests don't inherit each other's
// sessions. The writer goroutine is deliberately NOT restarted — it reads
// the path per record, so a new state dir just changes where it writes.
func withStateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	// The search index is a package singleton keyed on that env var, so a
	// test inheriting the previous one's entries would be searching a
	// directory that no longer exists.
	resetIndexForTest()
	t.Cleanup(resetIndexForTest)
	storeMu.Lock()
	storeSession = map[string]string{}
	storeMu.Unlock()
	transMu.Lock()
	trans = map[string]*transcript{}
	transMu.Unlock()
	t.Cleanup(func() {
		waitForTranscriptWrites()
		// Close this test's files before dropping the bindings. The
		// writer goroutine outlives every test and caches one open fd per
		// SESSION ID, so a later test reusing an id would append to this
		// test's deleted TempDir through the stale handle — its own
		// transcripts would then silently not exist. (The same unlinked-
		// inode hazard rewriteTranscript documents, arrived at from the
		// other direction.)
		storeMu.Lock()
		ids := make([]string, 0, len(storeSession))
		for _, id := range storeSession {
			ids = append(ids, id)
		}
		storeMu.Unlock()
		for _, id := range ids {
			closeTranscriptFile(id)
		}
		waitForTranscriptWrites()
		storeMu.Lock()
		storeSession = map[string]string{}
		storeMu.Unlock()
		transMu.Lock()
		trans = map[string]*transcript{}
		transMu.Unlock()
	})
	return dir
}

func TestTranscriptPersistsAndLoadsBack(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-a", launchRecord{Agent: "codex"}, "/tmp", now)

	appendPrompt("acp:1", "hello", now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "hi back"}, now)
	waitForTranscriptWrites()

	got, err := loadTranscript("sess-a")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 events, got %d: %+v", len(got), got)
	}
	if got[0].Kind != agentproto.EventUser || got[0].Text != "hello" {
		t.Errorf("first event = %+v", got[0])
	}
	if got[1].Kind != agentproto.EventMessage || got[1].Text != "hi back" {
		t.Errorf("second event = %+v", got[1])
	}
	// Seq must survive: it is what an update folds against.
	if got[0].Seq != 1 || got[1].Seq != 2 {
		t.Errorf("seqs = %d,%d want 1,2", got[0].Seq, got[1].Seq)
	}
}

// A tool row moves pending → completed by rewriting one event. On disk
// that is a second line with the same seq, and loading must fold to the
// LAST one — otherwise a reloaded transcript shows work as still pending
// that finished hours ago.
func TestTranscriptUpdateFoldsToLastWrite(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-b", launchRecord{Agent: "codex"}, "/tmp", now)

	e := appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventTool, ToolID: "t1", Title: "read", Status: "pending"}, now)
	if _, ok := updateEvent("acp:1", e.Seq, func(ev *agentproto.Event) { ev.Status = "completed" }); !ok {
		t.Fatal("updateEvent did not find the event")
	}
	waitForTranscriptWrites()

	got, err := loadTranscript("sess-b")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 folded event, got %d: %+v", len(got), got)
	}
	if got[0].Status != "completed" {
		t.Errorf("status = %q, want completed (the fold kept the first write)", got[0].Status)
	}
}

// An unknown session is an empty history, not an error: a session from
// before persistence existed must not break the caller.
func TestLoadTranscriptUnknownSessionIsEmpty(t *testing.T) {
	withStateDir(t)
	got, err := loadTranscript("never-existed")
	if err != nil {
		t.Fatalf("want nil error, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("want no events, got %d", len(got))
	}
}

// Session ids come off adapter payloads. One containing a path must not
// be able to choose where the file lands.
func TestTranscriptPathCannotEscape(t *testing.T) {
	dir := withStateDir(t)
	base := filepath.Join(dir, "wash", transcriptDirNM)
	for _, id := range []string{"../../escape", "a/b/c", "..", ".", "/etc/passwd"} {
		p := transcriptPath(id)
		if p == "" {
			t.Errorf("%q: empty path", id)
			continue
		}
		if filepath.Dir(p) != base {
			t.Errorf("%q escaped to %s", id, p)
		}
		if name := filepath.Base(p); strings.HasPrefix(name, ".jsonl") || name == ".jsonl" {
			t.Errorf("%q produced a hidden/empty name %q", id, name)
		}
	}
}

// The richer record wins. When the adapter replays less than we stored —
// including replaying nothing, which some adapters do — our own file is
// what the window should show, and new events must number past it rather
// than colliding with history.
func TestReconcileResumeKeepsTheRicherRecord(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)

	// First run: three events under the original key.
	bindTranscript("acp:1", "sess-c", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "one", now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "two"}, now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "three"}, now)
	waitForTranscriptWrites()

	// Resume: a new roster key, and an adapter that replayed nothing.
	reconcileResume("acp:2", "sess-c", launchRecord{Agent: "codex"}, "/tmp", now)

	transMu.Lock()
	got := append([]agentproto.Event(nil), trans["acp:2"].events...)
	seq := trans["acp:2"].seq
	transMu.Unlock()
	if len(got) != 3 {
		t.Fatalf("want the stored 3 events back, got %d: %+v", len(got), got)
	}
	if got[0].Text != "one" || got[2].Text != "three" {
		t.Errorf("wrong events came back: %+v", got)
	}
	// The counter must continue past history, or the next event would
	// overwrite one of these on the next load.
	if seq != 3 {
		t.Errorf("seq = %d, want 3 so new events number 4+", seq)
	}

	// A new event lands after the restored history, in memory and on disk.
	appendEvent("acp:2", agentproto.Event{Kind: agentproto.EventMessage, Text: "four"}, now)
	waitForTranscriptWrites()
	back, err := loadTranscript("sess-c")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(back) != 4 {
		t.Fatalf("want 4 events after resume+append, got %d: %+v", len(back), back)
	}
	if back[3].Text != "four" || back[3].Seq != 4 {
		t.Errorf("last event = %+v, want text=four seq=4", back[3])
	}
}

// When the adapter replays at least as much as we stored, ITS version is
// authoritative — and the file must be rewritten to match, not appended
// to, or the two numbering schemes interleave.
func TestReconcileResumePrefersAFullReplay(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)

	bindTranscript("acp:1", "sess-d", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "old", now)
	waitForTranscriptWrites()

	// The replay lands under the new key before reconcile runs.
	bindTranscript("acp:2", "sess-d", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:2", "replayed one", now)
	appendEvent("acp:2", agentproto.Event{Kind: agentproto.EventMessage, Text: "replayed two"}, now)
	reconcileResume("acp:2", "sess-d", launchRecord{Agent: "codex"}, "/tmp", now)
	waitForTranscriptWrites()

	got, err := loadTranscript("sess-d")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Exactly the replay: the rewrite replaced the file rather than
	// appending the replay onto the old copy.
	if len(got) != 2 {
		t.Fatalf("want the 2 replayed events, got %d: %+v", len(got), got)
	}
	if got[0].Text != "replayed one" || got[1].Text != "replayed two" {
		t.Errorf("wrong events: %+v", got)
	}

	meta, ok := readSessionMeta(transcriptPath("sess-d"))
	if !ok {
		t.Fatal("rewritten transcript has no readable metadata")
	}
	if meta.Agent != "codex" || meta.Cwd != "/tmp" {
		t.Errorf("rewrite dropped launch identity: agent=%q cwd=%q", meta.Agent, meta.Cwd)
	}
	if meta.StartedMS != now.UnixMilli() {
		t.Errorf("rewrite changed started_ms: got %d want %d", meta.StartedMS, now.UnixMilli())
	}
}

// A truncated final line is what a crash mid-write leaves behind. It must
// cost that line, not the conversation.
func TestLoadTranscriptSurvivesATruncatedLine(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-e", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "kept", now)
	waitForTranscriptWrites()

	p := transcriptPath("sess-e")
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":9,"kind":"mess`)
	f.Close()

	got, err := loadTranscript("sess-e")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got) != 1 || got[0].Text != "kept" {
		t.Fatalf("the good event was lost with the bad line: %+v", got)
	}
}

// The file is everything the human typed and everything the agent read
// back. On a shared box that is nobody else's business.
func TestTranscriptFileIsPrivate(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-f", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "secret", now)
	waitForTranscriptWrites()

	fi, err := os.Stat(transcriptPath("sess-f"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := fi.Mode().Perm(); mode&0o077 != 0 {
		t.Errorf("mode = %v, want no group/other access", mode)
	}
	di, err := os.Stat(filepath.Dir(transcriptPath("sess-f")))
	if err != nil {
		t.Fatal(err)
	}
	if mode := di.Mode().Perm(); mode&0o077 != 0 {
		t.Errorf("dir mode = %v, want no group/other access", mode)
	}
}

// The index reads each id from the meta line rather than the file name,
// because the name is sanitised for the filesystem and may not round-trip.
func TestListSessionMetaReadsTheRealID(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "has/slash", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "x", now)
	waitForTranscriptWrites()

	got := listSessionMeta()
	if len(got) != 1 || got[0].SessionID != "has/slash" {
		t.Fatalf("listSessionMeta ids = %+v, want [has/slash]", got)
	}
}

// Retiring a session used to leave its events in `trans` forever —
// nothing ever deleted from that map, so a long-lived router accumulated
// every transcript it had seen. Now the events live on disk and the
// in-memory copy can go, with snapshot() reading them back on demand.
func TestReleaseTranscriptFreesMemoryButKeepsTheConversation(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-g", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "still here", now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "and this"}, now)

	releaseTranscript("acp:1")

	transMu.Lock()
	_, inMemory := trans["acp:1"]
	transMu.Unlock()
	if inMemory {
		t.Error("the transcript is still held in memory after release")
	}

	// A window opening on the retired session still gets the whole thing.
	got := snapshot("acp:1")
	if len(got) != 2 {
		t.Fatalf("snapshot after release = %d events, want 2: %+v", len(got), got)
	}
	if got[0].Text != "still here" || got[1].Text != "and this" {
		t.Errorf("wrong events came back: %+v", got)
	}
}

// A key that was never bound has no session and no file; snapshot must
// say "nothing" rather than reading someone else's transcript.
func TestSnapshotUnknownKeyIsEmpty(t *testing.T) {
	withStateDir(t)
	if got := snapshot("acp:never"); len(got) != 0 {
		t.Fatalf("want no events, got %d", len(got))
	}
}

// A streamed reply arrives as many chunks that grow ONE event in place
// rather than pushing new ones. Persisting only on push stored the first
// chunk and silently dropped the rest of the sentence — caught by the
// e2e, which read a real adapter's reply back off disk and found only
// its opening words.
func TestStreamedMessagePersistsEveryChunk(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-h", launchRecord{Agent: "codex"}, "/tmp", now)

	for _, chunk := range []string{"Hello ", "from ", "the fake agent."} {
		appendUpdate("acp:1", acp.SessionUpdate{
			SessionUpdate: acp.UpdateAgentMessageChunk,
			Content:       acp.Content{{Type: "text", Text: chunk}},
		}, now)
	}
	// The turn ends with nothing after the message to close it.
	flushTranscript("acp:1")
	waitForTranscriptWrites()

	got, err := loadTranscript("sess-h")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Three chunks are ONE transcript line, folded by seq.
	if len(got) != 1 {
		t.Fatalf("want 1 folded message, got %d: %+v", len(got), got)
	}
	if got[0].Text != "Hello from the fake agent." {
		t.Errorf("text = %q, want the whole sentence", got[0].Text)
	}
}

// Each write of a streaming message is the whole message so far, so one
// write per chunk grew the file with the square of the reply (Redoubt: one
// reply written 187 times). It is written when it starts, at most once per
// messageSaveEvery, and when it closes.
func TestStreamedMessageIsNotWrittenPerChunk(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-w", launchRecord{Agent: "codex"}, "/tmp", now)
	chunk := func(text string, at time.Time) {
		appendUpdate("acp:1", acp.SessionUpdate{
			SessionUpdate: acp.UpdateAgentMessageChunk,
			Content:       acp.Content{{Type: "text", Text: text}},
		}, at)
	}
	for i := range 100 {
		chunk("w ", now.Add(time.Duration(i)*time.Millisecond))
	}
	chunk("late ", now.Add(messageSaveEvery+time.Millisecond))
	appendPrompt("acp:1", "next", now.Add(2*time.Second))
	waitForTranscriptWrites()

	raw, err := os.ReadFile(transcriptPath("sess-w"))
	if err != nil {
		t.Fatal(err)
	}
	// Start, the timed save, the close, the prompt; plus the header.
	if lines := strings.Count(string(raw), "\n"); lines > 5 {
		t.Errorf("%d lines written for one message and a prompt", lines)
	}
	got, _ := loadTranscript("sess-w")
	if len(got) != 2 || got[0].Text != strings.Repeat("w ", 100)+"late " {
		t.Fatalf("loaded %+v", got)
	}
}

// A tool row's status changes are written, so a reloaded transcript does
// not show a finished tool as pending.
func TestToolStatusReachesDisk(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-t", launchRecord{Agent: "codex"}, "/tmp", now)
	appendUpdate("acp:1", acp.SessionUpdate{SessionUpdate: acp.UpdateToolCall, ToolCall: acp.ToolCall{ToolCallID: "t1", Title: "Terminal", Status: acp.ToolStatusPending}}, now)
	appendUpdate("acp:1", acp.SessionUpdate{SessionUpdate: acp.UpdateToolCallUpdate, ToolCall: acp.ToolCall{ToolCallID: "t1", Status: acp.ToolStatusCompleted}}, now)
	waitForTranscriptWrites()
	got, _ := loadTranscript("sess-t")
	if len(got) != 1 || got[0].Status != acp.ToolStatusCompleted {
		t.Fatalf("loaded %+v", got)
	}
}

// The index is what the history panel lists, so it must be assembled
// from a file's head and tail — never by reading the conversation. These
// pin the fields the panel needs and the two ways they arrive.
func TestSessionMetaCarriesModelAndEnding(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-m", launchRecord{Agent: "codex"}, "/home/mick/wash", now)
	// Start-of-session summary: model known, ending not.
	writeSummary("sess-m", transcriptSummary{
		Agent: "codex", Model: "Claude Opus 4.5", Cwd: "/home/mick/wash", AtMS: now.UnixMilli(),
	})
	appendPrompt("acp:1", "do the thing", now)
	// End-of-session summary: adds the title, count and ending, and must
	// not erase the model the earlier record carried.
	writeSummary("sess-m", transcriptSummary{
		Title: "Do the thing", Events: 1, EndedMS: now.Add(time.Minute).UnixMilli(),
		EndReason: "ended", AtMS: now.Add(time.Minute).UnixMilli(),
	})
	waitForTranscriptWrites()

	all := listSessionMeta()
	if len(all) != 1 {
		t.Fatalf("want 1 session, got %d", len(all))
	}
	m := all[0]
	if m.SessionID != "sess-m" {
		t.Errorf("session_id = %q", m.SessionID)
	}
	if m.Model != "Claude Opus 4.5" {
		t.Errorf("model = %q — the later summary erased it", m.Model)
	}
	if m.Title != "Do the thing" {
		t.Errorf("title = %q", m.Title)
	}
	if m.Agent != "codex" {
		t.Errorf("agent = %q", m.Agent)
	}
	if m.Dir == "" {
		t.Errorf("dir is empty; the panel needs somewhere to say where it ran")
	}
	if m.Events != 1 {
		t.Errorf("events = %d, want 1", m.Events)
	}
	if m.EndReason != "ended" || m.EndedMS == 0 {
		t.Errorf("ending = %q/%d", m.EndReason, m.EndedMS)
	}
	if m.Bytes <= 0 {
		t.Errorf("bytes = %d; history cannot offer to prune what it cannot size", m.Bytes)
	}
}

// A session the router outlived never gets a final summary. It must still
// appear, still name its model, and still sort by when it was last active
// rather than stacking at the epoch.
func TestSessionMetaSurvivesASessionThatNeverEnded(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-crash", launchRecord{Agent: "codex"}, "/tmp", now)
	writeSummary("sess-crash", transcriptSummary{Agent: "codex", Model: "gpt-5", AtMS: now.UnixMilli()})
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "mid-sentence"}, now.Add(5*time.Minute))
	waitForTranscriptWrites()

	all := listSessionMeta()
	if len(all) != 1 {
		t.Fatalf("want 1 session, got %d", len(all))
	}
	m := all[0]
	if m.Model != "gpt-5" {
		t.Errorf("model = %q, want the one recorded at start", m.Model)
	}
	if m.EndReason != "" {
		t.Errorf("end_reason = %q, want empty — it never ended", m.EndReason)
	}
	// Dated by its last event, not left at zero.
	if want := now.Add(5 * time.Minute).UnixMilli(); m.EndedMS != want {
		t.Errorf("last activity = %d, want %d (the last event)", m.EndedMS, want)
	}
}

// History lists newest-first, mixing ended and never-ended sessions.
func TestListSessionMetaSortsByRecency(t *testing.T) {
	withStateDir(t)
	base := time.Unix(1_700_000_000, 0)
	for i, id := range []string{"old", "newest", "middle"} {
		bindTranscript("acp:"+id, id, launchRecord{Agent: "codex"}, "/tmp", base)
		at := base.Add(time.Duration(map[int]int{0: 1, 1: 30, 2: 10}[i]) * time.Minute)
		appendEvent("acp:"+id, agentproto.Event{Kind: agentproto.EventMessage, Text: id}, at)
	}
	waitForTranscriptWrites()

	got := listSessionMeta()
	if len(got) != 3 {
		t.Fatalf("want 3, got %d", len(got))
	}
	if got[0].SessionID != "newest" || got[2].SessionID != "old" {
		t.Errorf("order = %s,%s,%s want newest,middle,old",
			got[0].SessionID, got[1].SessionID, got[2].SessionID)
	}
}

// The model comes off the agent's own settings block, where the id is
// spelled differently by different adapters — and history should show the
// readable name, not the wire value.
func TestModelNameReadsTheSettingsBlock(t *testing.T) {
	cases := []struct {
		name string
		in   []acp.ConfigOption
		want string
	}{
		{"exact id, readable name", []acp.ConfigOption{{
			ID: "model", CurrentValue: "claude-opus-4-5",
			Options: []acp.ConfigOptionValue{{Value: "claude-opus-4-5", Name: "Claude Opus 4.5"}},
		}}, "Claude Opus 4.5"},
		{"no options list falls back to the value", []acp.ConfigOption{
			{ID: "model", CurrentValue: "gpt-5"},
		}, "gpt-5"},
		{"prefixed id still matches", []acp.ConfigOption{
			{ID: "openai.model", CurrentValue: "o4"},
		}, "o4"},
		{"unrelated settings only", []acp.ConfigOption{
			{ID: "reasoning_effort", CurrentValue: "high"},
		}, ""},
		{"none at all", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &hosted{key: "acp:1", configs: c.in}
			if got := h.modelName(); got != c.want {
				t.Errorf("modelName() = %q, want %q", got, c.want)
			}
		})
	}
}

// History search is what makes an archive usable: you remember what a
// session was ABOUT, not what it was called.
func TestHistoryQuerySearchesContentAndMetadata(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)

	bindTranscript("acp:1", "s-reconnect", launchRecord{Agent: "codex"}, "/home/mick/wash", now)
	writeSummary("s-reconnect", transcriptSummary{Agent: "codex", Model: "gpt-5", Cwd: "/home/mick/wash"})
	appendPrompt("acp:1", "why does the banner race on reconnect", now)

	bindTranscript("acp:2", "s-radio", launchRecord{Agent: "claude"}, "/home/mick/radio", now.Add(time.Minute))
	writeSummary("s-radio", transcriptSummary{Agent: "claude", Model: "Claude Opus 4.5", Cwd: "/home/mick/radio",
		Title: "Station list"})
	appendPrompt("acp:2", "add somafm stations", now.Add(time.Minute))
	waitForTranscriptWrites()

	// Content: the word appears only in the conversation, never in any
	// metadata field.
	got := historyQuery("banner race", 0, nil, false)
	if len(got) != 1 || got[0].SessionID != "s-reconnect" {
		t.Errorf("content search = %+v, want just s-reconnect", ids(got))
	}
	// Title.
	if got := historyQuery("station list", 0, nil, false); len(got) != 1 || got[0].SessionID != "s-radio" {
		t.Errorf("title search = %v", ids(got))
	}
	// Agent, and model — both index fields, matched without opening a file.
	if got := historyQuery("claude", 0, nil, false); len(got) != 1 || got[0].SessionID != "s-radio" {
		t.Errorf("agent search = %v", ids(got))
	}
	if got := historyQuery("gpt-5", 0, nil, false); len(got) != 1 || got[0].SessionID != "s-reconnect" {
		t.Errorf("model search = %v", ids(got))
	}
	// Case-insensitive, because nobody types history queries carefully.
	if got := historyQuery("SOMAFM", 0, nil, false); len(got) != 1 {
		t.Errorf("case-insensitive search = %v", ids(got))
	}
	// An empty query is "everything", newest first.
	if got := historyQuery("", 0, nil, false); len(got) != 2 || got[0].SessionID != "s-radio" {
		t.Errorf("empty query = %v, want both newest-first", ids(got))
	}
	// A miss is empty, not everything.
	if got := historyQuery("nothing matches this", 0, nil, false); len(got) != 0 {
		t.Errorf("miss = %v, want none", ids(got))
	}
	// The limit bounds the answer.
	if got := historyQuery("", 1, nil, false); len(got) != 1 {
		t.Errorf("limit=1 returned %d", len(got))
	}
}

// History lists the sessions people started; a workspace's members are
// there only when asked for, carrying the session that launched them, and
// never count against the limit when they are not.
func TestHistoryHidesMembersUnlessAskedAndNamesTheirParent(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	for i, sid := range []string{"s-lead", "s-impl", "s-sub"} {
		bindTranscript("acp:"+sid, sid, launchRecord{Agent: "claude"}, "/tmp", now.Add(time.Duration(i)*time.Second))
		appendPrompt("acp:"+sid, "work", now.Add(time.Duration(i)*time.Second))
	}
	waitForTranscriptWrites()
	parents := map[string]string{"s-impl": "s-lead", "s-sub": "s-impl"}

	if got := historyQuery("", 1, parents, false); len(got) != 1 || got[0].SessionID != "s-lead" {
		t.Fatalf("top level = %v, want the orchestrator only", ids(got))
	}
	got := historyQuery("", 0, parents, true)
	if len(got) != 3 {
		t.Fatalf("all = %v", ids(got))
	}
	for _, m := range got {
		if m.Parent != parents[m.SessionID] {
			t.Errorf("%s parent = %q, want %q", m.SessionID, m.Parent, parents[m.SessionID])
		}
	}
}

func TestHistoryRowsCarryBoundedRecentTranscriptPreview(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "s-preview", launchRecord{Agent: "codex"}, "/tmp", now)
	appendPrompt("acp:1", "first question", now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventMessage, Text: "first answer"}, now.Add(time.Second))
	appendPrompt("acp:1", "latest "+strings.Repeat("detail ", 80), now.Add(2*time.Second))
	waitForTranscriptWrites()

	got := historyQuery("", 0, nil, false)
	if len(got) != 1 {
		t.Fatalf("history = %v, want one", ids(got))
	}
	lines := strings.Split(got[0].Preview, "\n")
	if len(lines) != 3 {
		t.Fatalf("preview lines = %q, want three", got[0].Preview)
	}
	if lines[0] != "first question" || lines[1] != "first answer" {
		t.Errorf("preview lost transcript order: %q", got[0].Preview)
	}
	if len(lines[2]) > 184 || !strings.HasSuffix(lines[2], "…") {
		t.Errorf("latest preview line is not bounded: %q", lines[2])
	}
}

// An image's Text field is base64. Searching it would match noise no
// human ever typed.
func TestHistorySearchIgnoresImageBytes(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "s-img", launchRecord{Agent: "codex"}, "/tmp", now)
	appendEvent("acp:1", agentproto.Event{Kind: agentproto.EventImage, Mime: "image/png", Text: "iVBORw0KGgoAAAANSUhEUg"}, now)
	waitForTranscriptWrites()

	if got := historyQuery("iVBORw0", 0, nil, false); len(got) != 0 {
		t.Errorf("matched base64 image bytes: %v", ids(got))
	}
}

func ids(ms []agentproto.SessionMeta) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.SessionID)
	}
	return out
}

// --- multi-term search + snippets ---

// A query is words, all of them required, and a conversation is the unit
// they have to appear in — not a line. "reconnect race" should find the
// session that discussed both even when the two came up ten minutes
// apart, which is exactly how you remember a conversation.
func TestHistoryQueryRequiresEveryTermAcrossTheConversation(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)

	bindTranscript("acp:1", "s-both", launchRecord{Agent: "codex"}, "/tmp/a", now)
	appendPrompt("acp:1", "the banner flickers on reconnect", now)
	appendPrompt("acp:1", "and later: it is a race in the scheduler", now.Add(time.Minute))

	bindTranscript("acp:2", "s-one", launchRecord{Agent: "codex"}, "/tmp/b", now.Add(time.Hour))
	appendPrompt("acp:2", "just a plain reconnect question", now.Add(time.Hour))
	waitForTranscriptWrites()

	got := historyQuery("reconnect race", 0, nil, false)
	if len(got) != 1 || got[0].SessionID != "s-both" {
		t.Errorf("two-term search = %v, want just s-both", ids(got))
	}
	// Order is not significance: the words are a set.
	if got := historyQuery("race reconnect", 0, nil, false); len(got) != 1 || got[0].SessionID != "s-both" {
		t.Errorf("reversed terms = %v, want just s-both", ids(got))
	}
	// A term that appears nowhere rules the session out even though the
	// other term matches.
	if got := historyQuery("reconnect wombat", 0, nil, false); len(got) != 0 {
		t.Errorf("unmatched term still returned %v", ids(got))
	}
}

// The row has to say WHY it matched. Without it the list is a set of
// session titles and you are back to guessing which one you meant.
func TestHistoryQueryReturnsTheLineThatMatched(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "s-snip", launchRecord{Agent: "codex"}, "/tmp/a", now)
	appendPrompt("acp:1", "unrelated opening line", now)
	appendPrompt("acp:1", "the quokka protocol is what broke the parser", now.Add(time.Minute))
	waitForTranscriptWrites()

	got := historyQuery("quokka", 0, nil, false)
	if len(got) != 1 {
		t.Fatalf("search = %v, want one", ids(got))
	}
	if !strings.Contains(got[0].Snippet, "quokka protocol") {
		t.Errorf("snippet = %q, want the matching line", got[0].Snippet)
	}
	if strings.Contains(got[0].Snippet, "unrelated opening") {
		t.Errorf("snippet came from the wrong line: %q", got[0].Snippet)
	}
}

// A metadata match quotes nothing back: the row already shows the title
// and the directory, so repeating them as a "snippet" is noise.
func TestMetadataMatchCarriesNoSnippet(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "s-meta", launchRecord{Agent: "codex"}, "/home/mick/radio", now)
	writeSummary("s-meta", transcriptSummary{Agent: "codex", Cwd: "/home/mick/radio", Title: "Station list"})
	appendPrompt("acp:1", "nothing relevant here", now)
	waitForTranscriptWrites()

	got := historyQuery("station", 0, nil, false)
	if len(got) != 1 {
		t.Fatalf("search = %v, want one", ids(got))
	}
	if got[0].Snippet != "" {
		t.Errorf("metadata match carried snippet %q", got[0].Snippet)
	}
}

// Snippets are one line in a list, so a match inside a code block must
// not drag a wall of newlines into the row, and a long line is trimmed
// around the hit rather than sent whole.
func TestSnippetIsOneTidyLine(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "s-code", launchRecord{Agent: "codex"}, "/tmp/a", now)
	appendPrompt("acp:1", "```go\nfunc main() {\n\tprintln(\"quokka\")\n}\n```\n"+strings.Repeat("tail ", 200), now)
	waitForTranscriptWrites()

	got := historyQuery("quokka", 0, nil, false)
	if len(got) != 1 {
		t.Fatalf("search = %v", ids(got))
	}
	s := got[0].Snippet
	if strings.ContainsAny(s, "\n\t") {
		t.Errorf("snippet carries raw whitespace: %q", s)
	}
	if !strings.Contains(s, "quokka") {
		t.Errorf("snippet lost the term: %q", s)
	}
	if len(s) > 4*snippetRadius {
		t.Errorf("snippet is %d bytes, want a row-sized excerpt: %q", len(s), s)
	}
	if !strings.HasSuffix(s, "…") {
		t.Errorf("a trimmed snippet should say it was trimmed: %q", s)
	}
}

// excerpt cuts on byte offsets, so a multi-byte rune at the boundary
// must not become mojibake.
func TestExcerptDoesNotSplitRunes(t *testing.T) {
	s := strings.Repeat("é", 200) + "quokka" + strings.Repeat("ü", 200)
	at := strings.Index(s, "quokka")
	out := excerpt(s, at, len("quokka"))
	if !utf8.ValidString(out) {
		t.Errorf("excerpt produced invalid utf-8: %q", out)
	}
	if !strings.Contains(out, "quokka") {
		t.Errorf("excerpt lost the match: %q", out)
	}
}

// A resume rewrites the file; its header is the launch record the next
// resume reads back, so it keeps the connection, catalog and model.
func TestResumeKeepsTheLaunchRecord(t *testing.T) {
	withStateDir(t)
	now := time.Unix(1_700_000_000, 0)
	bindTranscript("acp:1", "sess-l", launchRecord{Agent: "opencode", Connection: "opencode@openrouter", Catalog: "openrouter-budget", Model: "coding"}, "/tmp", now)
	appendPrompt("acp:1", "hello", now)
	waitForTranscriptWrites()
	// A resume knows its connection but not its catalog.
	reconcileResume("acp:2", "sess-l", launchRecord{Agent: "opencode", Connection: "opencode@openrouter"}, "/tmp", now.Add(time.Minute))
	m, ok := readSessionMeta(transcriptPath("sess-l"))
	if !ok || m.Connection != "opencode@openrouter" || m.Catalog != "openrouter-budget" || m.LaunchModel != "coding" || m.Agent != "opencode" {
		t.Fatalf("after resume: %+v", m)
	}
}

// The attachment limit counts decoded bytes. Each JSONL reader must also
// accommodate the larger base64 representation and find the following row.
func TestResumeAfterLargePastedImage(t *testing.T) {
	withStateDir(t)
	now := time.Now()
	h := &hosted{key: "acp:1", cwd: t.TempDir()}
	const sid = "large-paste"
	launch := launchRecord{Agent: "codex"}
	bindTranscript(h.key, sid, launch, h.cwd, now)
	appendPrompt(h.key, "before", now)
	data := b64n(maxAttachImageBytes)
	if len(h.attachmentBlocks([]agentproto.PromptAttachment{{Type: "image", Mime: "image/png", Data: data}})) != 1 {
		t.Fatal("paste refused")
	}
	appendPrompt(h.key, "zxcafter", now)
	waitForTranscriptWrites()
	if _, ok := searchTranscript(sid, []string{"zxcafter"}); !ok {
		t.Error("search lost the next prompt")
	}
	grams, err := scanTranscriptGrams(transcriptPath(sid))
	if err != nil || !slices.Contains(grams, "zxc") {
		t.Errorf("missing index entry after image: %v", err)
	}
	if err := reconcileResume("acp:2", sid, launch, h.cwd, now); err != nil {
		t.Fatal(err)
	}
	got, err := loadTranscript(sid)
	if err != nil || len(got) != 3 || got[1].Text != data || got[2].Text != "zxcafter" {
		t.Fatalf("after resume: %d events, err=%v", len(got), err)
	}
}

func TestResumeRefusesPartialTranscript(t *testing.T) {
	withStateDir(t)
	const sid = "partial"
	path := transcriptPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("{\"kind\":\"meta\",\"session_id\":\"partial\"}\n{\"kind\":\"user\",\"seq\":1,\"text\":\"wombat\"}\n" + strings.Repeat("a", wire.MaxPayload+1) + "\n{\"kind\":\"user\",\"seq\":3}\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := historyQuery("wombat", 0, nil, false); len(got) != 1 {
		t.Fatal("incomplete index hid a readable match")
	}
	if err := reconcileResume("acp:2", sid, launchRecord{}, "/tmp", time.Now()); err == nil {
		t.Fatal("resume accepted partial history")
	}
	(&hosted{key: "acp:2", sessionID: sid}).noteSession("ended", time.Now())
	waitForTranscriptWrites()
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("partial read changed original (%d bytes remain): %v", len(got), err)
	}
	if transcriptSessionID("acp:2") != "" {
		t.Error("partial transcript bound for live appends")
	}
}

func TestResumeKeepsWritesAcrossSwap(t *testing.T) {
	withStateDir(t)
	const sid = "swap"
	now := time.Now()
	bindTranscript("old", sid, launchRecord{}, "/tmp", now)
	appendPrompt("old", "before", now)
	release, err := holdTranscript(sid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	if err := drainTranscript(sid); err != nil {
		t.Fatal(err)
	}
	appendPrompt("new", "before", now)
	tr := trans["new"]
	snapshot := slices.Clone(tr.events)
	rev := tr.rev
	// Reproduce a rename and a late adapter update during the disk rewrite.
	writeSummary(sid, transcriptSummary{UserTitle: "renamed", UserTitleSet: true})
	appendEvent("new", agentproto.Event{Kind: agentproto.EventMessage, Text: "during"}, now)
	waitForTranscriptWrites()
	if err := rewriteTranscript(sid, launchRecord{}, "/tmp", snapshot, now); err != nil {
		t.Fatal(err)
	}
	bindAfterRewrite("new", sid, tr, rev)
	release()
	release = nil
	appendPrompt("new", "after", now)
	waitForTranscriptWrites()
	got, err := loadTranscript(sid)
	if err != nil || len(got) != 3 || got[1].Text != "during" || got[2].Text != "after" {
		t.Fatalf("after swap: %+v err=%v", got, err)
	}
	if m, ok := readSessionMeta(transcriptPath(sid)); !ok || m.UserTitle != "renamed" {
		t.Fatalf("lost rename: %+v", m)
	}
}

func TestMalformedRowDoesNotAuthorizeRewrite(t *testing.T) {
	withStateDir(t)
	const sid = "bad-row"
	path := transcriptPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\"kind\":\"user\",\"seq\":1}\n{bad}\n{\"kind\":\"user\",\"seq\":3}\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := loadTranscript(sid); err != nil || len(got) != 2 {
		t.Fatal("expected tolerant display")
	}
	if err := reconcileResume("resume", sid, launchRecord{}, "/tmp", time.Now()); err == nil {
		t.Fatal("accepted malformed history")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatal("rewrote malformed file")
	}
}
