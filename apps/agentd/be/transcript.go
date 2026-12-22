// Session transcripts (docs/AGENT_APP.md §9, M4).
//
// The roster answers "what are my agents doing"; a transcript answers "what
// did THIS one say". They are different subscriptions on purpose:
//
//   - The roster is one small state pushed to every subscriber. A
//     transcript is large and per-session, so pushing it through the same
//     StateService would send every session's history to the sidebar.
//   - **Transcript subscribers must not count as roster subscribers.** The
//     ask queue defers when nobody is watching (ask.go), and if opening a
//     transcript pane changed that answer, watching an agent would silently
//     change how its permissions are decided. Two counters, deliberately.
//
// The buffer lives here rather than in the app so that a reload, a second
// window, and M6's terminal pane are all just another subscriber — none of
// them owns the history.
package agentd

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentclient"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// Transcripts are intentionally unbounded in agentd memory for the router's
// lifetime: if the viewer or session app crashes, the hosted agent keeps
// running and a later window should be able to replay everything agentd saw.
//
// Snapshot replay is still chunked below so one reattach cannot exceed the
// wire's per-frame limit.
var maxTranscriptSnapshotBytes = wire.MaxPayload / 4

// Watcher liveness. The router sends instance.gone when it tears down an app,
// and the TTL remains as a backstop for any older or missed lifecycle path.
// Watchers therefore re-affirm, exactly as the roster's own rows do, and one
// that goes quiet is dropped.
//
// Both numbers come from internal/agentclient, the host side of this
// protocol, so the service and every host read one clock — and one env
// seam (WASH_AGENT_WATCHER_TTL) shrinks it for tests that must prove a
// watcher outlives its own expiry.
var (
	watcherTTL     = agentclient.WatcherTTL()
	WatcherRefresh = agentclient.WatcherRefresh()
)

// maxImageBytes bounds one inline image. The transcript is held in memory
// and pushed over the router, so a multi-megabyte screenshot would cost
// both — and an image too big to show is better dropped with a note than
// silently wedging the session.
const maxImageBytes = 2 << 20

type transcript struct {
	// key is the roster key these events belong to. Held so push() can
	// persist without every call site threading it through — the store
	// maps key → session id, which is what the file is named for.
	key    string
	seq    uint64
	events []agentproto.Event
	// toolAt indexes tool events by their ACP tool-call id, so a
	// tool_call_update mutates the row it belongs to instead of appending
	// a second one.
	toolAt map[string]int
	// openMessage is the index of the message event still accumulating
	// chunks, or -1. Streaming a sentence arrives as many chunks; six
	// transcript lines for one sentence would be unreadable.
	openMessage int
	// unsaved says the open message has text not yet on disk; savedAt is
	// when it was last written. A streamed reply is written at most once
	// per messageSaveEvery and when it closes, not once per chunk: each
	// write is the whole message so far, so per-chunk writes grew the file
	// with the square of the reply (Redoubt: one reply written 187 times).
	unsaved bool
	savedAt time.Time
	// rev stamps changes (agentproto.Event.Rev): every append or in-place
	// change takes the next one, so a reconnecting window can say how much
	// it holds and be sent only what changed after. epoch names this run of
	// revs; it is new whenever they start over.
	rev   uint64
	epoch string
}

// touch stamps event i as just changed.
func (t *transcript) touch(i int) {
	t.rev++
	t.events[i].Rev = t.rev
}

// renumber starts a new epoch and re-stamps every event in order, for a
// history replaced wholesale (reloaded from disk).
func (t *transcript) renumber() {
	t.epoch = newEpoch()
	t.rev = 0
	for i := range t.events {
		t.touch(i)
	}
}

func newEpoch() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// messageSaveEvery bounds how much of a streaming reply a crash can lose.
const messageSaveEvery = time.Second

// closeMessage ends the open message, writing what is not yet on disk.
func (t *transcript) closeMessage() {
	t.saveMessage()
	t.openMessage = -1
}

// saveMessage writes the open message if it has unsaved text.
func (t *transcript) saveMessage() {
	if t.unsaved && t.openMessage >= 0 {
		persistEvent(t.key, t.events[t.openMessage])
	}
	t.unsaved = false
}

// flushTranscript writes a session's open message, for a turn that has
// ended with nothing after it to close the message.
func flushTranscript(key string) {
	transMu.Lock()
	defer transMu.Unlock()
	if t := trans[key]; t != nil {
		t.saveMessage()
	}
}

