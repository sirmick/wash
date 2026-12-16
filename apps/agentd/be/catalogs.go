package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// Catalogs: where a model comes from. The launcher picks a catalog and a
// model instead of an adapter and a model id; a workspace has one catalog,
// and its members say "model":"coding" instead of carrying model strings.
//
// A catalog is one of two things:
//
//   - an adapter's own list ("Anthropic": Claude Code direct, "OpenRouter":
//     OpenCode through the OpenRouter connection). Its models are whatever
//     that adapter reported the last time it ran here (adapter memory), so
//     nothing is pinned and nothing goes stale;
//   - a curated set of three slots, frontier, coding and small ("Anthropic
//     pro", "OpenRouter budget"), each a model on an adapter with an effort.
//     A slot is a model and nothing else: what a session may DO (read-only,
//     no subagents, auto-approval) is a property of one launch, never of the
//     catalog.
//
// A slot is a swarm.AgentProfile, the type a member's launch settings use.
// The defaults are data (catalogs.json), because model names churn faster
// than code should; agents.json's `catalogs` replaces a catalog by id, whole,
// or adds one, which is what the Agents window's Setup tab writes.

// Slots, in launcher order. A curated catalog starts on frontier by default.
var slotNames = []string{"frontier", "coding", "small"}

const defaultSlot = "frontier"

// Catalog is one catalog as catalogs.json and agents.json write it.
type Catalog struct {
	Name string `json:"name"`
	// Adapter and Connection make an auto catalog; Slots a curated one.
	Adapter    string `json:"adapter,omitempty"`
	Connection string `json:"connection,omitempty"`
	// ShowThinking is an auto catalog's (its models all open their
	// thinking by default); a curated catalog's slots say it each.
	ShowThinking bool                          `json:"show_thinking,omitempty"`
	Slots        map[string]swarm.AgentProfile `json:"slots,omitempty"`
}

func (c Catalog) auto() bool { return len(c.Slots) == 0 }

// loadCatalogs is the built-in catalogs with agents.json's over them, by
// id: an entry there replaces the whole catalog, so the file says exactly
// what the Setup tab showed when it was saved. A catalog that fails
// validation is returned with its error rather than dropped, so the launcher
// can grey it with the reason instead of it silently vanishing.
func loadCatalogs(pol agentpolicy.Policy) (map[string]Catalog, map[string]error) {
	catalogs := map[string]Catalog{}
	for id, c := range builtinLaunch.Catalogs {
		catalogs[id] = Catalog{Name: c.Name, Adapter: c.Adapter, Connection: c.Connection, ShowThinking: c.ShowThinking, Slots: maps.Clone(c.Slots)}
	}
	bad := map[string]error{}
	for id, raw := range pol.Catalogs {
		var c Catalog
		if err := decodeWorkspace(raw, &c); err != nil {
			bad[id] = fmt.Errorf("agents.json catalog %q: %w", id, err)
			continue
		}
		catalogs[id] = c
	}
	for id, c := range catalogs {
		if _, done := bad[id]; done {
			continue
		}
		if err := validateCatalog(pol, c); err != nil {
			bad[id] = fmt.Errorf("catalog %q: %w", id, err)
		}
	}
	return catalogs, bad
}

// validateCatalog: a name, and either an adapter (with a connection that
// exists for it) or all three slots, each passing the member profile rules
// with adapters and connections that exist and no permission settings.
// Auto-approval is granted per launch by a session that has it; a global
// catalog handing it to every launch would be a standing yes nobody gave.
func validateCatalog(pol agentpolicy.Policy, c Catalog) error {
	if !swarm.ValidText(c.Name, 80) {
		return errors.New("needs a name")
	}
	if c.auto() {
		if err := knownProvider(c.Adapter); err != nil {
			return err
		}
		return knownConnection(pol, c.Adapter, c.Connection)
	}
	if c.Adapter != "" || c.Connection != "" {
		return errors.New("a catalog is an adapter or three slots, not both")
	}
	for id := range c.Slots {
		if !slices.Contains(slotNames, id) {
			return fmt.Errorf("unknown slot %q; slots are %v", id, slotNames)
		}
	}
	for _, id := range slotNames {
		s, ok := c.Slots[id]
		if !ok {
			return fmt.Errorf("has no %s slot", id)
		}
		if err := swarm.ValidateProfile(s); err != nil {
			return fmt.Errorf("slot %s: %w", id, err)
		}
		if err := knownProvider(s.Provider); err != nil {
			return fmt.Errorf("slot %s: %w", id, err)
		}
		if len(s.LaunchOptions) > 0 {
			return fmt.Errorf("slot %s: select launch options per agent", id)
		}
		if s.Approval != "" || s.Capability != "" || s.Subagents != "" || len(s.Configs) > 0 {
			return fmt.Errorf("slot %s: a slot is a model only; approval, capability, subagents and configs are a member's", id)
		}
		if err := knownConnection(pol, s.Provider, s.Connection); err != nil {
			return fmt.Errorf("slot %s: %w", id, err)
		}
	}
	return nil
}

