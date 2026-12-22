package store

import (
	"context"
	"github.com/sirmick/wash/codeindex/model"
	"strings"
	"testing"
	"time"
)

func TestReviewedPublicationValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*model.FileInput, *model.FileFacts)
	}{
		{"no chunks", func(i *model.FileInput, f *model.FileFacts) { f.Chunks = nil }},
		{"unknown disposition", func(i *model.FileInput, f *model.FileFacts) {
			i.File.Disposition = "bogus"
			f.File.Disposition = "bogus"
		}},
		{"empty disposition", func(i *model.FileInput, f *model.FileFacts) { i.File.Disposition = ""; f.File.Disposition = "" }},
		{"error disposition", func(i *model.FileInput, f *model.FileFacts) {
			i.File.Disposition = model.DispositionError
			f.File.Disposition = model.DispositionError
		}},
		{"unknown kind", func(i *model.FileInput, f *model.FileFacts) { i.File.Kind = "bogus"; f.File.Kind = "bogus" }},
		{"unknown source", func(i *model.FileInput, f *model.FileFacts) { i.File.Source = "bogus"; f.File.Source = "bogus" }},
		{"wrong size", func(i *model.FileInput, f *model.FileFacts) { i.File.Size++; f.File.Size++ }},
		{"metadata text", func(i *model.FileInput, f *model.FileFacts) {
			i.File.Disposition = model.DispositionBinary
			f.File.Disposition = model.DispositionBinary
		}},
		{"symlink searchable", func(i *model.FileInput, f *model.FileFacts) { i.File.Kind = model.Symlink; f.File.Kind = model.Symlink }},
		{"bad coordinates", func(i *model.FileInput, f *model.FileFacts) { f.Chunks[0].Range.End.Line++ }},
		{"duplicate chunk", func(i *model.FileInput, f *model.FileFacts) { f.Chunks = append(f.Chunks, f.Chunks[0]) }},
		{"chunk identity", func(i *model.FileInput, f *model.FileFacts) { f.Chunks[0].ID = "bogus" }},
		{"gap", func(i *model.FileInput, f *model.FileFacts) {
			c := &f.Chunks[0]
			c.Range, _ = model.RangeFor(i.Content, 1, int64(len(i.Content)))
			c.Text = i.Content[1:]
			c.ID = model.ChunkID(f.File.Path, f.File.Content, "", c.Range)
		}},
		{"file error", func(i *model.FileInput, f *model.FileFacts) {
			f.Diagnostics = []model.Diagnostic{{Severity: model.Error, Message: "failure"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, root := fixture(t)
			rev := publish(t, s, root, "", "old source")
			p, e := s.Begin(ctx, root, rev)
			if e != nil {
				t.Fatal(e)
			}
			a, f := input("new.txt", "selected\ntext")
			tc.mutate(&a, &f)
			e = p.Put(ctx, a, f)
			code(t, e, model.InvalidArgument)
			p.Abort(ctx)
			v, e := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath, Revision: rev})
			if e != nil {
				t.Fatal("invalid publication changed revision", e)
			}
			v.Close()
		})
	}
}
func TestReviewedWholeLineContext(t *testing.T) {
	source := "before\nselected tail\nafter\n"
	for _, tc := range []struct {
		name       string
		a, b       int64
		lines, max int
		want       string
		trunc      bool
	}{{"line start", 7, 15, 1, 0, source, false}, {"mid line", 9, 12, 1, 0, source, false}, {"line end", 7, 21, 1, 0, source, false}, {"EOF", 21, 27, 1, 0, "selected tail\nafter\n", false}, {"budget", 7, 15, 1, 8, "selected", true}, {"no context", 7, 15, 0, 0, "selected", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, root := fixture(t)
			a, f := input("a.txt", source)
			rg, e := model.RangeFor(a.Content, tc.a, tc.b)
			if e != nil {
				t.Fatal(e)
			}
			d := model.Definition{File: f.File.ID, Name: "selected", Kind: "symbol", Range: rg}
			d.ID = model.DefinitionID(f.File.Path, f.File.Content, "", d.Name, d.Kind, rg)
			f.Definitions = []model.Definition{d}
			p, _ := s.Begin(ctx, root, "")
			if e = p.Put(ctx, a, f); e != nil {
				t.Fatal(e)
			}
			_, e = p.Commit(ctx, manifest(f), model.ResolutionResult{})
			if e != nil {
				t.Fatal(e)
			}
			v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
			defer v.Close()
			out, e := v.Inspect(ctx, model.InspectRequest{Query: model.Query{Root: root.AbsolutePath}, ID: d.ID, ContextLines: tc.lines, MaxBytes: tc.max})
			if e != nil || string(out.Excerpt) != tc.want || out.Truncated != tc.trunc || *out.Location.Range != rg {
				t.Fatalf("excerpt=%q truncated=%v err=%v", out.Excerpt, out.Truncated, e)
			}
		})
	}
}
func TestReviewedMissingBlobAndPriorEvidence(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "source")
	id, blob := strings.Repeat("1", 40), strings.Repeat("a", 40)
	batch := model.HistoryBatch{Mode: model.HistoryReplace, TraversalComplete: true, Coverage: model.HistoryCoverage{Refs: []model.RefTarget{{Name: "HEAD", ObjectID: id}}, MissingObjects: []string{blob, blob}}, Commits: []model.Commit{{ObjectID: id}}, Changes: []model.Change{{Commit: id, ParentOrdinal: -1, Path: "a.txt", Kind: model.Added, AfterBlob: blob}}}
	rev, e := s.PublishHistory(ctx, root, rev, batch)
	if e != nil {
		t.Fatal(e)
	}
	batch = model.HistoryBatch{Mode: model.HistoryMerge, TraversalComplete: true, BaseRefs: batch.Coverage.Refs, Coverage: model.HistoryCoverage{Refs: batch.Coverage.Refs, Complete: true}}
	_, e = s.PublishHistory(ctx, root, rev, batch)
	if e != nil {
		t.Fatal(e)
	}
	v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	defer v.Close()
	h, e := v.History(ctx, model.HistoryRequest{Query: model.Query{Root: root.AbsolutePath}})
	if e != nil || h.CoverageHistory.Complete || len(h.CoverageHistory.MissingObjects) != 1 || h.CoverageHistory.MissingObjects[0] != blob {
		t.Fatalf("missing evidence lost %+v %v", h.CoverageHistory, e)
	}
}
func TestReviewedRootBindingAndCancellation(t *testing.T) {
	s, root := fixture(t)
	root.Host = "host-a"
	rev := publish(t, s, root, "", "source")
	for _, r := range []model.Root{{ID: root.ID, Host: "host-b", AbsolutePath: root.AbsolutePath}, {ID: "other", Host: root.Host, AbsolutePath: root.AbsolutePath}} {
		p, e := s.Begin(ctx, r, rev)
		if p != nil {
			p.Abort(ctx)
		}
		code(t, e, model.InvalidArgument)
	}
	v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	defer v.Close()
	cc, cancel := context.WithCancel(ctx)
	cancel()
	_, e := v.Status(cc, model.StatusRequest{Root: root.AbsolutePath})
	code(t, e, model.Canceled)
	_, e = v.Search(cc, model.SearchRequest{Query: model.Query{Root: root.AbsolutePath}, Text: "source"})
	code(t, e, model.Canceled)
	_, e = s.Begin(cc, root, rev)
	code(t, e, model.Canceled)
	p, _ := s.Begin(ctx, root, rev)
	defer p.Abort(ctx)
	a, _ := input("a.txt", "source")
	e = p.Reuse(cc, a.File)
	code(t, e, model.Canceled)
}
func TestReviewedLiteralSearchNamesPathsAndErrors(t *testing.T) {
	s, root := fixture(t)
	a, f := input("some/path.go", "fmt::runtime foo.bar hyphenated-name literal\"quotes")
	rg, _ := model.RangeFor(a.Content, 0, 3)
	d := model.Definition{File: f.File.ID, Name: "SyntheticName", Kind: "symbol", Range: rg}
	d.ID = model.DefinitionID(f.File.Path, f.File.Content, "", d.Name, d.Kind, rg)
	f.Definitions = []model.Definition{d}
	p, _ := s.Begin(ctx, root, "")
	if e := p.Put(ctx, a, f); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Commit(ctx, manifest(f), model.ResolutionResult{}); e != nil {
		t.Fatal(e)
	}
	v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	defer v.Close()
	for _, text := range []string{"fmt::runtime", "foo.bar", "some/path.go", "hyphenated-name", `literal"quotes`, "SyntheticName", "fmt::runtime foo.bar"} {
		r, e := v.Search(ctx, model.SearchRequest{Query: model.Query{Root: root.AbsolutePath}, Text: text})
		if e != nil || len(r.Hits) != 1 {
			t.Fatalf("%q hits=%d err=%v", text, len(r.Hits), e)
		}
	}
	for _, text := range []string{`"`, "OR", `foo.bar absent`} {
		r, e := v.Search(ctx, model.SearchRequest{Query: model.Query{Root: root.AbsolutePath}, Text: text})
		if e != nil || len(r.Hits) != 0 {
			t.Fatalf("literal %q hits=%d err=%v", text, len(r.Hits), e)
		}
	}
	v.Close()
	_, e := v.Search(ctx, model.SearchRequest{Query: model.Query{Root: root.AbsolutePath}, Text: "foo"})
	code(t, e, model.IOFailure)
}
func TestReviewedPoolReservesWriter(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "source")
	held := []model.Snapshot{}
	for i := 0; i < 8; i++ {
		v, e := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
		if e != nil {
			t.Fatal(e)
		}
		held = append(held, v)
	}
	defer func() {
		for _, v := range held {
			v.Close()
		}
	}()
	limited, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, e := s.Snapshot(limited, model.Query{Root: root.AbsolutePath})
	code(t, e, model.Canceled)
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal("readers starved writer", e)
	}
	p.Abort(ctx)
	if s.db.Stats().OpenConnections > 8 || s.writeDB.Stats().OpenConnections > 1 {
		t.Fatal("pool exceeded bound")
	}
}
func TestReviewedOverviewDiagnosticsErrors(t *testing.T) {
	s, root := fixture(t)
	publish(t, s, root, "", "source")
	diag := model.Diagnostic{Code: "overview", Message: "incomplete", Severity: model.Warning}
	s.options.OverviewBuilder = func([]model.FileFacts, model.ResolutionResult) (model.OverviewResult, error) {
		return model.OverviewResult{Meta: model.Meta{Diagnostics: []model.Diagnostic{diag, diag}}}, nil
	}
	v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	defer v.Close()
	r, e := v.Overview(ctx, model.OverviewRequest{Query: model.Query{Root: root.AbsolutePath}})
	if e != nil || len(r.Diagnostics) != 1 {
		t.Fatalf("diagnostics %+v %v", r, e)
	}
	s.options.OverviewBuilder = func([]model.FileFacts, model.ResolutionResult) (model.OverviewResult, error) {
		return model.OverviewResult{}, &model.APIError{Code: model.ResourceExhausted, Message: "limit"}
	}
	r, e = v.Overview(ctx, model.OverviewRequest{Query: model.Query{Root: root.AbsolutePath}})
	code(t, e, model.ResourceExhausted)
	if r.Revision != "" {
		t.Fatal("partial success on overview failure")
	}
}

