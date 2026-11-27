package agentd

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"time"

	"github.com/sirmick/wash/internal/acp"
)

// Turns the agent starts itself, and turns that will not end.
//
// Claude Code runs turns Wash did not send: a background task it started
// (Bash with run_in_background) wakes it when it finishes, and it answers in
// a turn of its own, with no session/prompt open. Wash only knew about turns
// it sent, so the session looked idle. A prompt sent into that turn is
// swallowed by claude-agent-acp 0.81.2: it never reaches the model and never
// settles, and a cancel alone does not release it (reproduced live
// 2026-09-28; the Redoubt FMT1 hang). Everything queued behind it waited for
// good. Claude Code reports its own run state as session_state_changed; the
// session asks for those messages (claudeStateMeta), and Wash holds prompts
// while the agent is running.
//
// A turn can still fail to end (an adapter bug not yet met), and a cancel
// that waited for its answer forever unstuck nothing. cancelTurn gives the
// agent cancelDeadline to end the turn, then ends it on Wash's side.

// claudeAdapter is claude-agent-acp's name at initialize.
const claudeAdapter = "@agentclientprotocol/claude-agent-acp"

// cancelDeadline is how long a cancelled turn has to end before Wash stops
// waiting for it. A variable for tests.
var cancelDeadline = 10 * time.Second

// claudeStateMeta adds the request for Claude Code's run state to a
// session's _meta, keeping whatever else it carries.
func claudeStateMeta(meta map[string]any) map[string]any {
	out := maps.Clone(meta)
	if out == nil {
		out = map[string]any{}
	}
	cc, _ := out["claudeCode"].(map[string]any)
	cc = maps.Clone(cc)
	if cc == nil {
		cc = map[string]any{}
	}
	cc["emitRawSDKMessages"] = []map[string]any{{"type": "system", "subtype": "session_state_changed"}}
	out["claudeCode"] = cc
	return out
}

// SDKMessage follows Claude Code's run state (acp.SDKMessages).
func (h *hosted) SDKMessage(_ context.Context, n acp.SDKMessageNotification) {
	h.heard.Store(time.Now().UnixMilli())
	var m struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		State   string `json:"state"`
	}
	if json.Unmarshal(n.Message, &m) != nil || m.Type != "system" || m.Subtype != "session_state_changed" {
		return
	}
	// requires_action is a turn waiting on a permission or a question: still
	// the agent's turn.
	h.agentState(m.State != "idle")
}

// agentState records whether the agent says it is running. Outside a turn
// of Wash's, running opens the agent's own turn and idle closes it; either
// way idle is when a held prompt goes.
func (h *hosted) agentState(running bool) {
	log.Printf("agentd: acp agent state key=%s running=%t", h.key, running)
	h.mu.Lock()
	h.agentRunning = running
	var next turn
	started, ended := false, false
	switch {
	case h.turnLive:
	case running && !h.ownTurn:
		h.openOwnTurnLocked()
		started = true
	case !running:
		if h.trailing != nil {
			h.trailing.Stop()
			h.trailing = nil
		}
		if h.ownTurn {
			h.endOwnTurnLocked("")
			ended = true
		}
		if len(h.pending) > 0 {
			next, h.pending = h.pending[0], h.pending[1:]
			h.turnLive = true
			h.rowState, h.rowReason = "working", ""
		}
	}
	h.mu.Unlock()
	if ended {
		flushTranscript(h.key)
	}
	h.publishRow()
	switch {
	case started:
		h.journal("agent.turn", "turn started by the agent")
	case ended:
		h.journal("agent.turn", "turn done (started by the agent)")
	}
	if !next.empty() {
		log.Printf("agentd: acp prompt released key=%s: the agent is idle", h.key)
		h.run(next)
	}
	if !running && workspaces != nil {
		workspaces.signal()
	}
}

// openOwnTurnLocked opens a turn the agent started itself. Caller holds mu,
// and publishes the row after unlocking.
func (h *hosted) openOwnTurnLocked() {
	h.ownTurn = true
	h.turnEnd = make(chan struct{})
	h.activityPhase = "working"
	h.activityTools = map[string]string{}
	h.rowState, h.rowReason = "working", ""
}

// trailingGrace is how long the agent may go on saying running after
// Wash's turn ends before that counts as a turn of its own.
var trailingGrace = 5 * time.Second

// trailingRunLocked arms a check when Wash's turn ends while the agent
// still says it is running. Claude Code reports running for Wash's own
// prompts and idle a moment after the answer, and a prompt in that gap
// waits for the idle. If the idle never comes, nothing could send again:
// the member looked idle (busy() is false), an interrupt found "no turn
// running", and every claim was refused, so queued mail sat for hours
// (Redoubt WASH-R25, NVL WASH-005). After trailingGrace the run becomes the
// agent's own turn: shown as working, counted by the supervisor, and ended
// by an interrupt. Caller holds mu.
func (h *hosted) trailingRunLocked() {
	if !h.agentRunning || h.turnLive || h.ownTurn {
		return
	}
	if h.trailing != nil {
		h.trailing.Stop()
	}
	grace := trailingGrace
	h.trailing = time.AfterFunc(grace, func() {
		h.mu.Lock()
		stuck := h.agentRunning && !h.turnLive && !h.ownTurn
		if stuck {
			h.openOwnTurnLocked()
		}
		h.mu.Unlock()
		if !stuck {
			return
		}
		h.publishRow()
		log.Printf("agentd: acp agent still running key=%s %s after Wash's turn; counted as its own turn", h.key, grace)
		h.journal("agent.turn", "turn started by the agent (it still reported running "+grace.String()+" after Wash's turn ended)")
	})
}

// endOwnTurnLocked closes the agent's own turn. Caller holds mu, and
// flushes the transcript and publishes the row after unlocking.
func (h *hosted) endOwnTurnLocked(reason string) {
	h.ownTurn = false
	close(h.turnEnd)
	h.turnEnd = nil
	h.rowState, h.rowReason = "done", reason
}

// busy reports a turn in progress, Wash's or the agent's own. Caller holds
// mu.
func (h *hosted) busy() bool { return h.turnLive || h.ownTurn }

// cancelTurn asks the agent to stop its turn and waits for the turn to end.
// If it has not ended within cancelDeadline, Wash ends it: it gives up its
// session/prompt call (the outcome is "abandoned", see promptHosted), or
// forgets the agent's own turn, so what is queued can go. running reports
// whether there was a turn to cancel.
func (h *hosted) cancelTurn() (running, abandoned bool, err error) {
	h.mu.Lock()
	end := h.turnEnd
	h.mu.Unlock()
	if end == nil {
		return false, false, nil
	}
	if err := h.client.Cancel(h.sessionID); err != nil {
		return true, false, err
	}
	select {
	case <-end:
		return true, false, nil
	case <-time.After(cancelDeadline):
	}
	h.mu.Lock()
	if h.turnEnd != end {
		h.mu.Unlock()
		return true, false, nil
	}
	own, abort := h.ownTurn, h.turnAbort
	if own {
		h.agentRunning = false
		h.endOwnTurnLocked("cancelled")
	} else if abort != nil {
		h.abandoned = true
	}
	h.mu.Unlock()
	if own {
		flushTranscript(h.key)
		h.publishRow()
	}
	log.Printf("agentd: acp turn abandoned key=%s own=%t: no end within %s of cancel", h.key, own, cancelDeadline)
	h.journal("agent.turn", "turn abandoned: the agent did not end it within "+cancelDeadline.String()+" of a cancel")
	if !own && abort != nil {
		abort()
		<-end
	}
	return true, true, nil
}
