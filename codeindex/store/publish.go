package store

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/overview"
	"path"
	"sort"
	"time"
)

// CommitScan is the built-in resolver's differential publication path.
// Publication.Commit still accepts an arbitrary complete resolver output.
func (p *Publication) CommitScan(ctx context.Context, m model.Manifest) (model.Revision, error) {
	if err := p.publish(ctx, m, nil); err != nil {
		return "", err
	}
	model.ReportProgress(ctx, model.Progress{Phase: "Publishing index", FilesDone: int64(len(m.Files)), FilesTotal: int64(len(m.Files))})
	p.st.ScanNS = time.Now().UnixNano()
	if err := p.save(ctx); err != nil {
		return "", err
	}
	return p.st.Revision, nil
}

func (p *Publication) publish(ctx context.Context, m model.Manifest, custom *model.ResolutionResult) error {
	if p.done {
		return api(model.InvalidArgument, "publication closed")
	}
	if err := p.nodes.flush(ctx); err != nil {
		return err
	}
	if _, err := model.CanonicalManifest(m); err != nil {
		return api(model.InvalidArgument, err.Error())
	}
	if !same(m.Refs, p.st.Manifest.Refs) || m.HistoryPolicy != p.st.Manifest.HistoryPolicy {
		return api(model.InvalidArgument, "source publication cannot change history scope")
	}
	if len(p.supplied) != len(m.Files) {
		return api(model.InvalidArgument, "manifest is not fully staged")
	}
	for _, mf := range m.Files {
		f, ok := p.supplied[mf.Path]
		v := p.st.Manifest.Versions
		if changed, has := p.changed[mf.Path]; has {
			v = changed.Versions
		}
		if !ok || f.Content != mf.Content || f.Kind != mf.Kind || f.Source != mf.Source || f.Language != mf.Language || f.Stat.Mode != mf.Mode || f.Disposition != mf.Disposition || f.Reason != mf.Reason || f.ExclusionReason != mf.ExclusionReason || v != m.Versions {
			return api(model.InvalidArgument, "manifest/facts mismatch")
		}
	}
	changed := map[model.Path]bool{}
	for k := range p.changed {
		changed[k] = true
	}
	for k, old := range p.old {
		rec, ok := p.supplied[k]
		if !ok {
			if err := p.clearFile(ctx, p.ids[k]); err != nil {
				return err
			}
			changed[k] = true
		} else if rec.Stat.Mode != old.Stat.Mode {
			changed[k] = true
		}
	}
	prior := p.st.Manifest
	p.st.Manifest = m
	if custom == nil && len(changed) == 0 && p.st.Revision != "" && m.Configuration == prior.Configuration && m.Versions == prior.Versions {
		return nil
	}
	full := p.st.Revision == "" || prior.Configuration != m.Configuration || prior.Versions != m.Versions || custom != nil
	if !full {
		header, err := graphHeader(ctx, p.tx)
		if err != nil {
			return err
		}
		full = header.Custom
	}
	dirty := map[model.Path]bool{}
	for k := range changed {
		dirty[k] = true
	}
	if !full {
		if err := p.expandDirty(ctx, changed, dirty); err != nil {
			return err
		}
	}
	if full {
		if _, err := p.tx.ExecContext(ctx, "DELETE FROM edges; DELETE FROM lookup_inputs"); err != nil {
			return classifyContext(ctx, err)
		}
		for k := range p.supplied {
			dirty[k] = true
		}
	} else {
		for k := range dirty {
			if _, ok := p.supplied[k]; !ok {
				continue
			}
			if err := p.clearLinks(ctx, p.ids[k]); err != nil {
				return err
			}
		}
	}
	fs, err := p.project(ctx, dirty)
	if err != nil {
		return err
	}
	p.st.Coverage, err = p.coverage(ctx, fs)
	if err != nil {
		return err
	}
	var meta graphMeta
	var r model.ResolutionResult
	if custom != nil {
		r = resolution(*custom)
		for _, d := range r.Diagnostics {
			if d.Severity == model.Error {
				return api(model.InvalidArgument, "error-bearing resolution")
			}
		}
		b, e := encode(r)
		if e != nil {
			return classify(e)
		}
		meta = graphMeta{Custom: true, Dependencies: r.Dependencies, Diagnostics: r.Diagnostics, Digest: model.HashContent(b)}
	} else {
		inputs := map[model.Path]map[string]bool{}
		record := func(owner model.Path, target string) {
			if inputs[owner] == nil {
				inputs[owner] = map[string]bool{}
			}
			inputs[owner][target] = true
		}
		r.Edges, err = extract.NewResolver().Project(ctx, fs, dirty, record)
		if err != nil {
			return classifyContext(ctx, err)
		}
		b := batch{tx: p.tx, prefix: "INSERT INTO lookup_inputs VALUES ", tuple: "(?,?)"}
		for k, targets := range inputs {
			for target := range targets {
				if err = b.add(ctx, []byte(target), p.ids[k]); err != nil {
					return err
				}
			}
		}
		if err = b.flush(ctx); err != nil {
			return err
		}
		// Built-in resolution is a pure function of the versioned manifest.
		// The same batch stamp applies to every lookup, including cached misses.
		stamp := extract.ScopeVersion(fs)
		meta = graphMeta{Resolver: extract.ResolverVersion, Scope: stamp, Digest: stamp, Diagnostics: r.Diagnostics}
	}
	if err = p.writeEdges(ctx, fs, r, meta); err != nil {
		return err
	}
	if err = savePayload(ctx, p.tx, "resolution", meta); err != nil {
		return err
	}
	p.st.Diagnostics = append([]model.Diagnostic{}, meta.Diagnostics...)
	if p.s.options.Materialize {
		if err = p.updateOverview(ctx, fs, dirty, full); err != nil {
			return err
		}
	}
	if err = savePayload(ctx, p.tx, "manifest", m); err != nil {
		return err
	}
	if err = loadPayload(ctx, p.tx, "history", &p.st.History); err != nil {
		return err
	}
	p.st.Revision, err = revisionFor(m, meta.Digest, p.st.History)
	return err
}

