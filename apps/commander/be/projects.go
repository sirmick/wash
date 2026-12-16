package commander

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sirmick/wash/internal/observe"
	"github.com/sirmick/wash/internal/places"
	"github.com/sirmick/wash/pkg/inference"
	"github.com/sirmick/wash/pkg/inference/activity"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

const viewerID = "com.wash.session-summary"

// Projects survive a router restart. Instance IDs (i-N) do not, so live
// membership and title pins must never be restored by bare ID from disk.
type project struct {
	Name     string `json:"name"`
	Excluded bool   `json:"excluded,omitempty"`
}
type membership struct {
	inherited bool
	Group     string `json:"group,omitempty"`
	app       string

	Project  string `json:"project,omitempty"`
	Manual   bool   `json:"manual,omitempty"`
	Title    string `json:"title,omitempty"`
	Pin      string `json:"pin,omitempty"`
	Brief    string `json:"brief,omitempty"`
	Provider string `json:"provider,omitempty"`
	At       int64  `json:"at,omitempty"`
	Source   string `json:"source,omitempty"`
}
type organization struct {
	sync.Mutex
	projects map[string]project
	members  map[string]membership
	viewer   string
	bus      *sdk.Bus
}
type edit struct {
	Remove   bool    `json:"remove,omitempty"`
	Instance string  `json:"instance"`
	Pin      *string `json:"pin"`
	Project  *string `json:"project"`
	ID       string  `json:"project_id"`
	Name     *string `json:"name"`
	Excluded *bool   `json:"excluded"`
}

