package store

import (
	"encoding/json"
	"fmt"
	"github.com/sirmick/wash/codeindex/model"
	"strings"
	"testing"
)

func TestOverviewComponentsInspectAcrossPages(t *testing.T) {
	s, root := fixture(t)
	publish(t, s, root, "", "text")
	diag := model.Diagnostic{Code: "overview", Severity: model.Warning, Message: "candidate components"}
	s.options.OverviewBuilder = func(fs []model.FileFacts, _ model.ResolutionResult) (model.OverviewResult, error) {
		r := model.OverviewResult{Meta: model.Meta{Diagnostics: []model.Diagnostic{diag}}}
		for i := 0; i < 60; i++ {
			r.Components = append(r.Components, model.Component{ID: model.ID(fmt.Sprintf("component-%02d", i)), Name: fmt.Sprintf("package %d", i), Kind: "package", Files: []model.ID{fs[0].File.ID}, Evidence: []model.ID{fs[0].File.ID}})
		}
		return r, nil
	}
	q := model.Query{Root: root.AbsolutePath}
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	page, e := v.Overview(ctx, model.OverviewRequest{Query: q})
	if e != nil || len(page.Components) != 50 || page.NextCursor == "" {
		t.Fatalf("page %+v %v", page, e)
	}
	q.Revision = page.Revision
	last, e := v.Overview(ctx, model.OverviewRequest{Query: q, PageRequest: model.PageRequest{Cursor: page.NextCursor}})
	if e != nil || len(last.Components) != 10 {
		t.Fatal(e)
	}
	for _, component := range append(page.Components, last.Components...) {
		got, e := v.Inspect(ctx, model.InspectRequest{Query: q, ID: component.ID})
		if e != nil || got.Component == nil || !same(*got.Component, component) || got.Location != nil || len(got.Diagnostics) != 1 {
			t.Fatalf("component inspection %+v %v", got, e)
		}
		wire, e := json.Marshal(got)
		if e != nil || strings.Contains(string(wire), `"location"`) {
			t.Fatalf("non-file location leaked %s %v", wire, e)
		}
	}
}
func TestHistoryAndSearchCommitsInspectWithoutFileLocation(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "text")
	id := strings.Repeat("1", 40)
	commit := model.Commit{ObjectID: id, Message: model.Text("historical message"), Author: model.GitPerson{Name: model.Text("author")}}
	batch := model.HistoryBatch{Mode: model.HistoryReplace, TraversalComplete: true, Coverage: model.HistoryCoverage{Refs: []model.RefTarget{{Name: "HEAD", ObjectID: id}}}, Commits: []model.Commit{commit}}
	rev, e := s.PublishHistory(ctx, root, rev, batch)
	if e != nil {
		t.Fatal(e)
	}
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	h, e := v.History(ctx, model.HistoryRequest{Query: q})
	if e != nil || len(h.Commits) != 1 {
		t.Fatal(e)
	}
	hits, e := v.Search(ctx, model.SearchRequest{Query: q, Corpus: model.HistoryMessages, Text: "historical"})
	if e != nil || len(hits.Hits) != 1 {
		t.Fatal(e)
	}
	for _, node := range []model.ID{model.ID(h.Commits[0].ObjectID), hits.Hits[0].ID} {
		r, e := v.Inspect(ctx, model.InspectRequest{Query: q, ID: node})
		if e != nil || r.Commit == nil || !same(*r.Commit, commit) || r.Location != nil || r.File != nil || r.Component != nil {
			t.Fatalf("commit inspect %+v %v", r, e)
		}
		wire, e := json.Marshal(r)
		if e != nil || strings.Contains(string(wire), `"location"`) {
			t.Fatalf("non-file location leaked %s %v", wire, e)
		}
	}
	v.Close()
	batch.Commits[0].ObjectID = strings.Repeat("2", 40)
	batch.Coverage.Refs[0].ObjectID = batch.Commits[0].ObjectID
	rev, e = s.PublishHistory(ctx, root, rev, batch)
	if e != nil {
		t.Fatal(e)
	}
	q.Revision = rev
	v, e = s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	_, e = v.Inspect(ctx, model.InspectRequest{Query: q, ID: model.ID(id)})
	code(t, e, model.NotFound)
}

func TestChunkInspectionPreservesExactSelectedRange(t *testing.T) {
	s, root := fixture(t)
	in, f := input("a.txt", "prefix\nneedle tail\n")
	left, _ := model.RangeFor(in.Content, 0, 7)
	right, _ := model.RangeFor(in.Content, 7, int64(len(in.Content)))
	f.Chunks = []model.TextChunk{{ID: model.ChunkID(f.File.Path, f.File.Content, "", left), Range: left, Text: in.Content[:7]}, {ID: model.ChunkID(f.File.Path, f.File.Content, "", right), Range: right, Text: in.Content[7:]}}
	p, e := s.Begin(ctx, root, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Put(ctx, in, f); e != nil {
		t.Fatal(e)
	}
	if _, e = p.Commit(ctx, manifest(f), model.ResolutionResult{}); e != nil {
		t.Fatal(e)
	}
	q := model.Query{Root: root.AbsolutePath}
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	hits, e := v.Search(ctx, model.SearchRequest{Query: q, Text: "needle"})
	if e != nil || len(hits.Hits) != 1 {
		t.Fatal(e)
	}
	r, e := v.Inspect(ctx, model.InspectRequest{Query: q, ID: hits.Hits[0].ID})
	if e != nil || r.Location == nil || r.Location.Range == nil || *r.Location.Range != right || r.File == nil || r.File.ID != f.File.ID || string(r.Excerpt) != "needle tail\n" {
		t.Fatalf("chunk range lost: %+v %v", r, e)
	}
}
