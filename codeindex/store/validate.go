package store

import (
	"bytes"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
)

func searchable(d model.FileDisposition) bool {
	return d == model.DispositionIndexed || d == model.DispositionTextOnly || d == model.DispositionUnsupported
}
func validateRecord(f model.FileRecord) error {
	bad := func() error { return api(model.InvalidArgument, "invalid file kind, source, disposition or metadata") }
	if f.Path.Validate() != nil || f.ID != model.FileID(f.Path) || f.Size < -1 {
		return bad()
	}
	if f.Source != model.WorkingTree && f.Source != model.GitBlob {
		return bad()
	}
	if f.Kind != model.Regular && f.Kind != model.Symlink && f.Kind != model.Directory {
		return bad()
	}
	if !searchable(f.Disposition) && f.Disposition != model.DispositionBinary && f.Disposition != model.DispositionSkipped {
		return bad()
	}
	if f.Kind != model.Regular && f.Disposition != model.DispositionSkipped {
		return bad()
	}
	if f.ExclusionReason != "" && (f.Disposition != model.DispositionSkipped || f.Reason != f.ExclusionReason) {
		return bad()
	}
	if f.Kind == model.Symlink && f.Content != model.HashContent(f.LinkTarget) {
		return bad()
	}
	if f.Kind != model.Symlink && len(f.LinkTarget) > 0 {
		return bad()
	}
	if f.Kind == model.Directory && f.Content != "" {
		return bad()
	}
	return nil
}
func validateInput(in model.FileInput, f model.FileFacts) error {
	if e := validateRecord(in.File); e != nil {
		return e
	}
	if e := validateRecord(f.File); e != nil {
		return e
	}
	if f.File.ID != in.File.ID || f.File.Path != in.File.Path || f.File.Kind != in.File.Kind || f.File.Source != in.File.Source || f.File.Size != in.File.Size || f.File.Content != in.File.Content || f.Versions != in.Versions {
		return api(model.InvalidArgument, "facts do not match source")
	}
	for _, d := range f.Diagnostics {
		if d.Severity == model.Error {
			return api(model.InvalidArgument, "error-bearing file facts")
		}
	}
	text := searchable(f.File.Disposition)
	if !text && (len(f.Chunks) > 0 || len(f.Definitions) > 0 || len(f.References) > 0 || len(f.Scopes) > 0) {
		return api(model.InvalidArgument, "metadata cannot contribute text or source facts")
	}
	if f.File.Kind == model.Regular && f.File.Disposition != model.DispositionSkipped {
		if int64(len(in.Content)) != f.File.Size || model.HashContent(in.Content) != f.File.Content {
			return api(model.InvalidArgument, "source size/hash mismatch")
		}
	}
	// Derive all requested coordinates in one pass, not one full scan per fact.
	points := map[int64]model.Position{}
	mark := func(r model.Range) error {
		if r.Validate(int64(len(in.Content))) != nil {
			return api(model.InvalidArgument, "invalid source span")
		}
		points[r.Start.Byte] = model.Position{}
		points[r.End.Byte] = model.Position{}
		return nil
	}
	for _, d := range f.Definitions {
		if e := mark(d.Range); e != nil {
			return e
		}
	}
	for _, r := range f.References {
		if e := mark(r.Range); e != nil {
			return e
		}
	}
	for _, scope := range f.Scopes {
		if e := mark(scope.Range); e != nil {
			return e
		}
	}
	for _, c := range f.Chunks {
		if e := mark(c.Range); e != nil {
			return e
		}
	}
	pos := model.Position{}
	for i := 0; i <= len(in.Content); i++ {
		pos.Byte = int64(i)
		if _, ok := points[int64(i)]; ok {
			points[int64(i)] = pos
		}
		if i < len(in.Content) {
			if in.Content[i] == '\n' {
				pos.Line++
				pos.Column = 0
			} else {
				pos.Column++
			}
		}
	}
	seen := map[model.ID]bool{f.File.ID: true}
	check := func(id model.ID, want model.ID, r model.Range) error {
		if id != want || seen[id] {
			return api(model.InvalidArgument, "noncanonical or duplicate fact ID")
		}
		seen[id] = true
		actual := model.Range{Start: points[r.Start.Byte], End: points[r.End.Byte]}
		if actual != r {
			return api(model.InvalidArgument, "source coordinates do not match bytes")
		}
		return nil
	}
	for _, d := range f.Definitions {
		if d.File != f.File.ID {
			return api(model.InvalidArgument, "definition file mismatch")
		}
		if e := check(d.ID, model.DefinitionID(f.File.Path, f.File.Content, f.Versions.Extractor, d.Name, d.Kind, d.Range), d.Range); e != nil {
			return e
		}
	}
	for _, r := range f.References {
		if r.File != f.File.ID {
			return api(model.InvalidArgument, "reference file mismatch")
		}
		if e := check(r.ID, model.ReferenceID(f.File.Path, f.File.Content, f.Versions.Extractor, string(r.Kind), r.WrittenTarget, r.Range), r.Range); e != nil {
			return e
		}
	}
	scopes := map[model.ID]bool{}
	for _, s := range f.Scopes {
		if s.File != f.File.ID {
			return api(model.InvalidArgument, "scope file mismatch")
		}
		if e := check(s.ID, model.ScopeID(f.File.Path, f.File.Content, f.Versions.Extractor, s.Kind, s.Name, s.Range), s.Range); e != nil {
			return e
		}
		scopes[s.ID] = true
	}
	for _, s := range f.Scopes {
		if s.Parent != "" && !scopes[s.Parent] {
			return api(model.InvalidArgument, "scope parent missing")
		}
	}
	parents := map[model.ID]model.ID{}
	for _, scope := range f.Scopes {
		parents[scope.ID] = scope.Parent
	}
	done := map[model.ID]bool{}
	for _, scope := range f.Scopes {
		chain := []model.ID{}
		active := map[model.ID]bool{}
		for id := scope.ID; id != "" && !done[id]; id = parents[id] {
			if active[id] {
				return api(model.InvalidArgument, "cyclic scope parents")
			}
			active[id] = true
			chain = append(chain, id)
		}
		for _, id := range chain {
			done[id] = true
		}
	}
	chunks := append([]model.TextChunk{}, f.Chunks...)
	sort.Slice(chunks, func(i, j int) bool { return chunks[i].Range.Start.Byte < chunks[j].Range.Start.Byte })
	end := int64(0)
	for _, c := range chunks {
		if e := check(c.ID, model.ChunkID(f.File.Path, f.File.Content, f.Versions.Extractor, c.Range), c.Range); e != nil {
			return e
		}
		if c.Range.Start.Byte != end || c.Range.End.Byte <= end || !bytes.Equal(c.Text, in.Content[c.Range.Start.Byte:c.Range.End.Byte]) {
			return api(model.InvalidArgument, "chunks must cover source contiguously and exactly")
		}
		end = c.Range.End.Byte
	}
	if text && end != int64(len(in.Content)) {
		return api(model.InvalidArgument, "searchable source has incomplete chunk coverage")
	}
	return nil
}