func TestStatusDoesNotDecodeGraphOrHistory(t *testing.T) {
	s, root := fixture(t)
	publish(t, s, root, "", "text")
	if _, e := s.writeDB.Exec("UPDATE payloads SET data=? WHERE name IN ('resolution','history')", []byte("invalid JSON")); e != nil {
		t.Fatal(e)
	}
	v, e := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	if _, e = v.Status(ctx, model.StatusRequest{Root: root.AbsolutePath}); e != nil {
		t.Fatal("status loaded unrelated payload", e)
	}
	out, e := v.Inspect(ctx, model.InspectRequest{Query: model.Query{Root: root.AbsolutePath}, ID: model.FileID("a.txt")})
	if e != nil || string(out.Excerpt) != "text" {
		t.Fatal("targeted inspect loaded unrelated payload", e)
	}
	_, e = v.Related(ctx, model.RelatedRequest{Query: model.Query{Root: root.AbsolutePath}, ID: "ref"})
	code(t, e, model.IOFailure)
	v.Close()
	_, e = v.Status(ctx, model.StatusRequest{Root: root.AbsolutePath})
	code(t, e, model.IOFailure)
}

func TestLegacySchemaMigrationPreservesBindingAndInvalidatesCursor(t *testing.T) {
	s, root := fixture(t)
	publish(t, s, root, "", "text")
	tx, e := s.writeDB.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	st, e := readState(ctx, tx)
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []struct {
		name string
		out  any
	}{{"manifest", &st.Manifest}, {"resolution", &st.Resolution}, {"history", &st.History}} {
		if e = loadPayload(ctx, tx, p.name, p.out); e != nil {
			t.Fatal(e)
		}
	}
	st.Revision = "legacy-revision"
	b, _ := encode(st)
	if _, e = tx.Exec("UPDATE state SET data=?", b); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec("DROP TABLE payloads;PRAGMA user_version=0;"); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	s.Close()
	next, e := Open(s.path, Options{})
	if e != nil {
		t.Fatal(e)
	}
	defer next.Close()
	_, e = next.Snapshot(ctx, model.Query{Root: root.AbsolutePath, Revision: "legacy-revision"})
	code(t, e, model.StaleRevision)
	v, e := next.Snapshot(ctx, model.Query{Root: root.AbsolutePath})
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	r, e := v.Inspect(ctx, model.InspectRequest{Query: model.Query{Root: root.AbsolutePath}, ID: model.FileID("a.txt")})
	if e != nil || string(r.Excerpt) != "text" || r.Root != root {
		t.Fatal("legacy migration lost state", e)
	}
}