// transcriptDebug logs every streamed chunk with %q. Off unless
// WASH_AGENT_DEBUG is set — this is one line per chunk, which is many
// lines per sentence.
var transcriptDebug = os.Getenv("WASH_AGENT_DEBUG") != ""

var (
	transMu sync.Mutex
	trans   = map[string]*transcript{}
	// transSubs maps a session key to the instances watching it, and when
	// each was last heard from. Separate from the StateService's own
	// subscriber set — see the file comment.
	transSubs = map[string]map[string]time.Time{}
)

func newTranscript(key string) *transcript {
	return &transcript{key: key, toolAt: map[string]int{}, openMessage: -1, epoch: newEpoch()}
}

// appendPrompt records what the human sent, so the transcript reads as a
// conversation rather than a monologue.
func appendPrompt(key, text string, now time.Time) agentproto.Event {
	transMu.Lock()
	defer transMu.Unlock()
	t := trans[key]
	if t == nil {
		t = newTranscript(key)
		trans[key] = t
	}
	// A prompt always closes any open agent message: the turn is over.
	t.closeMessage()
	return t.push(agentproto.Event{Kind: agentproto.EventUser, Text: text, AtMS: now.UnixMilli()})
}

// appendEvent stores an event wash itself originated — a terminal it
// opened, a note about its own behaviour — and returns it stamped with a
// sequence number.
//
// Distinct from appendPrompt, which stores what the HUMAN typed and is what
// these callers used to borrow. Borrowing it meant the stored event kept
// Kind=user while only the pushed copy carried the real kind, so a live
// window showed one thing and a reloaded one showed another. That is
// invisible for a note and destructive for a terminal, whose channel id
// would be lost on reload.
func appendEvent(key string, e agentproto.Event, now time.Time) agentproto.Event {
	transMu.Lock()
	defer transMu.Unlock()
	t := trans[key]
	if t == nil {
		t = newTranscript(key)
		trans[key] = t
	}
	// Anything wash says closes an open agent message, for the same reason
	// a prompt does: the thread of that message is over.
	t.closeMessage()
	if e.AtMS == 0 {
		e.AtMS = now.UnixMilli()
	}
	return t.push(e)
}

// updateEvent rewrites a stored event in place and returns it, so a caller
// can push the result. Both hosts replace by seq, so an updated event lands
// where the original was rather than appearing twice.
func updateEvent(key string, seq uint64, mutate func(*agentproto.Event)) (agentproto.Event, bool) {
	transMu.Lock()
	defer transMu.Unlock()
	t := trans[key]
	if t == nil {
		return agentproto.Event{}, false
	}
	for i := range t.events {
		if t.events[i].Seq == seq {
			mutate(&t.events[i])
			t.touch(i)
			// Append the new version under the same seq; loading folds
			// last-write-wins, so the reloaded row matches the live one.
			persistEvent(t.key, t.events[i])
			return t.events[i], true
		}
	}
	// Fell off the front of the bounded history: nothing to update, and
	// nothing to say about it.
	return agentproto.Event{}, false
}

