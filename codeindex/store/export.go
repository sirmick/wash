package store

import (
	"context"
	"github.com/sirmick/wash/codeindex/model"
)

// Export is a maintenance oracle, not an additional public query operation.
// All fields are persisted data read in one transaction; nothing is recomputed.
type Export struct {
	Root       model.Root             `json:"root"`
	Revision   model.Revision         `json:"revision"`
	Manifest   model.Manifest         `json:"manifest"`
	Files      []model.FileFacts      `json:"files"`
	Resolution model.ResolutionResult `json:"resolution"`
	History    model.HistoryBatch     `json:"history"`
}

func (s *Store) Export(ctx context.Context, q model.Query) (Export, error) {
	v, err := s.Snapshot(ctx, q)
	if err != nil {
		return Export{}, err
	}
	defer v.Close()
	snap := v.(*snapshot)
	if snap.st.Revision == "" {
		return Export{}, api(model.NotIndexed, "source index required")
	}
	return snap.export(ctx)
}
func (s *snapshot) export(ctx context.Context) (Export, error) {
	out := Export{Root: s.st.Root, Revision: s.st.Revision}
	for _, p := range []struct {
		name  string
		value any
	}{{"manifest", &out.Manifest}, {"history", &out.History}} {
		if err := loadPayload(ctx, s.tx, p.name, p.value); err != nil {
			return Export{}, classifyContext(ctx, err)
		}
	}
	var err error
	out.Files, err = rowsFacts(ctx, s.tx)
	if err != nil {
		return Export{}, classifyContext(ctx, err)
	}
	out.Resolution, err = readResolution(ctx, s.tx, out.Files)
	if err != nil {
		return Export{}, err
	}
	if err = ctx.Err(); err != nil {
		return Export{}, classifyContext(ctx, err)
	}
	return out, nil
}
