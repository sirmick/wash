package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"time"

	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/workspacemcp"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

func startSchedules(c *sdk.Conn, bus *sdk.Bus) {
	path := historyPath()
	if path != "" {
		path = filepath.Join(filepath.Dir(path), "agent-schedules.json")
	}
	s, err := openSchedules(path)
	if err != nil {
		log.Printf("agentd: schedules unavailable: %v", err)
		s = &scheduleStore{err: err}
	}
	schedules = s
	sdk.HandleFromVoid(bus, "agent_schedule", func(conn *sdk.Conn, _ string, req agentproto.AgentSchedule, from wire.Sender) error {
		var reply agentproto.ScheduleResult
		h := hostedBySession(req.Schedule.SessionID)
		var err error
		if !isManager(from.InstanceID) && (h == nil || from.InstanceID == "" || controllerFor(h.key) != from.InstanceID) {
			err = errors.New("edit this task in its Agent window or the Agents manager")
		} else {
			_, err = s.change(req.Action, req.Schedule, h)
		}
		if err != nil {
			reply.Error = err.Error()
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, reply)
	})
	if err != nil {
		return
	}
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-c.Done():
				s.lock.Close()
				return
			case now := <-tick.C:
				for _, t := range s.views("") {
					if due(t, now) {
						if err := s.dispatch(t, now, c); err != nil {
							log.Printf("schedule %s: %v", t.ID, err)
						}
					}
				}
			}
		}
	}()
}

func (s *scheduleStore) change(action string, t agentproto.Schedule, h *hosted) (agentproto.Schedule, error) {
	out, err := s.edit(action, t, h, time.Now())
	if err == nil && action != "get" {
		publishControllerViews()
	}
	return out, err
}

// The bridge binds the caller to its own hosted session. Never take a
// target session ID from the model.
func scheduleCall(h *hosted, call workspacemcp.Call) (any, error) {
	if h.workspaceMember || h.capability != "" {
		return nil, errors.New("members cannot manage schedules")
	}
	if err := workspacemcp.ValidateCall(call); err != nil {
		return nil, err
	}
	var args struct {
		Action string
		agentproto.Schedule
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return nil, err
	}
	args.SessionID = h.sessionID
	if existing := schedules.views(h.sessionID); len(existing) > 0 {
		if existing[0].Result == "Running" && args.Action != "get" {
			return nil, errors.New("a scheduled run cannot edit its schedule")
		}
		args.ID = existing[0].ID
	}
	return schedules.change(args.Action, args.Schedule, h)
}

func due(t agentproto.Schedule, now time.Time) bool {
	return t.Result != "Running" && (t.Pending || (!t.Paused && t.Next <= now.UnixMilli()))
}

// Reserve an idle turn before consuming a deadline. While busy, the original
// deadline stays due, so even a long approval wait costs one pending run.
func (s *scheduleStore) dispatch(view agentproto.Schedule, now time.Time, c *sdk.Conn) error {
	s.mu.Lock()
	t, ok := s.tasks[view.ID]
	if !ok || t.SessionID != view.SessionID {
		s.mu.Unlock()
		return errors.New("schedule no longer exists")
	}
	if !due(t.Schedule, now) {
		s.mu.Unlock()
		return nil
	}
	h := hostedBySession(t.SessionID)
	if h != nil {
		if h.closing.Load() || !h.sessionReady.Load() || h.background() != "" || !h.claim() {
			s.mu.Unlock()
			return nil
		}
		t.capture(h)
	}
	var err error
	if t.Next <= now.UnixMilli() {
		t.Next, err = nextOccurrence(t.Schedule, now)
	}
	if err == nil {
		t.Last, t.Result, t.Pending = now.UnixMilli(), "Running", false
		err = s.putLocked(t, false)
	}
	s.mu.Unlock()
	if err != nil {
		if h != nil {
			h.release()
		}
		return err
	}
	publishControllerViews()
	go s.execute(t, h, c)
	return nil
}

