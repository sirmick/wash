package agentd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
)

// steerTimeout bounds the adapter's answer to a steer. It answers once the
// message is on the agent's input, not when the turn ends.
var steerTimeout = 30 * time.Second

func pendingID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// pendingView is the row's view of the prompts waiting for the turn to end.
func pendingView(pending []turn) []agentproto.PendingPrompt {
	if len(pending) == 0 {
		return nil
	}
	out := make([]agentproto.PendingPrompt, 0, len(pending))
	for _, t := range pending {
		text := t.displayText
		if text == "" {
			text = t.text
		}
		if len(text) > 2000 {
			text = text[:2000] + "…"
		}
		out = append(out, agentproto.PendingPrompt{ID: t.id, Text: text, Attachments: len(t.blocks)})
	}
	return out
}

// takePending removes the waiting prompt id, if it is still waiting.
func (h *hosted) takePending(id string) (turn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, t := range h.pending {
		if t.id == id {
			h.pending = append(h.pending[:i:i], h.pending[i+1:]...)
			return t, true
		}
	}
	return turn{}, false
}

// requeueFront puts t back at the head of the waiting prompts, where it
// was going before a steer that could not deliver it.
func (h *hosted) requeueFront(t turn) {
	h.mu.Lock()
	if h.turnLive || h.agentRunning {
		h.pending = append([]turn{t}, h.pending...)
		h.mu.Unlock()
		h.publishRow()
		return
	}
	h.mu.Unlock()
	h.submitPrompt(t)
}

// steerPending sends the waiting prompt id into the turn that is running
// now. Without steering a message typed mid-turn waits for the turn to end
// (the agent can be minutes into a wrong path); with it the agent sees the
// message at once and carries on in the same turn. The adapter decides:
// "injected" means the running turn has it; "promptRequired" means none was
// running (or the agent is in a turn of its own, which a prompt must not be
// sent into), so it goes back to the head of the queue and on as an
// ordinary prompt when the turn allows.
func (h *hosted) steerPending(id string) {
	if h.client == nil || !h.client.CanSteer() {
		return
	}
	t, ok := h.takePending(id)
	if !ok {
		return
	}
	h.publishRow()
	blocks := make([]acp.ContentBlock, 0, 1+len(t.blocks))
	if t.text != "" {
		blocks = append(blocks, acp.Text(t.text))
	}
	blocks = append(blocks, t.blocks...)
	ctx, cancel := context.WithTimeout(context.Background(), steerTimeout)
	defer cancel()
	res, err := h.client.Steer(ctx, h.sessionID, blocks...)
	switch {
	case err != nil:
		log.Printf("agentd: acp steer key=%s: %v", h.key, err)
		h.requeueFront(t)
		h.note("Could not send that message into the running turn (" + err.Error() + "); it is waiting for the turn to end instead.")
	case res.Outcome == "injected":
		log.Printf("agentd: acp steered key=%s", h.key)
		if h.conn != nil {
			pushEvent(h.conn, h.key, appendPrompt(h.key, t.text, time.Now()))
			queuePreviewPatch(h.key)
		} else {
			appendPrompt(h.key, t.text, time.Now())
		}
		h.note("Sent into the running turn: the agent saw it mid-turn, cutting short the step it was writing.")
		h.journal("agent.steer", "a waiting message was steered into the running turn")
	default:
		log.Printf("agentd: acp steer key=%s outcome=%s reason=%s: sent as a prompt", h.key, res.Outcome, res.Reason)
		h.requeueFront(t)
	}
}