// resolveCatalog is the launch settings for a model of one catalog: a slot
// of a curated catalog by name (frontier when empty), else a model id on
// the catalog's adapter — an auto catalog's, or a curated catalog's
// frontier slot's adapter and connection. A copy the caller may change.
func resolveCatalog(catalogs map[string]Catalog, bad map[string]error, id, model string) (swarm.AgentProfile, error) {
	if err := bad[id]; err != nil {
		return swarm.AgentProfile{}, err
	}
	c, ok := catalogs[id]
	if !ok {
		return swarm.AgentProfile{}, fmt.Errorf("unknown catalog %q", id)
	}
	if c.auto() {
		// An adapter's own list has no slots. Passed through, "coding"
		// reached the adapter as a model id: preview passed and the launch
		// failed. Refused here, preview says it, naming the catalogs that
		// do have the slot on this adapter.
		if slices.Contains(slotNames, model) {
			return swarm.AgentProfile{}, fmt.Errorf("catalog %q is %s's own model list and has no slots; name a model id it offers (view=state config_options), or a catalog with slots%s", id, c.Adapter, curatedFor(catalogs, bad, c.Adapter))
		}
		return swarm.AgentProfile{Provider: c.Adapter, Connection: c.Connection, Model: model, ShowThinking: c.ShowThinking}, nil
	}
	if model == "" {
		model = defaultSlot
	}
	if s, ok := c.Slots[model]; ok {
		s.Configs = maps.Clone(s.Configs)
		return s, nil
	}
	base := c.Slots[defaultSlot]
	return swarm.AgentProfile{Provider: base.Provider, Connection: base.Connection, Model: model, ShowThinking: base.ShowThinking}, nil
}

// curatedFor lists the valid catalogs with slots whose frontier slot runs
// on adapter, as ": a, b" for an error message, or "" when there are none.
func curatedFor(catalogs map[string]Catalog, bad map[string]error, adapter string) string {
	var ids []string
	for id, c := range catalogs {
		if !c.auto() && bad[id] == nil && c.Slots[defaultSlot].Provider == adapter {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	return ": " + strings.Join(ids, ", ")
}

// autoCatalogFor is the catalog a session started with none is on: its
// adapter's own list, through the same connection. A session `wash ai
// --agent` started leads a workspace like any other, and its members need
// a catalog to name a model against.
func autoCatalogFor(catalogs map[string]Catalog, adapter, connection string) string {
	ids := make([]string, 0, len(catalogs))
	for id := range catalogs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if c := catalogs[id]; c.auto() && c.Adapter == adapter && c.Connection == connection {
			return id
		}
	}
	return ""
}

// publishCatalogs is every catalog with what this box can start, sorted by
// id. An invalid catalog still lists what it has, so the Setup tab can
// show what is wrong and let it be fixed rather than only saying that it
// is.
func publishCatalogs(pol agentpolicy.Policy, keys map[string]string) []agentproto.CatalogView {
	catalogs, bad := loadCatalogs(pol)
	ids := make([]string, 0, len(catalogs))
	for id := range catalogs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]agentproto.CatalogView, 0, len(ids))
	for _, id := range ids {
		c := catalogs[id]
		_, builtin := builtinLaunch.Catalogs[id]
		_, inPolicy := pol.Catalogs[id]
		v := agentproto.CatalogView{ID: id, Name: c.Name, Adapter: c.Adapter, Connection: c.Connection, ShowThinking: c.ShowThinking, Available: true, Builtin: builtin, Overridden: builtin && inPolicy}
		if v.Name == "" {
			v.Name = id
		}
		invalid := bad[id] != nil
		if invalid {
			v.Available, v.Note = false, bad[id].Error()
		} else if c.auto() {
			v.Available, v.Note = connectionStatus(pol, keys, c.Adapter, c.Connection)
		}
		for _, name := range slotNames {
			s, ok := c.Slots[name]
			if !ok {
				continue
			}
			sv := agentproto.SlotView{Slot: name, Adapter: s.Provider, Connection: s.Connection, Model: s.Model, Effort: s.Effort, ShowThinking: s.ShowThinking}
			if invalid {
				sv.Note = v.Note
				v.Slots = append(v.Slots, sv)
				continue
			}
			sv.Available, sv.Note = connectionStatus(pol, keys, s.Provider, s.Connection)
			if !sv.Available && v.Available {
				v.Available, v.Note = false, sv.Note
			}
			// A model the adapter did not list last time is a warning on the
			// slot, not an unavailable catalog: the launch runs on the
			// adapter's default and says so.
			if sv.Available && sv.Note == "" {
				sv.Note = modelAdvisory(s.Provider, s.Model)
			}
			v.Slots = append(v.Slots, sv)
		}
		out = append(out, v)
	}
	return out
}