// appendUpdate folds one ACP notification into a session's transcript and
// returns the events to push, in order. Called on the ACP read path, so
// it must not block.
//
// Plural because one notification can produce several lines: a content
// block list carrying both an image and text is one update and two
// transcript entries. Returning a single event silently dropped the
// image from the LIVE push while still storing it, so it appeared only
// after a reload — the kind of bug that looks like a rendering problem.
func appendUpdate(key string, u acp.SessionUpdate, now time.Time) []agentproto.Event {
	transMu.Lock()
	defer transMu.Unlock()

	t := trans[key]
	if t == nil {
		t = newTranscript(key)
		trans[key] = t
	}

	switch u.SessionUpdate {
	case acp.UpdateAgentMessageChunk, acp.UpdateAgentThoughtChunk:
		kind := agentproto.EventMessage
		if u.SessionUpdate == acp.UpdateAgentThoughtChunk {
			kind = agentproto.EventThought
		}
		// Images arrive alongside text in the same content block list.
		// They are pushed as their own events, in order.
		var out []agentproto.Event
		for _, img := range u.Content.Images() {
			if len(img.Data) > maxImageBytes {
				log.Printf("agentd: image dropped key=%s mime=%s bytes=%d (over %d)", key, img.MimeType, len(img.Data), maxImageBytes)
				out = append(out, t.push(agentproto.Event{Kind: agentproto.EventMessage, Text: "[image too large to show]", AtMS: now.UnixMilli()}))
				continue
			}
			t.closeMessage()
			out = append(out, t.push(agentproto.Event{Kind: agentproto.EventImage, Mime: img.MimeType, Text: img.Data, AtMS: now.UnixMilli()}))
		}
		text := u.Content.String()
		if text == "" {
			return out
		}
		if transcriptDebug && len(u.Content) > 0 {
			log.Printf("agentd: content key=%s kinds=%v", key, u.Content.Kinds())
		}
		if transcriptDebug {
			// %q so a chunk that is exactly " " is visible as such. Chunk
			// boundaries are precisely where lost whitespace hides.
			log.Printf("agentd: chunk key=%s kind=%s text=%q", key, kind, text)
		}
		// Continue the open message when it is the same kind; a tool call
		// in between closes it, because the agent has moved on.
		if t.openMessage >= 0 && t.events[t.openMessage].Kind == kind {
			t.events[t.openMessage].Text += text
			t.touch(t.openMessage)
			// Continuation grows the event in place, so the accumulated
			// message is written again, not just its first chunk: at most
			// once per messageSaveEvery, and when it closes.
			t.unsaved = true
			if now.Sub(t.savedAt) >= messageSaveEvery {
				t.saveMessage()
				t.savedAt = now
			}
			return append(out, t.events[t.openMessage])
		}
		t.closeMessage()
		e := t.push(agentproto.Event{Kind: kind, Text: text, AtMS: now.UnixMilli()})
		t.openMessage = len(t.events) - 1
		t.savedAt = now
		return append(out, e)

	case acp.UpdateToolCall, acp.UpdateToolCallUpdate:
		t.closeMessage()
		// A tool can produce an image too — a screenshot, a chart. Its
		// content is nested one level deeper than a message's, which is
		// why Images() unwraps.
		var events []agentproto.Event
		for _, img := range u.Content.Images() {
			if len(img.Data) > maxImageBytes {
				log.Printf("agentd: image dropped key=%s mime=%s bytes=%d (over %d)", key, img.MimeType, len(img.Data), maxImageBytes)
				continue
			}
			events = append(events, t.push(agentproto.Event{Kind: agentproto.EventImage, Mime: img.MimeType, Text: img.Data, AtMS: now.UnixMilli()}))
		}
		// Codex reports writes on the running shell's ID. Give each write
		// its own row without taking over the shell's completion updates.
		var meta struct {
			Input *struct {
				Data string `json:"data"`
			} `json:"terminal_input"`
		}
		if len(u.Meta) > 0 && json.Unmarshal(u.Meta, &meta) == nil && meta.Input != nil {
			if meta.Input.Data != "" {
				events = append(events, t.push(agentproto.Event{
					Kind: agentproto.EventTool, ToolKind: "stdin", Text: meta.Input.Data,
					Status: "sent", AtMS: now.UnixMilli(),
				}))
			}
			if u.Status == "" && u.Title == "" && u.Kind == "" && len(u.Content) == 0 && len(u.Locations) == 0 {
				return events
			}
		}
		id := u.ToolCallID
		path, diff := toolPathAndDiff(u)
		if at, ok := t.toolAt[id]; ok && id != "" {
			// Update in place: a tool row moves pending → in_progress →
			// completed, it does not become three rows.
			ev := &t.events[at]
			if u.Title != "" {
				ev.Title = u.Title
			}
			if u.Kind != "" {
				ev.ToolKind = u.Kind
			}
			if u.Status != "" {
				ev.Status = u.Status
			}
			if txt := u.Content.String(); txt != "" {
				ev.Text = txt
			}
			if path != "" {
				ev.Path = path
			}
			if diff != "" {
				ev.Diff = diff
			}
			t.touch(at)
			// On disk too: a tool row stayed "pending" there for good.
			persistEvent(t.key, *ev)
			return append(events, *ev)
		}
		e := t.push(agentproto.Event{
			Kind:     agentproto.EventTool,
			ToolID:   id,
			ToolKind: u.Kind,
			Title:    u.Title,
			Status:   u.Status,
			Text:     u.Content.String(),
			Path:     path,
			Diff:     diff,
			AtMS:     now.UnixMilli(),
		})
		if id != "" {
			t.toolAt[id] = len(t.events) - 1
		}
		return append(events, e)
	}
	return nil
}

