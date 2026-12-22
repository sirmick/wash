package store

import (
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
)

func ids(in []model.ID) []model.ID {
	out := append([]model.ID{}, in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	j := 0
	for _, id := range out {
		if j == 0 || out[j-1] != id {
			out[j] = id
			j++
		}
	}
	return out[:j]
}
func resolution(r model.ResolutionResult) model.ResolutionResult {
	r.Edges = append([]model.Edge{}, r.Edges...)
	r.Dependencies = append([]model.LookupDependency{}, r.Dependencies...)
	r.Diagnostics = append([]model.Diagnostic{}, r.Diagnostics...)
	for i := range r.Edges {
		r.Edges[i].Provenance.Evidence = ids(r.Edges[i].Provenance.Evidence)
	}
	for i := range r.Dependencies {
		r.Dependencies[i].Matches = ids(r.Dependencies[i].Matches)
	}
	sort.Slice(r.Edges, func(i, j int) bool { return r.Edges[i].ID < r.Edges[j].ID })
	sort.Slice(r.Dependencies, func(i, j int) bool {
		a, b := r.Dependencies[i], r.Dependencies[j]
		if a.Reference != b.Reference {
			return a.Reference < b.Reference
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		return a.Name < b.Name
	})
	sort.Slice(r.Diagnostics, func(i, j int) bool {
		a, _ := encode(r.Diagnostics[i])
		b, _ := encode(r.Diagnostics[j])
		return string(a) < string(b)
	})
	return r
}

// Query projection changes also invalidate old cursors even for identical source.
func revisionFor(m model.Manifest, r model.ResolutionResult, h model.HistoryBatch) (model.Revision, error) {
	manifest, e := model.CanonicalManifest(m)
	if e != nil {
		return "", api(model.InvalidArgument, e.Error())
	}
	b, e := encode(struct {
		Projection string
		Manifest   json.RawMessage
		Resolution model.ResolutionResult
		History    model.HistoryBatch
	}{"literal-path-names-v2", manifest, r, h})
	if e != nil {
		return "", classify(e)
	}
	return model.Revision(model.HashContent(b)), nil
}
