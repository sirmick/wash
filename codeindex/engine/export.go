package engine

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/sirmick/wash/codeindex/model"
)

// Export returns deterministic JSON from one store snapshot for maintenance QA.
// It excludes local root binding and Stat only. Portable modes remain in Manifest;
// exact source facts, versions/config, resolution dependencies and history remain.
func (e *Engine) Export(ctx context.Context) ([]byte, error) {
	out, err := e.store.Export(ctx, model.Query{Root: e.root.AbsolutePath})
	if err != nil {
		return nil, err
	}
	out.Root = model.Root{}
	for i := range out.Files {
		f := &out.Files[i]
		f.File.Stat = model.Stat{}
		sort.Slice(f.Definitions, func(i, j int) bool { return f.Definitions[i].ID < f.Definitions[j].ID })
		sort.Slice(f.References, func(i, j int) bool { return f.References[i].ID < f.References[j].ID })
		sort.Slice(f.Scopes, func(i, j int) bool { return f.Scopes[i].ID < f.Scopes[j].ID })
		sort.Slice(f.Chunks, func(i, j int) bool { return f.Chunks[i].ID < f.Chunks[j].ID })
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].File.ID < out.Files[j].File.ID })
	manifest, err := model.CanonicalManifest(out.Manifest)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(manifest, &out.Manifest); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
