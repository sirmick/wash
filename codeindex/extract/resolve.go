package extract

import (
	"context"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
)

type Resolver struct{}

func NewResolver() *Resolver { return &Resolver{} }

var _ model.Resolver = (*Resolver)(nil)

// Resolve recomputes the entire batch. No call target is guessed from its name.
func (*Resolver) Resolve(ctx context.Context, files []model.FileFacts) (model.ResolutionResult, error) {
	out := model.ResolutionResult{}
	add := func(from, to model.ID, target string, kind model.EdgeKind, state model.EdgeState, evidence model.ID) {
		p := model.Provenance{Method: "syntax", Version: ResolverVersion, Evidence: []model.ID{evidence}}
		out.Edges = append(out.Edges, model.Edge{ID: model.EdgeID(from, to, target, kind, state, p), From: from, To: to, ExternalTarget: target, Kind: kind, State: state, Provenance: p})
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		for _, d := range f.Definitions {
			add(f.File.ID, d.ID, "", model.Contains, model.Confirmed, d.ID)
		}
		for _, r := range f.References {
			from := r.Container
			if from == "" {
				from = f.File.ID
			}
			add(from, "", r.WrittenTarget, r.Kind, model.Unresolved, r.ID)
		}
	}
	sort.Slice(out.Edges, func(i, j int) bool { return out.Edges[i].ID < out.Edges[j].ID })
	return out, nil
}
