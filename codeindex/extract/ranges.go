package extract

import (
	"context"
	"fmt"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
)

type lineIndex struct {
	starts []int64
	size   int64
}

func indexLines(ctx context.Context, src []byte) (lineIndex, error) {
	x := lineIndex{starts: []int64{0}, size: int64(len(src))}
	for i, b := range src {
		if i&8191 == 0 {
			if err := ctx.Err(); err != nil {
				return x, err
			}
		}
		if b == '\n' {
			x.starts = append(x.starts, int64(i+1))
		}
	}
	return x, ctx.Err()
}
func (x lineIndex) span(start, end int64) (model.Range, error) {
	if start < 0 || end < start || end > x.size {
		return model.Range{}, fmt.Errorf("invalid source span")
	}
	pos := func(b int64) model.Position {
		i := sort.Search(len(x.starts), func(i int) bool { return x.starts[i] > b }) - 1
		return model.Position{Byte: b, Line: int64(i), Column: b - x.starts[i]}
	}
	return model.Range{Start: pos(start), End: pos(end)}, nil
}

// assignScopes sorts extents once. Crossing (non-lexical) extents are discarded
// from the active stack; uncertain containment is conservatively omitted.
func assignScopes(ctx context.Context, f *model.FileFacts, lines lineIndex) error {
	whole, _ := lines.span(0, lines.size)
	root := model.ScopeID(f.File.Path, f.File.Content, Version, "file", "", whole)
	f.Scopes = append(f.Scopes, model.Scope{ID: root, File: f.File.ID, Kind: "file", Range: whole})
	type event struct {
		r        model.Range
		def, ref int
		id       model.ID
	}
	events := make([]event, 0, len(f.Definitions)+len(f.References))
	for i, d := range f.Definitions {
		if i&255 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		events = append(events, event{d.Range, i, -1, d.ID})
		f.Scopes = append(f.Scopes, model.Scope{ID: model.ScopeID(f.File.Path, f.File.Content, Version, d.Kind, d.Name, d.Range), File: f.File.ID, Kind: d.Kind, Name: d.Name, Range: d.Range})
	}
	for i, r := range f.References {
		if i&255 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		events = append(events, event{r.Range, -1, i, r.ID})
	}
	sort.Slice(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if a.r.Start.Byte != b.r.Start.Byte {
			return a.r.Start.Byte < b.r.Start.Byte
		}
		if a.r.End.Byte != b.r.End.Byte {
			return a.r.End.Byte > b.r.End.Byte
		}
		return a.id < b.id
	})
	var stack []event
	for i := 0; i < len(events); {
		if err := ctx.Err(); err != nil {
			return err
		}
		a := events[i]
		j := i + 1
		for j < len(events) && events[j].r == a.r {
			j++
		}
		for len(stack) > 0 && stack[len(stack)-1].r.End.Byte < a.r.End.Byte {
			stack = stack[:len(stack)-1]
		}
		sid := root
		var did model.ID
		if len(stack) > 0 {
			p := stack[len(stack)-1]
			sid = f.Scopes[p.def+1].ID
			did = p.id
		}
		chosen := -1
		for k := i; k < j; k++ {
			ev := events[k]
			if ev.def >= 0 {
				f.Definitions[ev.def].Scope = sid
				f.Scopes[ev.def+1].Parent = sid
				if chosen < 0 {
					chosen = k
				}
			} else {
				f.References[ev.ref].Scope = sid
				f.References[ev.ref].Container = did
			}
		}
		if chosen >= 0 {
			stack = append(stack, events[chosen])
		}
		i = j
	}
	return ctx.Err()
}
