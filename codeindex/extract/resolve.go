package extract

import (
	"context"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

type Resolver struct{}

func NewResolver() *Resolver { return &Resolver{} }

var _ model.Resolver = (*Resolver)(nil)

// Resolve recomputes the complete current batch, including misses.
func (r *Resolver) Resolve(ctx context.Context, files []model.FileFacts) (model.ResolutionResult, error) {
	return r.resolve(ctx, files, nil, nil)
}

// Project returns only the edges for changed owners. The store derives
// canonical IDs and dependencies on read. Record also sees negative lookups.
func (r *Resolver) Project(ctx context.Context, files []model.FileFacts, dirty map[model.Path]bool, record func(model.Path, string)) ([]model.Edge, error) {
	result, err := r.resolve(ctx, files, dirty, record)
	return result.Edges, err
}
func (*Resolver) resolve(ctx context.Context, files []model.FileFacts, dirty map[model.Path]bool, record func(model.Path, string)) (model.ResolutionResult, error) {
	out := model.ResolutionResult{}
	project := dirty != nil
	if project {
		capacity := 0
		for _, f := range files {
			if dirty[f.File.Path] {
				capacity += len(f.Definitions) + len(f.References)
			}
		}
		out.Edges = make([]model.Edge, 0, capacity)
	}
	add := func(from, to model.ID, target string, kind model.EdgeKind, state model.EdgeState, evidence model.ID) {
		p := model.Provenance{Method: "syntax", Version: ResolverVersion, Evidence: []model.ID{evidence}}
		var id model.ID
		if !project {
			id = model.EdgeID(from, to, target, kind, state, p)
		}
		out.Edges = append(out.Edges, model.Edge{ID: id, From: from, To: to, ExternalTarget: target, Kind: kind, State: state, Provenance: p})
	}
	byPath := map[string][]*model.FileFacts{}
	modules := map[string]string{}
	packages := map[string][]*model.FileFacts{}
	metas := map[model.ID]linkInfo{}
	defs := map[model.ID]model.Definition{}

	for i := range files {
		f := &files[i]

		p := string(f.File.Path)
		byPath[p] = append(byPath[p], f)
		if path.Base(p) == "go.mod" {
			modules[path.Dir(p)] = moduleName(f)
		}
		if f.File.Language == "go" {
			packages[path.Dir(p)] = append(packages[path.Dir(p)], f)
		}
		for _, s := range f.Scopes {
			if s.Kind == "file" {
				metas[f.File.ID] = decodeLink(s.Name)
			}
		}
		for _, d := range f.Definitions {
			defs[d.ID] = d
		}
	}
	var batchVersion model.Digest
	if !project {
		batchVersion = ScopeVersion(files)
	}
	nearest := func(p string) string {
		for d := path.Dir(p); ; d = path.Dir(d) {
			if _, ok := modules[d]; ok {
				return d
			}
			if d == "." {
				return ""
			}
		}
	}
	goTargets := func(f *model.FileFacts, m linkInfo) ([]*model.FileFacts, bool) {
		boundary := nearest(string(f.File.Path))
		if boundary == "" || modules[boundary] == "" {
			return nil, false
		}
		mod := modules[boundary]
		if m.Path != mod && !strings.HasPrefix(m.Path, mod+"/") {
			return nil, true
		}
		suffix := strings.TrimPrefix(strings.TrimPrefix(m.Path, mod), "/")
		dir := path.Join(boundary, suffix)
		if suffix != "" && (path.Clean(suffix) != suffix || strings.HasPrefix(suffix, "../")) {
			return nil, false
		}
		if record != nil {
			record(f.File.Path, "go:"+dir)
		}
		var result []*model.FileFacts
		for _, g := range packages[dir] {
			if nearest(string(g.File.Path)) == boundary && metas[g.File.ID].Form == "go-file" {
				result = append(result, g)
			}
		}
		return result, false
	}
	for _, f := range files {
		if dirty != nil && !dirty[f.File.Path] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return model.ResolutionResult{}, err
		}
		for _, d := range f.Definitions {
			add(f.File.ID, d.ID, "", model.Contains, model.Confirmed, d.ID)
		}
		// Decode imports once per file rather than rechecking all references
		// at each selector. Two imports claiming the same alias stay ambiguous.
		bindings := map[string][]*model.FileFacts{}
		counts := map[string]int{}
		for _, ref := range f.References {
			if ref.Kind != model.Imports {
				continue
			}
			im := decodeLink(ref.ImportContext)
			if im.Form != "go-import" {
				continue
			}
			targets, _ := goTargets(&f, im)
			if im.Alias != "" {
				counts[im.Alias]++
				bindings[im.Alias] = targets
				continue
			}
			seen := map[string]bool{}
			for _, g := range targets {
				name := metas[g.File.ID].Package
				if !seen[name] {
					counts[name]++
					seen[name] = true
				}
				bindings[name] = append(bindings[name], g)
			}
		}
		for _, r := range f.References {
			from := r.Container
			if from == "" {
				from = f.File.ID
			}
			m := decodeLink(r.ImportContext)
			state := model.Unresolved
			var matches []model.ID
			if r.Kind == model.Imports {
				switch m.Form {
				case "go-import":
					targets, external := goTargets(&f, m)
					if external {
						state = model.External
					}
					for _, g := range targets {
						matches = append(matches, g.File.ID)
					}
					if len(matches) > 0 {
						state = model.Candidate
					}
				case "js-import":
					if strings.HasPrefix(m.Path, "./") || strings.HasPrefix(m.Path, "../") {
						p := path.Clean(path.Join(path.Dir(string(f.File.Path)), m.Path))
						if p != ".." && !strings.HasPrefix(p, "../") && path.Ext(m.Path) != "" && !strings.ContainsAny(m.Path, "?#\\") {
							if record != nil {
								record(f.File.Path, "js:"+p)
							}
							if targets := byPath[p]; len(targets) == 1 && (targets[0].File.Disposition == model.DispositionIndexed || targets[0].File.Disposition == model.DispositionTextOnly || targets[0].File.Disposition == model.DispositionUnsupported) {
								matches = append(matches, targets[0].File.ID)
								state = model.Confirmed
							}
						}
					}
				}
			} else if r.Kind == model.Calls {
				switch m.Form {
				case "lexical":
					for _, id := range m.Definitions {
						if d, ok := defs[id]; ok && d.File == f.File.ID {
							matches = append(matches, id)
						}
					}
				case "go-selector":
					if counts[m.Alias] == 1 && m.Alias != "_" && m.Alias != "." {
						for _, g := range bindings[m.Alias] {
							for _, id := range metas[g.File.ID].Definitions {
								if defs[id].Name == m.Path {
									matches = append(matches, id)
								}
							}
						}
					}
				}
				if len(matches) > 0 {
					state = model.Candidate
				}
			}
			sort.Slice(matches, func(i, j int) bool { return matches[i] < matches[j] })
			unique := matches[:0]
			for _, id := range matches {
				if len(unique) == 0 || unique[len(unique)-1] != id {
					unique = append(unique, id)
				}
			}
			matches = unique
			if len(matches) == 0 {
				add(from, "", r.WrittenTarget, r.Kind, state, r.ID)
			} else {
				for _, id := range matches {
					add(from, id, "", r.Kind, state, r.ID)
				}
			}
			if project {
				continue
			}
			out.Dependencies = append(out.Dependencies, model.LookupDependency{Reference: r.ID, Scope: r.Scope, Name: r.WrittenTarget, ScopeVersion: batchVersion, Matches: matches})
		}
	}
	if project {
		return out, nil
	}
	sort.Slice(out.Edges, func(i, j int) bool { return out.Edges[i].ID < out.Edges[j].ID })
	sort.Slice(out.Dependencies, func(i, j int) bool { return out.Dependencies[i].Reference < out.Dependencies[j].Reference })
	return out, nil
}

// Invalid or unreadable module declarations still establish a boundary.
func moduleName(f *model.FileFacts) string {
	var b strings.Builder
	for _, c := range f.Chunks {
		b.Write(c.Text)
	}
	for _, line := range strings.Split(b.String(), "\n") {
		words := strings.Fields(strings.SplitN(line, "//", 2)[0])
		if len(words) == 2 && words[0] == "module" {
			v := words[1]
			if strings.HasPrefix(v, "\"") {
				s, e := strconv.Unquote(v)
				if e != nil {
					return ""
				}
				v = s
			}
			return v
		}
	}
	return ""
}

func ScopeVersion(files []model.FileFacts) model.Digest {
	batch := make([]string, 0, len(files))
	for _, f := range files {
		batch = append(batch, string(f.File.ID)+":"+string(f.File.Content)+":"+f.Versions.Extractor)
	}
	sort.Strings(batch)
	return model.HashContent([]byte(ResolverVersion + "\n" + strings.Join(batch, "\n")))
}
