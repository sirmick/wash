package agentd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentproto"
)

func (h *hosted) blueRequested() bool {
	return h.agent == "codex" && h.selection != nil && h.selection.Values["access_program"] == "daybreak_blue"
}

func codexSessionModel(options []acp.ConfigOption) string {
	for _, o := range options {
		if o.Category == "model" {
			return o.CurrentValue
		}
	}
	return ""
}

func (h *hosted) canSwitchProgram() bool {
	return h.agent == "codex" && h.connection == "" && !h.workspaceMember && h.capability == "" && h.client != nil && h.client.Capabilities().LoadSession
}

// Use the published discovery snapshot here. Reading the filesystem under
// the roster lock would put model discovery on every transcript update.
func (h *hosted) daybreakState(options []acp.ConfigOption, adapters []agentproto.Adapter) string {
	if !h.canSwitchProgram() {
		return ""
	}
	if h.switching.Load() {
		return "switching"
	}
	// Retain the way out even if discovery has since stopped offering Blue.
	if h.blueRequested() {
		return "on"
	}
	model := codexSessionModel(options)
	for _, a := range adapters {
		if a.ID == "codex" && model != "" && validateOptions(a.LaunchOptions, "", model, blueValues()) == nil {
			return "off"
		}
	}
	return ""
}

func blueValues() map[string]string { return map[string]string{"access_program": "daybreak_blue"} }

func (h *hosted) requestDaybreak(on bool) {
	if !h.canSwitchProgram() || !h.sessionReady.Load() || h.blueRequested() == on || h.switching.Load() {
		return
	}
	if h.background() != "" || !h.claim() {
		h.note("Wait for Codex to finish before changing Daybreak Blue.")
		return
	}
	h.switching.Store(true)
	h.publishRow()
	go func() {
		next, err := h.reopenCodex(on)
		if err != nil {
			h.switching.Store(false)
			if !h.closing.Load() {
				select {
				case <-h.client.Done():
					return
				default:
				}
				h.note("Daybreak Blue was not changed. " + err.Error())
				h.release()
				h.publishRow()
			}
			return
		}
		next.replaceController(h, h.conn)
		next.noteSession("", time.Now())
		if on {
			next.note("Daybreak Blue requested for " + next.selection.Model + ". Codex determines access.")
		} else {
			next.note("Daybreak Blue turned off.")
		}
		next.release()
	}()
}