// startProfile is what a start request launches: the catalog's model with
// Advanced's settings on top, or, with no catalog, an adapter on its
// defaults (wash ai --agent).
//
// A request that names NEITHER falls back to the stored default catalog
// (LaunchPrefs.Catalog). That is what makes `AgentStart{Cwd}` alone a valid
// request, which is what the Editor's "new agent here", the Places agent icon
// and `wash ai <dir>` all send — the resolution lives here, once, rather than
// in each caller (docs/PLACES.md §4.5). With no default set the caller still
// gets the old error and picks for itself.
func startProfile(pol agentpolicy.Policy, req agentproto.AgentStart) (swarm.AgentProfile, sessionLaunch, error) {
	var p swarm.AgentProfile
	catalog, model := req.Catalog, req.Model
	if catalog == "" && req.Agent == "" && pol.Launch != nil && pol.Launch.Catalog != "" {
		catalog = pol.Launch.Catalog
		if model == "" {
			model = pol.Launch.Model
		}
	}
	switch {
	case catalog != "":
		catalogs, bad := loadCatalogs(pol)
		var err error
		if p, err = resolveCatalog(catalogs, bad, catalog, model); err != nil {
			return p, sessionLaunch{}, err
		}
	case req.Agent != "":
		p = swarm.AgentProfile{Provider: req.Agent, Model: model}
	default:
		return p, sessionLaunch{}, errors.New("choose a catalog, or an agent")
	}
	if len(req.Configs) > 0 {
		if p.Configs == nil {
			p.Configs = map[string]string{}
		}
		maps.Copy(p.Configs, req.Configs)
	}
	// A catalog carries no permissions (validateCatalog), so nothing here
	// can restrict or auto-approve; the launch's own Mode and Yolo are
	// applied once the session exists (startSession).
	// The RESOLVED catalog/model, not the request's: this is what history
	// records, and Restart replays it. A start that fell back to the default
	// must remember what it actually ran, or restarting it later would
	// resolve against whatever the default has since become.
	launch := sessionLaunch{connection: p.Connection, catalog: catalog, model: model}
	selection, err := selectLaunch(p.Provider, p.Connection, p.Model, req.LaunchOptions)
	if err != nil {
		return p, sessionLaunch{}, err
	}
	launch.selection = selection
	return p, launch, nil
}

// catalogFromSpec is a catalog as the Setup tab writes it, in the shape
// catalogs.json and agents.json hold.
func catalogFromSpec(spec agentproto.CatalogSpec) Catalog {
	c := Catalog{Name: spec.Name, Adapter: spec.Adapter, Connection: spec.Connection, ShowThinking: spec.ShowThinking}
	if len(spec.Slots) > 0 {
		c.Slots = map[string]swarm.AgentProfile{}
		for id, s := range spec.Slots {
			c.Slots[id] = swarm.AgentProfile{Provider: s.Adapter, Connection: s.Connection, Model: s.Model, Effort: s.Effort, ShowThinking: s.ShowThinking}
		}
	}
	return c
}

// setCatalog stores one catalog, whole, under agents.json `catalogs`, after
// the same check the launcher applies: what is saved is what can be offered.
func setCatalog(pol agentpolicy.Policy, id string, spec agentproto.CatalogSpec) error {
	if !swarm.ValidProfileName(id) {
		return errors.New("a catalog id is letters, digits, - and _")
	}
	c := catalogFromSpec(spec)
	if err := validateCatalog(pol, c); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return agentpolicy.Update(agentpolicy.Path(), func(p *agentpolicy.Policy) error {
		if p.Catalogs == nil {
			p.Catalogs = map[string]json.RawMessage{}
		}
		p.Catalogs[id] = raw
		return nil
	})
}