func label(t string, n int) string {
	t = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, t)), " ")
	if v := []rune(t); len(v) > n {
		return string(v[:n])
	}
	return t
}
func projectPath() string {
	if configPath() == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath()), "commander-projects.json")
}
func newOrganization(bus *sdk.Bus) *organization {
	o := &organization{bus: bus, members: map[string]membership{}, projects: map[string]project{}}
	if data, err := os.ReadFile(projectPath()); err == nil {
		var projects map[string]project
		if json.Unmarshal(data, &projects) == nil && projects != nil {
			o.projects = projects
		}
	}
	return o
}
func (o *organization) saveLocked() error {
	path := projectPath()
	if path == "" {
		return errors.New("no config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(o.projects)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".projects-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func (o *organization) ensureLocked(name string) (string, bool) {
	name = label(name, 60)
	if name == "" || strings.EqualFold(name, "unclear") || strings.EqualFold(name, "unknown") {
		return "", false
	}
	for id, p := range o.projects {
		if strings.EqualFold(name, p.Name) {
			return id, false
		}
	}
	if len(o.projects) >= 128 {
		return "", false
	}
	id := contentHash(strings.ToLower(name))
	if _, exists := o.projects[id]; exists {
		id = contentHash(name + time.Now().String())
	}
	o.projects[id] = project{Name: name}
	return id, true
}
func (o *organization) apply(e edit) error {
	o.Lock()
	defer o.Unlock()
	if e.ID != "" {
		p, ok := o.projects[e.ID]
		if !ok {
			return errors.New("project no longer exists")
		}
		if e.Remove {
			for _, m := range o.members {
				if m.Project == e.ID {
					return errors.New("move the remaining windows before removing a project")
				}
			}
			delete(o.projects, e.ID)
			if err := o.saveLocked(); err != nil {
				o.projects[e.ID] = p
				return err
			}
			return nil
		}
		if e.Name != nil {
			name := label(*e.Name, 60)
			if name == "" {
				return errors.New("enter a project name")
			}
			for id, other := range o.projects {
				if id != e.ID && strings.EqualFold(name, other.Name) {
					return errors.New("project name already in use")
				}
			}
			p.Name = name
		}
		if e.Excluded != nil {
			p.Excluded = *e.Excluded
		}
		old := o.projects[e.ID]
		o.projects[e.ID] = p
		if err := o.saveLocked(); err != nil {
			o.projects[e.ID] = old
			return err
		}
		return nil
	}
	if e.Instance == "" || len(e.Instance) > 100 {
		return errors.New("select a window")
	}
	m := o.members[e.Instance]
	if e.Pin != nil {
		m.Pin = label(*e.Pin, 48)
	}
	if e.Project != nil {
		id, created := o.ensureLocked(*e.Project)
		if *e.Project != "" && id == "" {
			return errors.New("choose a valid project (limit 128)")
		}
		if created {
			if err := o.saveLocked(); err != nil {
				delete(o.projects, id)
				return err
			}
		}
		m.Project = id
		m.Manual = id != ""
		m.inherited = false
	}
	o.members[e.Instance] = m
	o.reconcileLocked(m.Group)
	return nil
}

// link records only a reporting window's own Places membership, even if
// there is no usable observation. No title, directory or model matching.
func (o *organization) link(from wire.Sender, group string) (changed, excluded bool) {
	if !places.Known(from.AppID) || from.InstanceID == "" || len(group) > 64 {
		return false, false
	}
	o.Lock()
	defer o.Unlock()
	m := o.members[from.InstanceID]
	if m.Group == group {
		return false, false
	}
	if m.Group != "" && m.Group != group {
		m.inherited = false
	}
	m.Group, m.app = group, from.AppID
	o.members[from.InstanceID] = m
	o.reconcileLocked(group)
	for _, peer := range o.members {
		if group != "" && peer.Group == group && o.projects[peer.Project].Excluded {
			return true, true
		}
	}
	return true, false
}

// Prefer the Agent's project. With no assigned Agent, prefer an explicit
// assignment, then a stable tie-breaker. Never overwrite a manual move.
// Keep the last assignment when a group dissolves.
func (o *organization) reconcileLocked(group string) {
	if group == "" {
		return
	}
	var best string
	score := 0
	for id, m := range o.members {
		if m.Group != group || m.Project == "" {
			continue
		}
		// A surviving peer can pass the original project to a new
		// companion even after the Agent has closed.
		rank := 1
		switch {
		case m.inherited:
		case m.app == places.AppAgent:
			rank = 4
		case m.Manual:
			rank = 3
		default:
			rank = 2
		}
		if rank > score || rank == score && id < best {
			best, score = id, rank
		}
	}
	if best == "" {
		return
	}
	for id, m := range o.members {
		if m.Group == group && !m.Manual && id != best {
			m.inherited = true
			m.Project = o.members[best].Project
			o.members[id] = m
		}
	}
}

func (o *organization) excluded(id string) bool {
	if o == nil {
		return false
	}
	o.Lock()
	defer o.Unlock()
	return o.projects[o.members[id].Project].Excluded
}
func (o *organization) forget(id string) {
	o.Lock()
	defer o.Unlock()
	delete(o.members, id)
	if o.viewer == id {
		o.viewer = ""
	}
}
func (o *organization) record(e wire.ObserveRosterEntry, source string, b activity.Brief, meta activity.Meta) error {
	if o == nil {
		return nil
	}
	o.Lock()
	defer o.Unlock()
	m := o.members[e.InstanceID]
	if o.projects[m.Project].Excluded {
		return nil
	}
	// Agent evidence takes precedence even if a companion answered first.
	if m.Project == "" || (m.inherited && m.app == places.AppAgent && !m.Manual) {
		id, added := o.ensureLocked(b.Project)
		if added {
			if err := o.saveLocked(); err != nil {
				delete(o.projects, id)
				return err
			}
		}
		if id != "" {
			m.Project = id
			m.inherited = false
		}
	}
	if t := label(b.Title, 40); t != "" && category(e.App) != "other" {
		m.Title = t
	}
	m.Brief = label(strings.TrimSpace(b.Goal+" "+b.Now), 512)
	m.Provider = meta.Provider
	m.At = time.Now().UnixMilli()
	m.Source = source
	o.members[e.InstanceID] = m
	o.reconcileLocked(m.Group)
	return nil
}

// Only short taskbar overrides travel through hostgw. Project membership
// and generated text go directly to the requesting Commander window.
func (o *organization) publish(st State) State {
	o.Lock()
	defer o.Unlock()
	st.Titles = map[string]string{}
	for id, m := range o.members {
		if m.Pin != "" {
			st.Titles[id] = m.Pin
		} else if !st.Settings.OriginalTitles && m.Title != "" {
			st.Titles[id] = m.Title
		}
	}
	if o.viewer != "" {
		_ = o.bus.EmitToBulk(wire.Recipient{InstanceID: o.viewer}, "commander.report", map[string]any{"projects": o.projects, "members": o.members, "settings": st.Settings, "stats": st.Stats})
	}
	return st
}

type transcriptCursor struct {
	Epoch    string `json:"epoch"`
	Revision uint64 `json:"revision"`
}
type agentInput struct {
	transcriptCursor
	Text      string `json:"text"`
	Directory string `json:"directory"`
}

func excerpt(ctx context.Context, bus *sdk.Bus, id string, cur transcriptCursor) (agentInput, error) {
	var result agentInput
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	err := sdk.Call(ctx, bus, wire.Recipient{AppID: "com.wash.agentd"}, "intelligence.excerpt", map[string]any{"instance": id, "epoch": cur.Epoch, "since": cur.Revision}, &result)
	return result, err
}

func category(app string) string {
	switch app {
	case "com.wash.ai":
		return "agent"
	case "com.wash.term":
		return "terminal"
	case "com.wash.fm", "com.wash.edit":
		return "files"
	default:
		return "other"
	}
}

// Select metadata from saved state rather than forwarding arbitrary blobs
// (which can contain search queries, document text, etc.).
func compact(e wire.ObserveRosterEntry, o wire.Observation, limit int) wire.Observation {
	// Files exports one directory. A saved path can instead point at a
	// selected file, so never fall back to that blob or pass through extra
	// export fields. Recompute the revision from the projected input.
	if e.App == places.AppFiles {
		var data struct {
			Directory string `json:"directory"`
		}
		if o.Source != wire.ObserveSourceExport || o.Truncated || json.Unmarshal([]byte(o.Content), &data) != nil || data.Directory == "" {
			return wire.Observation{Source: wire.ObserveSourceNone}
		}
		o.Content = observe.Redact(data.Directory)
		o.ContentType = "text/plain"
		o.Revision = contentHash(o.Content)
	}
	// A terminal embedded in an editor can be its most recent PTY.
	// Selecting file metadata must never opt that terminal into observation.
	if e.App == places.AppEditor && o.Source != wire.ObserveSourceAppState {
		return wire.Observation{Source: wire.ObserveSourceNone}
	}
	if o.Source == wire.ObserveSourceAppState {
		var data struct {
			Path   string `json:"path"`
			Active string `json:"active"`
		}
		_ = json.Unmarshal([]byte(o.Content), &data)
		o.Content = observe.Redact(strings.TrimSpace(data.Active + " " + data.Path))
		if o.Content == "" {
			o.Content = observe.Redact(e.Title)
		}
		o.ContentType = "text/plain"
		o.Revision = contentHash(o.Content)
	}
	if len(o.Content) > limit {
		cut := len(o.Content) - limit
		for cut < len(o.Content) && !utf8.RuneStart(o.Content[cut]) {
			cut++
		}
		o.Content = o.Content[cut:]
		o.Truncated = true
	}
	return o
}

type countedGenerator struct {
	generator activity.Generator
	scheduler *scheduler
	settings  Settings
	report    *report
}

func (g countedGenerator) Generate(ctx context.Context, r inference.Request) (inference.Result, error) {
	if err := ctx.Err(); err != nil {
		return inference.Result{}, err
	}
	if !g.scheduler.spend(g.settings) {
		g.report.skipped = "hourly budget spent"
		return inference.Result{}, errors.New(g.report.skipped)
	}
	g.report.requests++
	r.AllowHosted = g.settings.Hosted
	result, err := g.generator.Generate(ctx, r)
	g.scheduler.mu.Lock()
	stats := &g.scheduler.stats
	stats.InputTokens += result.Usage.InputTokens
	stats.OutputTokens += result.Usage.OutputTokens
	stats.ElapsedMS += result.ElapsedMS
	g.scheduler.mu.Unlock()
	return result, err
}
func (s Settings) allows(app string) bool { return !slices.Contains(s.Disabled, category(app)) }

func (o *organization) context(id string) (string, string) {
	o.Lock()
	defer o.Unlock()
	m := o.members[id]
	return observe.Redact(m.Brief), observe.Redact(o.projects[m.Project].Name)
}

// capture is shared by manual preview, refresh, and the automatic
// scheduler. A preview has no model, journal, cache or cursor side effects.
func (s *scheduler) capture(ctx context.Context, set Settings, e wire.ObserveRosterEntry, since transcriptCursor) (wire.Observation, transcriptCursor, error) {
	var obs wire.Observation
	var cursor transcriptCursor
	var err error
	if e.App == "com.wash.ai" && s.d.bus != nil {
		var a agentInput
		a, err = excerpt(ctx, s.d.bus, e.InstanceID, since)
		cursor = a.transcriptCursor
		if a.Text != "" {
			obs = wire.Observation{Source: "agent", Revision: fmt.Sprintf("%s:%d", a.Epoch, a.Revision), Content: observe.Redact(a.Directory) + "\n" + a.Text, ContentType: "text/plain"}
		}
	} else {
		obs, err = s.d.observe(ctx, e.InstanceID)
	}
	if s.d.org != nil {
		obs = compact(e, obs, set.InputKiB<<10)
	}
	return obs, cursor, err
}
func (s *scheduler) source(e wire.ObserveRosterEntry, o wire.Observation) activity.Source {
	x := activity.Source{AppID: e.App, Title: observe.Redact(e.Title), Kind: o.Source, ContentType: o.ContentType, Content: o.Content, Truncated: o.Truncated}
	if s.d.org != nil {
		x.Previous, x.Project = s.d.org.context(e.InstanceID)
	}
	return x
}
func (s *scheduler) preview(ctx context.Context) ([]activity.Source, error) {
	set := s.state().Settings
	roster, err := s.d.roster(ctx)
	if err != nil {
		return nil, err
	}
	out := []activity.Source{}
	size := 0
	for _, e := range roster.Instances {
		if !e.Eligible || !set.allows(e.App) || s.d.org.excluded(e.InstanceID) {
			continue
		}
		o, _, err := s.capture(ctx, set, e, transcriptCursor{})
		if err != nil {
			return nil, err
		}
		if o.Source == wire.ObserveSourceNone || o.Content == "" {
			continue
		}
		size += len(o.Content)
		if size > batchBytes || len(out) >= set.BatchMax {
			break
		}
		out = append(out, s.source(e, o))
	}
	return out, nil
}