func (s *scheduleStore) execute(t scheduledTask, h *hosted, c *sdk.Conn) {
	var err error
	fresh := t.Mode == "fresh"
	command := ""
	if t.Mode == "compact" {
		command = "compact"
	}
	if t.Mode == "reset" {
		switch {
		case h != nil && h.supportsCommand("clear"):
			command = "clear"
		case h != nil && h.supportsCommand("reset"):
			command = "reset"
		default:
			fresh = true
		}
	}
	if h == nil && !fresh {
		if !beginResume(t.SessionID) {
			s.finish(t, c, "", "Session is reopening")
			return
		}
		rec := launchRecord{Agent: t.Start.Agent, Catalog: t.Start.Catalog, Model: t.Start.Model, Connection: t.Connection}
		rec.Selection = t.Selection
		h, err = resumeHosted(rec, t.Start.Cwd, t.SessionID, c)
		finishResume(t.SessionID)
		if err != nil {
			s.finish(t, c, "", err.Error())
			return
		}
		if controllerFor(h.key) == "" {
			h.setDetached(true)
		}
		if !h.claim() {
			s.finish(t, c, h.key, "Session busy")
			return
		}
	}
	if command == "compact" && !h.supportsCommand(command) {
		h.release()
		s.finish(t, c, h.key, "Adapter does not advertise /compact")
		return
	}
	if fresh {
		old := h
		h, err = s.replace(t, old, c)
		if err != nil {
			if old != nil {
				old.release()
			}
			s.finish(t, c, "", err.Error())
			return
		}
		t.SessionID = h.sessionID
	}
	stamp := t.Name + " · " + time.UnixMilli(t.Last).Format("2006-01-02 15:04 MST")
	h.note("Scheduled run · " + stamp)
	task := turn{text: t.Prompt}
	if fresh {
		_, _ = renameSession(h.key, h.sessionID, stamp, time.Now())
		task.text = withDefaultPrompt(loadDefaultPrompt(), task.text)
	}
	task.finished = func(result string) { s.finish(t, c, h.key, result) }
	if command != "" {
		h.run(turn{text: "/" + command, follow: &task, finished: task.finished})
	} else {
		h.run(task)
	}
}

func (h *hosted) supportsCommand(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, cmd := range h.commands {
		if cmd.Name == name {
			return true
		}
	}
	return false
}

func (s *scheduleStore) replace(t scheduledTask, old *hosted, c *sdk.Conn) (*hosted, error) {
	// Refuse catalog changes that would route this prompt to another provider.
	p, _, err := startProfile(hostedPolicy(), t.Start)
	if err != nil {
		return nil, err
	}
	if p.Provider != t.Start.Agent || p.Connection != t.Connection {
		return nil, errors.New("scheduled agent connection changed")
	}
	h, err := startSession(t.Start, c)
	if err != nil {
		return nil, err
	}
	if !h.claim() {
		h.retire()
		return nil, errors.New("new session busy")
	}
	s.mu.Lock()
	current, ok := s.tasks[t.ID]
	if !ok {
		err = errors.New("schedule removed")
	} else {
		current.SessionID = h.sessionID
		err = s.putLocked(current, false)
	}
	s.mu.Unlock()
	if err != nil {
		h.retire()
		return nil, err
	}
	h.setDetached(true)
	if old != nil {
		old.mu.Lock()
		old.replacement = h
		pending := old.pending
		old.pending = nil
		old.mu.Unlock()
		for _, message := range pending {
			h.submitPrompt(message)
		}
		if instance := controllerFor(old.key); instance != "" {
			if _, ok := claimController(h.key, instance); ok {
				if err := agentproto.Send(c, wire.Recipient{InstanceID: instance}, agentproto.Attach{Key: h.key}); err != nil {
					releaseController(instance)
					log.Printf("schedule attach: %v", err)
				}
			}
		}
		old.retire()
	}
	publishControllerViews()
	return h, nil
}

func (s *scheduleStore) finish(t scheduledTask, c *sdk.Conn, key, result string) {
	s.mu.Lock()
	current, ok := s.tasks[t.ID]
	if !ok {
		s.mu.Unlock()
		return
	}
	current.Result = result
	current.Unread = controllerFor(key) == ""
	err := s.putLocked(current, false)
	if err != nil {
		s.tasks[current.ID] = current
	} // An outcome write failure must not wedge future dispatch.
	s.mu.Unlock()
	if err != nil {
		log.Printf("schedule outcome: %v", err)
	}
	publishControllerViews()
	if current.Notify || result != "Completed" {
		desktop(c, agentproto.Notify{Key: key, Title: current.Name, Body: fmt.Sprintf("Scheduled run · %s", result)})
	}
}