// CODEX_CONFIG belongs to the process. Prepare another adapter and verify
// its settings before handing over the window. Never send a test prompt.
func (old *hosted) reopenCodex(on bool) (_ *hosted, resultErr error) {
	if workspaces != nil && workspaces.store != nil && workspaces.store.SharedView(old.sessionID) != nil {
		return nil, errors.New("End the active workspace before changing its access program.")
	}
	before := old.snapshot()
	model := codexSessionModel(before.configs)
	if model == "" {
		return nil, errors.New("Codex has not reported a model.")
	}
	launch := sessionLaunch{catalog: old.catalog, model: old.model}
	if on {
		sel, err := selectLaunch(old.agent, old.connection, model, blueValues())
		if err != nil {
			return nil, err
		}
		launch.selection = sel
	}
	h, err := dialAdapterCapability("codex", old.cwd, old.conn, launch)
	if err != nil {
		return nil, err
	}
	released := false
	defer func() {
		if resultErr == nil {
			return
		}
		h.stop()
		releaseTranscript(h.key)
		if released && !old.closing.Load() {
			// A failed load or settings restore must not strand the controller
			// on a closed thread. Use a fresh deadline even on timeout.
			ctx, cancel := context.WithTimeout(context.Background(), initTimeout)
			defer cancel()
			res, e := old.client.LoadSession(ctx, old.sessionID, old.cwd, old.mcp, old.sessionMeta)
			if e == nil {
				e = old.restoreCodexSettings(ctx, before, res)
			}
			old.staging.Store(false)
			if e != nil {
				old.note("Codex could not restore the previous settings. Reopen this session from History.")
				old.stop()
				resultErr = errors.Join(resultErr, e)
			}
		}
	}()
	if !h.client.Capabilities().LoadSession {
		return nil, errors.New("This Codex adapter cannot reopen conversations.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), initTimeout)
	defer cancel()
	// The live Wash transcript already includes this history and local notes.
	// Do not append the provider's replay a second time.
	h.staging.Store(true)
	var res acp.LoadSessionResponse
	if old.unprompted.Load() {
		// Codex does not persist a thread until the first user turn. Only a
		// known-new session can take this path, never a failed history load.
		fresh, e := h.client.NewSession(ctx, h.cwd, h.mcp, h.sessionMeta)
		if e != nil {
			return nil, e
		}
		if fresh.SessionID == "" || fresh.SessionID == old.sessionID {
			return nil, errors.New("Codex did not return a new session ID.")
		}
		h.sessionID = fresh.SessionID
		h.unprompted.Store(true)
		res.ConfigOptions, res.Modes = fresh.ConfigOptions, fresh.Modes
	} else {
		h.sessionID = old.sessionID
		res, err = h.client.LoadSession(ctx, h.sessionID, h.cwd, h.mcp, h.sessionMeta)
		// Release our writer only for an explicit conflict. Other failures
		// leave the current adapter and its session untouched.
		if acp.ErrorReason(err) == "thread_active_writer" {
			old.staging.Store(true)
			if e := old.client.CloseSession(ctx, old.sessionID); e != nil {
				old.staging.Store(false)
				return nil, fmt.Errorf("Could not release the Codex thread: %w", e)
			}
			released = true
			res, err = h.client.LoadSession(ctx, h.sessionID, h.cwd, h.mcp, h.sessionMeta)
		}
		if err != nil {
			return nil, fmt.Errorf("Could not reopen Codex: %w", err)
		}
	}
	if err := h.restoreCodexSettings(ctx, before, res); err != nil {
		return nil, err
	}
	if old.closing.Load() || lookupHosted(old.key) != old || controllerFor(old.key) == "" || !h.claim() {
		return nil, errors.New("The session changed during the switch.")
	}
	select {
	case <-h.client.Done():
		return nil, errors.New("The replacement Codex adapter exited.")
	default:
	}
	flushTranscript(old.key)
	if h.sessionID == old.sessionID {
		record := h.record()
		record.replaceSelection = true
		if err := reconcileResume(h.key, h.sessionID, record, h.cwd, time.Now()); err != nil {
			return nil, err
		}
		mutateState(func(s *agentproto.State) {
			for i := range history {
				if history[i].SessionID == h.sessionID {
					history[i].Selection = h.selection
					historyDirty = true
				}
			}
			s.Recent = publishHistory()
		})
	} else {
		if err := schedules.moveSchedule(old.sessionID, h.sessionID, ""); err != nil {
			return nil, err
		}
		bindTranscript(h.key, h.sessionID, h.record(), h.cwd, time.Now())
	}
	// The new session is still unpublished and its notifications are
	// suppressed. Copy only settings and context for this conversation.
	old.mu.Lock()
	h.userTitle, h.title = old.userTitle, old.title
	h.extraRoots = slices.Clone(old.extraRoots)
	h.commands = slices.Clone(old.commands)
	h.used, h.size = old.used, old.size
	h.yolo, h.showThinking = old.yolo, old.showThinking
	old.mu.Unlock()
	h.detached = true
	h.register()
	h.staging.Store(false)
	if workspaces != nil {
		workspaces.bindSession(h)
	}
	h.setState("done", "resumed")
	h.sessionReady.Store(true)
	go h.watchExit()
	return h, nil
}

func (h *hosted) restoreCodexSettings(ctx context.Context, before rowSnapshot, res acp.LoadSessionResponse) error {
	model := codexSessionModel(before.configs)
	if before.mode != "" && before.mode != res.Modes.CurrentModeID {
		if err := h.client.SetMode(ctx, h.sessionID, before.mode); err != nil {
			return fmt.Errorf("Could not restore approval mode: %w", err)
		}
		res.Modes.CurrentModeID = before.mode
	}
	// Model first: changing it may reset reasoning effort or other settings.
	options := res.ConfigOptions
	for _, modelPass := range []bool{true, false} {
		for _, want := range before.configs {
			if (want.Category == "model") != modelPass || want.CurrentValue == "" {
				continue
			}
			i := slices.IndexFunc(options, func(o acp.ConfigOption) bool { return o.ID == want.ID })
			if i < 0 {
				return fmt.Errorf("Codex no longer offers %s.", want.Name)
			}
			if options[i].CurrentValue == want.CurrentValue {
				continue
			}
			updated, e := h.client.SetConfigOption(ctx, h.sessionID, want.ID, want.CurrentValue)
			if e != nil {
				return fmt.Errorf("Could not restore %s: %w", want.Name, e)
			}
			options = updated.ConfigOptions
		}
	}
	if codexSessionModel(options) != model {
		return fmt.Errorf("Codex did not restore model %q.", model)
	}
	for _, want := range before.configs {
		if want.CurrentValue != "" && !slices.ContainsFunc(options, func(o acp.ConfigOption) bool { return o.ID == want.ID && o.CurrentValue == want.CurrentValue }) {
			return fmt.Errorf("Codex did not restore %s.", want.Name)
		}
	}
	// Responses and notifications are dispatched independently. Finish
	// consuming the replay before accepting live transcript events.
	if err := h.client.DrainNotifications(ctx); err != nil {
		return err
	}
	h.applyModes(res.Modes)
	h.applyConfigs(options)
	return h.verifyLaunch()
}
