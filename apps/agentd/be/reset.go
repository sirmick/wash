package agentd

import (
	"errors"
	"log"
	"maps"

	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// Only launch settings survive a provider change. In particular, a
// per-session auto-approve switch never becomes a saved permission.
type restartSettings struct {
	Start      agentproto.AgentStart
	Selection  *agentproto.LaunchSelection
	Connection string
}

func (t *restartSettings) capture(h *hosted) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Start = agentproto.AgentStart{Agent: h.agent, Cwd: h.cwd, Catalog: h.catalog, Model: h.model, Mode: h.mode, Configs: map[string]string{}}
	if h.selection != nil {
		t.Start.LaunchOptions = maps.Clone(h.selection.Values)
	}
	for _, c := range h.configs {
		if c.CurrentValue != "" && (c.Category == "thought_level" || (c.Category == "model" && h.model == "")) {
			t.Start.Configs[c.ID] = c.CurrentValue
		}
	}
	t.Selection = h.selection
	t.Connection = h.connection
}

// Wash owns /reset. An advertised provider command is an ordinary prompt
// with no portable guarantee that the old context has actually gone.
func (h *hosted) requestReset() {
	if h.background() != "" || !h.claim() {
		h.note("Agent is busy. Wait for the agent to finish or stop it, then send /reset again.")
		return
	}
	go func() {
		var settings restartSettings
		settings.capture(h)
		next, err := schedules.resetSession(settings, h.sessionID, "", h, h.conn)
		if err != nil {
			h.note("Could not reset this conversation. " + err.Error())
			h.release()
			return
		}
		next.note("Conversation reset. The previous conversation is in History.")
		if prompt := loadDefaultPrompt(); prompt != "" {
			next.run(turn{text: prompt})
		} else {
			next.release()
		}
	}()
}

// The caller has claimed old, if live, and receives the new session claimed.
// Keep old intact until the new adapter is ready and any schedule has moved.
func (s *scheduleStore) resetSession(settings restartSettings, oldID, scheduleID string, old *hosted, c *sdk.Conn) (*hosted, error) {
	restricted := old != nil && (old.workspaceMember || old.capability != "")
	if restricted || workspaces != nil && workspaces.store != nil && workspaces.store.SharedView(oldID) != nil {
		return nil, errors.New("This session belongs to an active workspace. End the workspace before resetting it.")
	}
	h, err := startConfiguredSession(settings.Start, c, oldID, settings.Connection)
	if err != nil {
		return nil, err
	}
	if !h.claim() {
		h.retire()
		return nil, errors.New("new session busy")
	}
	if old != nil && (old.closing.Load() || lookupHosted(old.key) != old) {
		h.retire()
		return nil, errors.New("session ended during reset")
	}
	if err := s.moveSchedule(oldID, h.sessionID, scheduleID); err != nil {
		h.retire()
		return nil, err
	}
	h.replaceController(old, c)
	return h, nil
}

// Both /reset and an adapter restart keep the controller and queued prompts.
// The caller owns the turn claim on both sessions until the handoff completes.
func (h *hosted) replaceController(old *hosted, c *sdk.Conn) {
	h.setDetached(true)
	if old != nil {
		old.mu.Lock()
		old.replacement = h
		thinking := old.showThinking
		pending := old.pending
		old.pending = nil
		old.mu.Unlock()
		h.setShowThinking(thinking)
		for _, message := range pending {
			h.submitPrompt(message)
		}
		instance := controllerFor(old.key)
		for _, watcher := range transcriptWatchers(old.key) {
			if watcher != instance && c != nil {
				if err := agentproto.Send(c, wire.Recipient{InstanceID: watcher}, agentproto.SessionReplaced{Key: old.key, NewKey: h.key}); err != nil {
					log.Printf("reset watcher: %v", err)
				}
			}
		}
		if instance != "" {
			if _, ok := claimController(h.key, instance); ok {
				if err := agentproto.Send(c, wire.Recipient{InstanceID: instance}, agentproto.Attach{Key: h.key}); err != nil {
					releaseController(instance)
					log.Printf("reset attach: %v", err)
				}
			}
		}
		old.retire()
	}
	publishControllerViews()
}

// A manual reset may race a schedule edit. Move the latest saved task
// under the store lock, keeping its cadence, pause and pending state.
func (s *scheduleStore) moveSchedule(oldID, newID, required string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, current := range s.tasks {
		if current.SessionID == oldID && (required == "" || current.ID == required) {
			current.SessionID = newID
			current.Unread = false
			return s.putLocked(current, false)
		}
	}
	if required != "" {
		return errors.New("schedule removed")
	}
	return nil
}
