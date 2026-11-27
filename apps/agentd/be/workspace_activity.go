package agentd

import (
	"fmt"
	"log"
	"slices"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
)

func (h *hosted) observeWorkspaceActivity(u acp.SessionUpdate) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.busy() {
		return
	} // Late events must not resurrect a finished turn.
	switch u.SessionUpdate {
	case acp.UpdateAgentThoughtChunk:
		h.activityPhase = "thinking"
	case acp.UpdateAgentMessageChunk:
		h.activityPhase = "responding"
	case acp.UpdateToolCall, acp.UpdateToolCallUpdate:
		if u.ToolCallID == "" {
			return
		}
		if h.activityTools == nil {
			h.activityTools = map[string]string{}
		}
		if u.Status == acp.ToolStatusCompleted || u.Status == acp.ToolStatusFailed {
			delete(h.activityTools, u.ToolCallID)
			h.activityPhase = "working"
		} else if u.SessionUpdate == acp.UpdateToolCall || u.Status == acp.ToolStatusInProgress || u.Status == acp.ToolStatusPending {
			title := u.Title
			if title == "" {
				title = h.activityTools[u.ToolCallID]
			}
			h.activityTools[u.ToolCallID] = title
		}
	}
}

func workspaceMemberActivity(m swarm.Member, h *hosted, decision bool) (string, string) {
	if m.State != "available" {
		return m.State, ""
	}
	if h == nil {
		return "offline", ""
	}
	if h.closing.Load() {
		return "ended", ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.activityAsks > 0 || decision {
		return "needs-input", ""
	}
	if !h.busy() {
		// Work left running in the background outlives the turn: the
		// member is waiting on it, not idle.
		if bg := backgroundLabel(h.bgTasks); bg != "" {
			return "background", bg
		}
		if m.Waiting != "" {
			return "waiting-message", m.Waiting
		}
		return "idle", ""
	}
	if len(h.activityTools) > 0 {
		ids := make([]string, 0, len(h.activityTools))
		for id := range h.activityTools {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return "tool", h.activityTools[ids[0]]
	}
	if h.activityPhase != "" {
		return h.activityPhase, ""
	}
	return "working", ""
}
func workspaceRuntime(w *swarm.Workspace) (map[string]string, map[string]string, map[string]swarm.Usage) {
	activity, detail, usage := map[string]string{}, map[string]string{}, map[string]swarm.Usage{}
	decisions := map[string]bool{}
	for _, msg := range w.Messages {
		if msg.Type == "decision_request" && msg.State == "recorded" {
			decisions[msg.Sender] = true
		}
	}
	for _, m := range w.Members {
		h := hostedBySession(m.Session)
		activity[m.ID], detail[m.ID] = workspaceMemberActivity(m, h, decisions[m.ID])
		if m.Usage != nil {
			usage[m.ID] = *m.Usage
		}
		if h != nil {
			h.mu.Lock()
			used, size := h.used, h.size
			h.mu.Unlock()
			if used > 0 || size > 0 {
				usage[m.ID] = swarm.Usage{Used: used, Size: size}
			}
		}
	}
	return activity, detail, usage
}
func (ws *workspaceService) captureUsage(h *hosted) {
	h.mu.Lock()
	used, size := h.used, h.size
	h.mu.Unlock()
	if used == 0 && size == 0 {
		return
	}
	// Ordinary sessions have no workspace to checkpoint.
	found := false
	for _, w := range ws.store.Shared().Workspaces {
		if w.State == "ended" {
			continue
		}
		for _, m := range w.Members {
			if m.Session == h.sessionID {
				found = true
				break
			}
		}
	}
	if !found {
		return
	}
	if err := ws.store.RecordUsage(h.sessionID, used, size); err != nil {
		log.Printf("agentd: workspace usage checkpoint: %v", err)
	}
}

// Pending approvals for every teammate, independent of the selected preview.
func workspaceApprovals(w *swarm.Workspace) []agentproto.WorkspaceApproval {
	out := []agentproto.WorkspaceApproval{}
	if svc == nil {
		return out
	}
	byKey := map[string]string{}
	for _, m := range w.Members {
		if h := hostedBySession(m.Session); h != nil {
			byKey[h.key] = m.ID
		}
	}
	for _, ask := range svc.Snapshot().Asks {
		if id := byKey[ask.RowKey]; id != "" {
			out = append(out, agentproto.WorkspaceApproval{ID: ask.ID, MemberID: id, Tool: ask.Tool, Subject: ask.Subject, Detail: ask.Detail})
		}
	}
	return out
}

// defaultContextWarn is the share of a member's context window at which the
// orchestrator hears about it, unless the workspace says otherwise.
const defaultContextWarn = 0.6

// contextRewarn is how much more of the window a member uses between one
// warning and the next.
const contextRewarn = 0.1

// contextNudges tells each orchestrator when a member has used most of its
// context window: DOC1 found a lead at 630K by accident, after it had
// stalled. The fix then is a handoff and a fresh member. Once at the
// threshold, then at each further tenth: warned once, a member that kept
// working to 45% was never heard of again, and the orchestrator's one chance
// to time the handoff was wherever the first note had landed.
func (ws *workspaceService) contextNudges() {
	for _, w := range ws.store.Shared().Workspaces {
		if w.State != "active" {
			continue
		}
		warn := w.ContextWarn
		if warn == 0 {
			warn = defaultContextWarn
		}
		_, _, usage := workspaceRuntime(&w)
		for _, m := range w.Members {
			u, ok := usage[m.ID]
			if m.ID == w.Lead || m.State == "ended" || !ok || u.Size <= 0 {
				continue
			}
			share := float64(u.Used) / float64(u.Size)
			if share < warn {
				continue
			}
			step := int((share - warn) / contextRewarn)
			key := "context:" + m.ID
			if step > 0 {
				key = fmt.Sprintf("context:%s:%d", m.ID, step)
			}
			if slices.Contains(w.Nudged, key) {
				continue
			}
			body := fmt.Sprintf("%s has used %d%% of its context window (%d of %d tokens). Wash has queued it a checkpoint: it saves its work, writes its handoff and waits. Then end it and launch a replacement with handoff_from:%q.", m.Name, int(100*share), u.Used, u.Size, memberRef(m))
			if step > 0 {
				body = fmt.Sprintf("%s is still running at %d%% of its context window (%d of %d tokens). Have it write its handoff at the next commit boundary (member_update handoff), end it, and launch a replacement with handoff_from:%q.", m.Name, int(100*share), u.Used, u.Size, memberRef(m))
			}
			_ = ws.store.Mutate(workspaceLeadSession(w), false, func(w *swarm.Workspace, _ *swarm.Member) error {
				swarm.NudgeOnce(w, key, body)
				if step == 0 {
					autoCheckpoint(w, m.ID)
				}
				return nil
			})
			ws.signal()
		}
	}
}

// autoCheckpoint queues the checkpoint instruction for a member that has
// just crossed context_warn, as the lead of its next turn. Members were left
// to notice their own context: the warning went to the orchestrator, which
// had to send a checkpoint, and by then members had run out mid-task
// (switch-fw sched-rates, P4-4, P4-5, P7). This does not interrupt a running
// turn or supersede the orchestrator's instructions; a checkpoint already
// on its way (the orchestrator's) is enough.
func autoCheckpoint(w *swarm.Workspace, member string) {
	for _, msg := range w.Messages {
		if msg.Recipient == member && msg.Priority == "checkpoint" && (msg.State == "queued" || msg.State == "dispatched") {
			return
		}
	}
	if v, err := swarm.AddMessage(w, "wash", member, "instruction", checkpointInstruction+"\n\n(Sent by Wash: your context window passed the workspace's context_warn.)", "", "", ""); err == nil {
		v.Priority = "checkpoint"
	}
}

// memberRef is how a member is addressed: its key, or its id.
func memberRef(m swarm.Member) string {
	if m.Key != "" {
		return m.Key
	}
	return m.ID
}