// deleteCatalog removes a catalog from agents.json: a built-in is back to
// what wash ships, the user's own is gone.
func deleteCatalog(id string) error {
	return agentpolicy.Update(agentpolicy.Path(), func(p *agentpolicy.Policy) error {
		if _, ok := p.Catalogs[id]; !ok {
			return fmt.Errorf("agents.json has no catalog %q", id)
		}
		delete(p.Catalogs, id)
		// A default naming a catalog that no longer exists would fail
		// every start that relies on it, and every later save of the
		// launch prefs (setLaunch validates the whole block). A built-in
		// merely reverts to what wash ships, so only clear when it is gone.
		if p.Launch != nil && p.Launch.Catalog == id {
			catalogs, _ := loadCatalogs(*p)
			if _, ok := catalogs[id]; !ok {
				p.Launch.Catalog, p.Launch.Model = "", ""
			}
		}
		return nil
	})
}

// setLaunch stores the launcher's remembered default: the catalog and model
// "start an agent" means, and the permissions it starts with.
func setLaunch(prefs agentproto.LaunchPrefs) error {
	if prefs.CodexContextLength < 0 {
		return errors.New("Codex context length cannot be negative")
	}
	for adapter, mode := range prefs.Mode {
		if _, ok := adapterByID(adapter); !ok {
			return fmt.Errorf("unknown adapter %q", adapter)
		}
		if !swarm.ValidText(mode, 80) {
			return fmt.Errorf("invalid mode for %s", adapter)
		}
	}
	stored := agentpolicy.Load(agentpolicy.Path())
	unchanged := stored.Launch != nil && stored.Launch.Catalog == prefs.Catalog && stored.Launch.Model == prefs.Model
	if prefs.Catalog != "" && !unchanged {
		// Validated the same way a start would resolve it, so a default
		// cannot be saved that every later launch would fail on. A model
		// that is a slot name or an id is settled by resolveCatalog.
		// Only when it CHANGES: the FE sends the whole block for a mode
		// or yolo edit, and a default that has since gone bad (a
		// hand-edited catalog) must not make those edits silently fail.
		catalogs, bad := loadCatalogs(stored)
		if _, err := resolveCatalog(catalogs, bad, prefs.Catalog, prefs.Model); err != nil {
			return err
		}
	} else if prefs.Catalog == "" && prefs.Model != "" {
		return errors.New("a default model needs a default catalog")
	}
	return agentpolicy.Update(agentpolicy.Path(), func(p *agentpolicy.Policy) error {
		p.Launch = storedLaunch(prefs)
		return nil
	})
}

func storedLaunch(prefs agentproto.LaunchPrefs) *agentpolicy.LaunchPrefs {
	if prefs.Catalog == "" && prefs.Model == "" && len(prefs.Mode) == 0 && !prefs.Yolo && prefs.CodexContextLength == 0 {
		return nil
	}
	return &agentpolicy.LaunchPrefs{
		CodexContextLength: prefs.CodexContextLength,
		Catalog:            prefs.Catalog,
		Model:              prefs.Model,
		Mode:               maps.Clone(prefs.Mode),
		Yolo:               prefs.Yolo,
	}
}

// publishLaunch is agents.json's launch default as the roster carries it.
func publishLaunch(pol agentpolicy.Policy) agentproto.LaunchPrefs {
	if pol.Launch == nil {
		return agentproto.LaunchPrefs{}
	}
	return agentproto.LaunchPrefs{
		CodexContextLength: pol.Launch.CodexContextLength,
		Catalog:            pol.Launch.Catalog,
		Model:              pol.Launch.Model,
		Mode:               maps.Clone(pol.Launch.Mode),
		Yolo:               pol.Launch.Yolo,
	}
}

// A controller has only a filtered view of the preferences. Patch this
// one field under the policy write lock to preserve concurrent manager edits.
func setControllerContext(instance string, req agentproto.AgentSetCodexContext) error {
	if instance == "" || controllerFor(req.Key) != instance {
		return errors.New("this window no longer controls the session")
	}
	if h := lookupHosted(req.Key); h == nil || h.agent != "codex" {
		return errors.New("a running Codex session is required")
	}
	if req.Tokens < 0 {
		return errors.New("Codex context length cannot be negative")
	}
	return agentpolicy.Update(agentpolicy.Path(), func(p *agentpolicy.Policy) error {
		prefs := publishLaunch(*p)
		prefs.CodexContextLength = req.Tokens
		p.Launch = storedLaunch(prefs)
		return nil
	})
}