func (p *Publication) clearLinks(ctx context.Context, fid int64) error {
	for _, q := range []string{"DELETE FROM edges WHERE owner=?", "DELETE FROM lookup_inputs WHERE owner=?"} {
		if _, err := p.tx.ExecContext(ctx, q, fid); err != nil {
			return classifyContext(ctx, err)
		}
	}
	return nil
}

// Every cross-file lookup is either a Go directory (including missing
// packages), or an exact relative JS path. A module boundary can change all
// import interpretations. Cargo manifests can change Rust entry points.
func (p *Publication) expandDirty(ctx context.Context, changed, dirty map[model.Path]bool) error {
	targets := map[string]bool{}
	var modules, rust bool
	for k := range changed {
		targets["js:"+string(k)] = true
		if p.old[k].Language == "go" || p.supplied[k].Language == "go" {
			targets["go:"+path.Dir(string(k))] = true
		}
		modules = modules || path.Base(string(k)) == "go.mod"
		rust = rust || path.Base(string(k)) == "Cargo.toml" || p.old[k].Language == "rust" || p.supplied[k].Language == "rust"
	}
	for k, f := range p.supplied {
		if (modules && f.Language == "go") || (rust && (f.Language == "rust" || path.Base(string(k)) == "Cargo.toml")) {
			dirty[k] = true
		}
	}
	for target := range targets {
		rows, e := p.tx.QueryContext(ctx, "SELECT path FROM lookup_inputs JOIN files ON owner=fid WHERE target=?", []byte(target))
		if e != nil {
			return classifyContext(ctx, e)
		}
		for rows.Next() {
			var key []byte
			if e = rows.Scan(&key); e != nil {
				rows.Close()
				return classifyContext(ctx, e)
			}
			dirty[model.Path(key)] = true
		}
		if e = rows.Err(); e != nil {
			return classifyContext(ctx, e)
		}
	}
	return nil
}

func (p *Publication) project(ctx context.Context, dirty map[model.Path]bool) ([]model.FileFacts, error) {
	fs := make([]model.FileFacts, 0, len(p.supplied))
	if len(p.changed) < len(p.supplied) {
		rows, err := p.tx.QueryContext(ctx, "SELECT path,data FROM summaries JOIN files USING(fid)")
		if err != nil {
			return nil, classifyContext(ctx, err)
		}
		defer rows.Close()
		for rows.Next() {
			var raw, key []byte
			if err = rows.Scan(&key, &raw); err != nil {
				return nil, classifyContext(ctx, err)
			}
			k := model.Path(key)
			if dirty[k] {
				continue
			}
			var f model.FileFacts
			if err = json.Unmarshal(raw, &f); err != nil {
				return nil, classify(err)
			}
			f.File = p.supplied[k]
			fs = append(fs, f)
		}
		if err = rows.Err(); err != nil {
			return nil, classifyContext(ctx, err)
		}
	}
	for k := range dirty {
		if _, ok := p.supplied[k]; !ok {
			continue
		}
		f, ok := p.changed[k]
		if !ok {
			var err error
			f, err = readFacts(p.tx.QueryRowContext(ctx, factsSQL+" WHERE fid=?", p.ids[k]))
			if err != nil {
				return nil, classifyContext(ctx, err)
			}
		}
		fs = append(fs, f)
	}
	if len(fs) != len(p.supplied) {
		return nil, api(model.IOFailure, "incomplete file summaries")
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].File.Path < fs[j].File.Path })
	return fs, nil
}

func (p *Publication) updateOverview(ctx context.Context, fs []model.FileFacts, dirty map[model.Path]bool, full bool) error {
	var selected []model.FileFacts
	for _, f := range fs {
		if dirty[f.File.Path] {
			selected = append(selected, f)
		}
	}
	built := overview.Build(selected)
	if !full {
		var old model.OverviewResult
		if e := loadPayload(ctx, p.tx, "overview", &old); e != nil {
			return e
		}
		invalid := map[model.ID]bool{}
		for k := range dirty {
			invalid[model.FileID(k)] = true
		}
		for _, c := range old.Components {
			if len(c.Files) > 0 && !invalid[c.Files[0]] {
				built.Components = append(built.Components, c)
			}
		}
		for _, entry := range old.EntryPoints {
			drop := false
			for _, id := range entry.Provenance.Evidence {
				if invalid[id] {
					drop = true
					break
				}
			}
			if !drop {
				built.EntryPoints = append(built.EntryPoints, entry)
			}
		}
		sort.Slice(built.Components, func(i, j int) bool { return built.Components[i].ID < built.Components[j].ID })
		sort.Slice(built.EntryPoints, func(i, j int) bool { return built.EntryPoints[i].Definition < built.EntryPoints[j].Definition })
	}
	summary, err := projectSummary(ctx, p.tx)
	if err != nil {
		return err
	}
	built.Project = summary
	return savePayload(ctx, p.tx, "overview", built)
}
