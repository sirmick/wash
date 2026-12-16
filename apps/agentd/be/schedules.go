package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
)

// The stored launch is private to agentd. A window or MCP caller can only
// schedule an existing session, never supply a different launch or privileges.
type scheduledTask struct {
	agentproto.Schedule
	Start      agentproto.AgentStart
	Selection  *agentproto.LaunchSelection
	Connection string
}

type scheduleStore struct {
	mu    sync.Mutex
	path  string
	lock  *os.File
	tasks map[string]scheduledTask
	err   error
}

var schedules = &scheduleStore{}

func openSchedules(path string) (*scheduleStore, error) {
	if path == "" {
		return nil, errors.New("no schedule state directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another Wash session owns schedules: %w", err)
	}
	s := &scheduleStore{path: path, lock: f, tasks: map[string]scheduledTask{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s.tasks)
	}
	if err != nil || s.tasks == nil {
		f.Close()
		return nil, fmt.Errorf("cannot load %s: %v", path, err)
	}
	for id, t := range s.tasks {
		if t.ID != id || t.SessionID == "" || t.Next <= 0 {
			f.Close()
			return nil, errors.New("invalid saved schedule")
		}
		if _, err := nextOccurrence(t.Schedule, time.Now()); err != nil {
			f.Close()
			return nil, err
		}
		if t.Result == "Running" {
			t.Result = "Interrupted"
			s.tasks[id] = t
		}
	}
	return s, nil
}

// Commit before dispatch. A crash may interrupt a report, but never
// automatically replays an occurrence whose effects are unknown.
func (s *scheduleStore) putLocked(t scheduledTask, remove bool) error {
	tasks := maps.Clone(s.tasks)
	if remove {
		delete(tasks, t.ID)
	} else {
		tasks[t.ID] = t
	}
	b, err := json.Marshal(tasks)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".schedules-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), s.path)
	}
	if err == nil {
		s.tasks = tasks
	}
	return err
}

func nextOccurrence(t agentproto.Schedule, now time.Time) (int64, error) {
	if strings.TrimSpace(t.Prompt) == "" || len(t.Prompt) > 16384 || len(t.Name) > 160 {
		return 0, errors.New("provide a task up to 16 KiB and a name up to 160 bytes")
	}
	switch t.Mode {
	case "fresh", "continue", "reset", "compact":
	default:
		return 0, errors.New("choose a session mode")
	}
	if (t.Every == "") == (t.Cron == "") {
		return 0, errors.New("choose either an interval or a cron expression")
	}
	if t.Every != "" {
		d, err := time.ParseDuration(t.Every)
		if err != nil || d < time.Minute || d%time.Minute != 0 {
			return 0, errors.New("use an interval in whole minutes, e.g. 15m or 2h")
		}
		// Anchor on the previous deadline, coalescing missed occurrences.
		if t.Next > 0 && t.Next <= now.UnixMilli() {
			return now.UnixMilli() + d.Milliseconds() - (now.UnixMilli()-t.Next)%d.Milliseconds(), nil
		}
		return now.Add(d).UnixMilli(), nil
	}
	if len(strings.Fields(t.Cron)) != 5 {
		return 0, errors.New("cron needs five fields: minute hour day month weekday")
	}
	zone := time.Local
	var err error
	if t.Timezone != "" {
		zone, err = time.LoadLocation(t.Timezone)
		if err != nil {
			return 0, err
		}
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	spec, err := parser.Parse(strings.Join(strings.Fields(t.Cron), " "))
	if err != nil {
		return 0, err
	}
	next := spec.Next(now.In(zone))
	if next.IsZero() {
		return 0, errors.New("no upcoming occurrence for this expression")
	}
	return next.UnixMilli(), nil
}

func (s *scheduleStore) views(sid string) []agentproto.Schedule {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agentproto.Schedule
	for _, t := range s.tasks {
		if sid == "" || sid == t.SessionID {
			out = append(out, t.Schedule)
		}
	}
	slices.SortFunc(out, func(a, b agentproto.Schedule) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (s *scheduleStore) edit(action string, in agentproto.Schedule, h *hosted, now time.Time) (agentproto.Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return agentproto.Schedule{}, s.err
	}
	var t scheduledTask
	for _, candidate := range s.tasks {
		if candidate.SessionID == in.SessionID {
			t = candidate
			break
		}
	}
	if in.ID != t.ID {
		return t.Schedule, errors.New("schedule changed, reopen the editor")
	}
	if action == "get" {
		return t.Schedule, nil
	}
	if t.ID == "" {
		if action != "save" || h == nil || h.workspaceMember || h.capability != "" || h.sessionID != in.SessionID || h.closing.Load() {
			return t.Schedule, errors.New("open an ordinary live agent to create a schedule")
		}
		t.ID = swarm.ID()
		t.SessionID = h.sessionID
		t.capture(h)
	}
	switch action {
	case "save":
		if in.Every != t.Every || in.Cron != t.Cron || in.Timezone != t.Timezone {
			t.Next = 0
		}
		t.Name, t.Prompt, t.Mode, t.Notify = in.Name, in.Prompt, in.Mode, in.Notify
		t.Every, t.Cron, t.Timezone = in.Every, in.Cron, in.Timezone
		if t.Mode == "compact" && h != nil && !h.supportsCommand("compact") {
			return t.Schedule, errors.New("this adapter does not advertise /compact")
		}
		if t.Mode == "" {
			t.Mode = "continue"
		}
		if strings.TrimSpace(t.Name) == "" {
			t.Name = firstLine(t.Prompt, 38)
		}
		next, err := nextOccurrence(t.Schedule, now)
		if err != nil {
			return t.Schedule, err
		}
		if t.Next == 0 {
			t.Next = next
		}
	case "run":
		if t.Result == "Running" {
			return t.Schedule, errors.New("already running")
		}
		t.Pending = true
	case "pause":
		t.Pending = false
		t.Paused = true
	case "resume":
		t.Paused = false
		if t.Next <= now.UnixMilli() {
			next, err := nextOccurrence(t.Schedule, now)
			if err != nil {
				return t.Schedule, err
			}
			t.Next = next
		}
	case "read":
		if !t.Unread {
			return t.Schedule, nil
		}
		t.Unread = false
	case "remove":
	default:
		return t.Schedule, errors.New("unknown schedule action")
	}
	return t.Schedule, s.putLocked(t, action == "remove")
}

func (t *scheduledTask) capture(h *hosted) {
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

func (s *scheduleStore) read(sid string) {
	for _, t := range s.views(sid) {
		if t.Unread {
			if _, err := s.edit("read", t, nil, time.Now()); err != nil {
				log.Printf("schedule: %v", err)
			}
		}
	}
}