func registerCatalogHandlers(bus *sdk.Bus) {
	sdk.HandleFromVoid(bus, "agent_set_catalog", func(conn *sdk.Conn, _ string, req agentproto.AgentSetCatalog, from wire.Sender) error {
		if !isManager(from.InstanceID) {
			return nil
		}
		reply := agentproto.CatalogSaved{ID: req.ID}
		if err := setCatalog(hostedPolicy(), req.ID, req.Catalog); err != nil {
			reply.Error = err.Error()
		} else {
			log.Printf("agentd: catalog %s saved", req.ID)
			mutateState(func(s *agentproto.State) { refreshLaunchers(s) })
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, reply)
	})
	sdk.HandleFromVoid(bus, "agent_delete_catalog", func(conn *sdk.Conn, _ string, req agentproto.AgentDeleteCatalog, from wire.Sender) error {
		if !isManager(from.InstanceID) {
			return nil
		}
		reply := agentproto.CatalogSaved{ID: req.ID}
		if err := deleteCatalog(req.ID); err != nil {
			reply.Error = err.Error()
		} else {
			log.Printf("agentd: catalog %s removed from agents.json", req.ID)
			mutateState(func(s *agentproto.State) { refreshLaunchers(s) })
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, reply)
	})
	sdk.HandleFromVoid(bus, "agent_set_codex_context", func(conn *sdk.Conn, _ string, req agentproto.AgentSetCodexContext, from wire.Sender) error {
		reply := agentproto.CodexContextSaved{Key: req.Key}
		if err := setControllerContext(from.InstanceID, req); err != nil {
			reply.Error = err.Error()
		} else {
			mutateState(func(s *agentproto.State) { refreshLaunchers(s) })
		}
		return agentproto.Send(conn, wire.Recipient{InstanceID: from.InstanceID}, reply)
	})
	sdk.HandleFromVoid(bus, "agent_set_launch", func(_ *sdk.Conn, _ string, req agentproto.AgentSetLaunch, from wire.Sender) error {
		if !isManager(from.InstanceID) {
			return nil
		}
		if err := setLaunch(req.Launch); err != nil {
			log.Printf("agentd: launch default not saved: %v", err)
			return nil
		}
		log.Printf("agentd: launch default mode=%v yolo=%v", req.Launch.Mode, req.Launch.Yolo)
		mutateState(func(s *agentproto.State) { refreshLaunchers(s) })
		return nil
	})
}

// startSession is the one way a new session starts from the launcher: launch
// the adapter through its connection, then apply the settings with the same
// check workspace members get, so a model the adapter does not offer fails
// here, naming the ones it does, rather than running on its default.
func startSession(req agentproto.AgentStart, svcConn *sdk.Conn) (*hosted, error) {
	return startConfiguredSession(req, svcConn, "", "")
}