func TestReviewedErrorClassificationAndResolutionRollback(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "text")
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal(e)
	}
	a, f := input("a.txt", "text")
	if e = p.Put(ctx, a, f); e != nil {
		t.Fatal(e)
	}
	_, e = p.Commit(ctx, manifest(f), model.ResolutionResult{Diagnostics: []model.Diagnostic{{Severity: model.Error, Message: "resolver failed"}}})
	code(t, e, model.InvalidArgument)
	p.Abort(ctx)
	e = p.Reuse(ctx, a.File)
	code(t, e, model.IOFailure)
	v, e := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath, Revision: rev})
	if e != nil {
		t.Fatal(e)
	}
	v.Close()
	if _, e = s.writeDB.Exec("DROP TABLE state"); e != nil {
		t.Fatal(e)
	}
	_, e = s.Begin(ctx, root, rev)
	code(t, e, model.IOFailure)
}

func TestSearchHitCanBeInspected(t *testing.T) {
	s, root := fixture(t)
	publish(t, s, root, "", "selected text")
	q := model.Query{Root: root.AbsolutePath}
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	hits, e := v.Search(ctx, model.SearchRequest{Query: q, Text: "selected"})
	if e != nil || len(hits.Hits) != 1 {
		t.Fatal(e)
	}
	r, e := v.Inspect(ctx, model.InspectRequest{Query: q, ID: hits.Hits[0].ID})
	if e != nil || string(r.Excerpt) != "selected text" {
		t.Fatal("search hit cannot be inspected", e)
	}
}