// toolPathAndDiff lifts what a tool call says about files: the first
// location it names (else the first diff's path), and its diff blocks
// rendered as one unified diff. The pair is what makes a tool row
// clickable and a change viewable.
func toolPathAndDiff(u acp.SessionUpdate) (path, diff string) {
	for _, l := range u.Locations {
		if l.Path != "" {
			path = l.Path
			break
		}
	}
	var sb strings.Builder
	for _, d := range u.Content.Diffs() {
		if path == "" {
			path = d.Path
		}
		if text := unifiedDiff(d.Path, d.Old, d.New); text != "" {
			sb.WriteString(text)
		}
	}
	return path, sb.String()
}

// push appends and stamps a sequence number.
func (t *transcript) push(e agentproto.Event) agentproto.Event {
	t.seq++
	e.Seq = t.seq
	t.events = append(t.events, e)
	t.touch(len(t.events) - 1)
	e = t.events[len(t.events)-1]
	// Persist as it happens (transcript_store.go). Safe under transMu:
	// this only appends to a channel, and the disk write is a different
	// goroutine's problem.
	persistEvent(t.key, e)
	return e
}

// snapshot copies a session's transcript for a new subscriber, falling
// back to the stored copy for a session that has been retired out of
// memory (transcript_store.go). That fallback is what lets retire() free
// the events at all: before persistence they had to be held forever,
// because agentd was the only place they existed.
func snapshot(key string) []agentproto.Event {
	events, _ := snapshotEpoch(key)
	return events
}

// snapshotEpoch is snapshot plus the epoch its revs belong to. A history
// read back from disk is stamped in file order under an epoch derived from
// the file's contents: a retired session no longer changes, so a window
// that re-subscribes to one it already holds is sent nothing.
func snapshotEpoch(key string) ([]agentproto.Event, string) {
	transMu.Lock()
	t := trans[key]
	if t != nil {
		out := append([]agentproto.Event(nil), t.events...)
		epoch := t.epoch
		transMu.Unlock()
		return out, epoch
	}
	transMu.Unlock()

	sid := transcriptSessionID(key)
	if sid == "" {
		return nil, ""
	}
	events, err := loadTranscript(sid)
	if err != nil {
		log.Printf("agentd: transcript load key=%s session=%s: %v", key, sid, err)
	}
	var maxSeq uint64
	for i := range events {
		events[i].Rev = uint64(i + 1)
		maxSeq = max(maxSeq, events[i].Seq)
	}
	return events, fmt.Sprintf("disk:%s:%d:%d", sid, len(events), maxSeq)
}

// transcriptLen is how many folded events a session has, for the history
// summary. Cheap: the count is the slice length, not a re-read.
func transcriptLen(key string) int {
	transMu.Lock()
	defer transMu.Unlock()
	if t := trans[key]; t != nil {
		return len(t.events)
	}
	return 0
}

// releaseTranscript frees a finished session's events. The conversation
// is not lost — it is on disk, and snapshot() reads it back on demand.
// The key→session binding deliberately SURVIVES, because that is what
// makes the fallback possible; it is two strings against a transcript
// that can run to megabytes.
func releaseTranscript(key string) {
	// Let queued writes land before dropping the only other copy.
	flushTranscript(key)
	waitForTranscriptWrites()
	dropEmitter(key)
	transMu.Lock()
	delete(trans, key)
	transMu.Unlock()
}

// sendTranscriptSnapshot ships a session's stored events to one window.
//
// Bulk, like the live events it precedes (see pushEvent): a replayed
// transcript is the single largest thing this service ever writes, and
// it must not be scheduled ahead of the frames that make the desktop
// feel alive. Both halves of the stream ride the same class so the
// snapshot cannot be overtaken by the events that follow it.
//
// since > 0 is a partial snapshot for a window already holding epoch's
// rows up to that rev: only the rows changed after it, never Reset, and one
// empty frame when nothing has — the window is waiting for an answer.
func transcriptSnapshotMsgs(key string, events []agentproto.Event, epoch string, since uint64) []agentproto.TranscriptSnapshot {
	if since > 0 {
		var changed []agentproto.Event
		for _, e := range events {
			if e.Rev > since {
				changed = append(changed, e)
			}
		}
		events = changed
	}
	if len(events) == 0 {
		return []agentproto.TranscriptSnapshot{{Key: key, Reset: since == 0, Events: []agentproto.Event{}, Epoch: epoch, Since: since}}
	}
	var out []agentproto.TranscriptSnapshot
	var batch []agentproto.Event
	var bytes int
	reset := since == 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		out = append(out, agentproto.TranscriptSnapshot{
			Key:    key,
			Reset:  reset,
			Events: append([]agentproto.Event(nil), batch...),
			Epoch:  epoch,
			Since:  since,
		})
		reset = false
		batch = batch[:0]
		bytes = 0
	}
	for _, e := range events {
		n := encodedEventSize(e)
		if len(batch) > 0 && bytes+n > maxTranscriptSnapshotBytes {
			flush()
		}
		batch = append(batch, e)
		bytes += n
	}
	flush()
	return out
}