func startConfiguredSession(req agentproto.AgentStart, svcConn *sdk.Conn, previousID, expectedConnection string) (*hosted, error) {
	pol := hostedPolicy()
	namedNothing := req.Agent == "" && req.Catalog == ""
	if namedNothing {
		// Resolved against what can start NOW, not just what is stored:
		// a default whose key was since cleared would otherwise fail
		// every Places/Editor/`wash ai` start with a setup error while
		// the launcher quietly preselected something else.
		var recent []agentproto.Session
		if svc != nil {
			recent = svc.Snapshot().Recent
		}
		pref := ""
		if pol.Launch != nil {
			pref = pol.Launch.Catalog
		}
		views := publishCatalogs(pol, keyStore())
		id := pickStartCatalog(views, recent, pref)
		if id == "" {
			return nil, noCatalogError(views, pref)
		}
		if id == pref {
			req.Model = pol.Launch.Model
		} else if pref != "" {
			log.Printf("agentd: default catalog %s cannot start here; using %s", pref, id)
		}
		req.Catalog = id
	}
	p, launch, err := startProfile(pol, req)
	if err != nil {
		return nil, err
	}
	// A start that named nothing (the Places agent icon, the Editor's "new
	// agent here", `wash ai <dir>`) cannot say a mode: the adapter is only
	// known once the default resolves, here. It gets the remembered mode
	// the launcher would have filled in. Not yolo — auto-approve is only
	// ever switched on by a launch that asked for it.
	if req.Mode == "" && namedNothing && pol.Launch != nil {
		req.Mode = pol.Launch.Mode[p.Provider]
	}
	if previousID != "" {
		if p.Provider != req.Agent || p.Connection != expectedConnection {
			return nil, errors.New("agent connection changed")
		}
		launch.previousID = previousID
	}
	h, err := startHostedCapability(p.Provider, req.Cwd, svcConn, launch)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), initTimeout)
	defer cancel()
	// The launch's mode BEFORE its model: the adapter's preset by its own
	// name, refused with the names it does offer rather than started on a
	// default nobody chose. Before, because Claude Code re-picks the model
	// when its mode changes (verified live 2026-09-25: haiku, then plan
	// mode, and the adapter reported sonnet a moment after the launch
	// check had passed; plan mode first, then haiku, stayed haiku through
	// a turn). Same order as configureWorkspaceSession gives a member's
	// mode setting.
	if req.Mode != "" {
		if err := h.client.SetMode(ctx, h.sessionID, req.Mode); err != nil {
			h.mu.Lock()
			offered := modeIDs(h.modes)
			h.mu.Unlock()
			h.retire()
			return nil, fmt.Errorf("%s: mode %q: %w; it offers %s", p.Provider, req.Mode, err, offered)
		}
		h.setMode(req.Mode)
	}
	options := h.configsSnapshot()
	effective, notes, err := configureWorkspaceSession(p, options, func(id, value string) ([]acp.ConfigOption, error) {
		res, e := h.client.SetConfigOption(ctx, h.sessionID, id, value)
		if e == nil {
			h.applyConfigs(res.ConfigOptions)
		}
		return res.ConfigOptions, e
	})
	if err == nil {
		err = h.verifyLaunch()
	}
	if err != nil {
		h.retire()
		return nil, fmt.Errorf("%s: %w", p.Provider, err)
	}
	// A slot's model is advisory here too: a catalog written against one
	// host's adapter list starts on another's default rather than not at
	// all. The transcript's first line says so.
	for _, note := range notes {
		log.Printf("agentd: acp start key=%s catalog=%s: %s", h.key, req.Catalog, note)
	}
	// Then wash's auto-approval, which setYolo announces in the transcript
	// like any later switch.
	if req.Yolo {
		h.setYolo(true, "launched with auto-approve on")
	}
	// How the transcript shows this model's thinking is the catalog's call
	// until the Session menu says otherwise. Quiet: a display default is
	// not a transcript event.
	h.setShowThinking(p.ShowThinking)
	// What the adapter reports now, not what was asked: the two are checked
	// equal above, and this is the line to read when a session "ran on the
	// wrong model".
	h.mu.Lock()
	mode := h.mode
	h.mu.Unlock()
	log.Printf("agentd: session settings key=%s catalog=%s model=%s connection=%s adapter=%s mode=%s yolo=%v effective=%v",
		h.key, launch.catalog, launch.model, launch.connection, p.Provider, mode, req.Yolo, effective)
	return h, nil
}

func modeIDs(modes []acp.SessionMode) string {
	ids := make([]string, 0, len(modes))
	for _, m := range modes {
		ids = append(ids, m.ID)
	}
	if len(ids) == 0 {
		return "no modes"
	}
	return strings.Join(ids, ", ")
}

// pickStartCatalog is what a start that named nothing runs, in the order the
// launcher preselects (apps/ai/fe/src/default-catalog.ts, kept in step): the
// stored default, else the catalog used most recently, else the first one —
// each only if it can start here. "" means none can.
func pickStartCatalog(views []agentproto.CatalogView, recent []agentproto.Session, pref string) string {
	usable := map[string]bool{}
	first := ""
	for _, v := range views {
		if v.Available {
			usable[v.ID] = true
			if first == "" {
				first = v.ID
			}
		}
	}
	if pref != "" && usable[pref] {
		return pref
	}
	for _, r := range recent {
		if r.Catalog != "" && usable[r.Catalog] {
			return r.Catalog
		}
	}
	return first
}

// noCatalogError says why nothing could start, naming the default's own
// reason when there is one — the thing the user set and would look for.
func noCatalogError(views []agentproto.CatalogView, pref string) error {
	for _, v := range views {
		if v.ID == pref && v.Note != "" {
			return fmt.Errorf("the default catalog %s cannot start here (%s), and no other catalog can", pref, v.Note)
		}
	}
	return errors.New("no catalog can start here: set a key or install an adapter in Agents")
}