func encodedEventSize(e agentproto.Event) int {
	b, err := json.Marshal(e)
	if err != nil {
		return len(e.Text) + 256
	}
	return len(b) + 64
}

// forgetTranscriptWatchers drops live subscriptions for a session without
// deleting the buffered transcript. Ending or detaching a viewer is not data
// loss; a later reattach replays from trans.
func forgetTranscriptWatchers(key string) {
	transMu.Lock()
	delete(transSubs, key)
	transMu.Unlock()
}

// transcriptWatchers is who to push an event to.
func transcriptWatchers(key string) []string {
	transMu.Lock()
	defer transMu.Unlock()
	subs := transSubs[key]
	if len(subs) == 0 {
		return nil
	}
	now := time.Now()
	out := make([]string, 0, len(subs))
	for id, seen := range subs {
		if now.Sub(seen) > watcherTTL {
			delete(subs, id)
			log.Printf("agentd: transcript watcher expired instance=%s key=%s", id, key)
			continue
		}
		out = append(out, id)
	}
	if len(subs) == 0 {
		delete(transSubs, key)
	}
	return out
}

// transcriptSubscriberCount is diagnostic only. It must never be confused
// with svc.SubscriberCount(), which is what decides whether a permission
// question can be asked at all.
func transcriptSubscriberCount(key string) int {
	transMu.Lock()
	defer transMu.Unlock()
	return len(transSubs[key])
}

func registerTranscriptHandlers(bus *sdk.Bus) {
	sdk.HandleFromVoid(bus, "transcript_subscribe", func(conn *sdk.Conn, _ string, req agentproto.TranscriptSubscribe, from wire.Sender) error {
		if from.InstanceID == "" || req.Key == "" {
			return nil
		}
		fresh := affirmWatcher(req.Key, from.InstanceID, time.Now())
		if !fresh && !req.Replay {
			// A keepalive from a window that already has the history.
			// Re-sending a whole transcript every 15s would be absurd.
			return nil
		}

		// Worth a line, unlike the keepalive above: this is a window
		// actually taking up a session — a first attach, a reload
		// re-subscribing, or a second window joining. The unsubscribe
		// side has always logged; this is the other half, and it is what
		// lets a test tell "the browser came back and asked again" from
		// "the FE still had the transcript from before".
		log.Printf("agentd: transcript subscribed instance=%s key=%s replay=%v since=%d", from.InstanceID, req.Key, req.Replay, req.Since)

		// Reply with the history so a reload, or a second window, starts
		// where the session actually is rather than empty. The history is
		// unbounded server-side, so replay is chunked into bounded frames;
		// a window that says what it holds gets only what changed since.
		return sendTranscriptSnapshot(conn, from.InstanceID, req.Key, req.Epoch, req.Since)
	})
}

// affirmWatcher records that instance is watching key as of now, and
// reports whether that is news. A watcher the TTL already dropped counts
// as fresh again — which is exactly what a keepalive that arrives late
// must do: the window is still there, so it gets its snapshot back rather
// than silence.
func affirmWatcher(key, instance string, now time.Time) (fresh bool) {
	transMu.Lock()
	defer transMu.Unlock()
	if transSubs[key] == nil {
		transSubs[key] = map[string]time.Time{}
	}
	seen := transSubs[key][instance]
	fresh = seen.IsZero() || now.Sub(seen) > watcherTTL
	transSubs[key][instance] = now
	return fresh
}

// forgetInstanceTranscripts drops every subscription held by a window that
// went away without unsubscribing — a closed tab, a crashed browser.
func forgetInstanceTranscripts(instance string) {
	transMu.Lock()
	defer transMu.Unlock()
	for key, subs := range transSubs {
		if _, ok := subs[instance]; ok {
			delete(subs, instance)
			log.Printf("agentd: transcript unsubscribed instance=%s key=%s (gone)", instance, key)
		}
		if len(subs) == 0 {
			delete(transSubs, key)
		}
	}
}
