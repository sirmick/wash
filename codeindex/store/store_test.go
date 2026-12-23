package store

import (
	"context"
	"errors"
	"github.com/sirmick/wash/codeindex/model"
	"path/filepath"
	"strings"
	"testing"
)

var ctx = context.Background()

func fixture(t *testing.T) (*Store, model.Root) {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, model.Root{ID: "test", AbsolutePath: t.TempDir()}
}
func input(path, text string) (model.FileInput, model.FileFacts) {
	p := model.Path(path)
	src := []byte(text)
	f := model.FileRecord{ID: model.FileID(p), Path: p, Kind: model.Regular, Source: model.WorkingTree, Content: model.HashContent(src), Size: int64(len(src)), Disposition: model.DispositionTextOnly}
	rg, _ := model.RangeFor(src, 0, int64(len(src)))
	facts := model.FileFacts{File: f, Chunks: []model.TextChunk{{ID: model.ChunkID(p, f.Content, "", rg), Range: rg, Text: src}}}
	return model.FileInput{File: f, Content: src}, facts
}
func manifest(fs ...model.FileFacts) model.Manifest {
	m := model.Manifest{}
	for _, f := range fs {
		m.Files = append(m.Files, model.ManifestFile{Path: f.File.Path, Content: f.File.Content, Kind: f.File.Kind, Source: f.File.Source, Disposition: f.File.Disposition})
	}
	return m
}
func publish(t *testing.T, s *Store, root model.Root, rev model.Revision, text string) model.Revision {
	t.Helper()
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Abort(ctx)
	a, af := input("a.txt", text)
	b, bf := input("b.txt", "alpha beta")
	if e = p.Put(ctx, a, af); e != nil {
		t.Fatal(e)
	}
	if e = p.Put(ctx, b, bf); e != nil {
		t.Fatal(e)
	}
	v, e := p.Commit(ctx, manifest(af, bf), model.ResolutionResult{})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func code(t *testing.T, e error, c model.ErrorCode) {
	t.Helper()
	var a *model.APIError
	if !errors.As(e, &a) || a.Code != c {
		t.Fatalf("got %v want %s", e, c)
	}
}
func TestPublicationReadersRollbackCursorGC(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "alpha one")
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	snap, e := s.Snapshot(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	first, e := snap.Search(ctx, model.SearchRequest{Query: q, PageRequest: model.PageRequest{Limit: 1}, Text: "alpha"})
	if e != nil || len(first.Hits) != 1 || first.NextCursor == "" {
		t.Fatalf("search %+v %v", first, e)
	}
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Begin(ctx, root, rev)
	code(t, e, model.Busy)
	a, af := input("a.txt", "replacement")
	p.Put(ctx, a, af)
	p.Abort(ctx)
	still, _ := s.Snapshot(ctx, q)
	r, e := still.Inspect(ctx, model.InspectRequest{Query: q, ID: a.File.ID})
	still.Close()
	if e != nil || string(r.Excerpt) != "alpha one" {
		t.Fatal("abort changed source", e)
	}
	newer := publish(t, s, root, rev, "new text")
	old, e := snap.Inspect(ctx, model.InspectRequest{Query: q, ID: a.File.ID})
	if e != nil || string(old.Excerpt) != "alpha one" {
		t.Fatal("reader switched snapshot", e)
	}
	_, e = s.Snapshot(ctx, q)
	code(t, e, model.StaleRevision)
	q.Revision = newer
	v, _ := s.Snapshot(ctx, q)
	defer v.Close()
	_, e = v.Search(ctx, model.SearchRequest{Query: q, PageRequest: model.PageRequest{Cursor: first.NextCursor}, Text: "alpha"})
	code(t, e, model.InvalidArgument)
	before, e := v.Search(ctx, model.SearchRequest{Query: q, Text: "alpha"})
	if e != nil {
		t.Fatal(e)
	}
	v.Close()
	if e = s.GC(ctx); e != nil {
		t.Fatal(e)
	}
	v, _ = s.Snapshot(ctx, q)
	defer v.Close()
	after, e := v.Search(ctx, model.SearchRequest{Query: q, Text: "alpha"})
	if e != nil || !same(before, after) {
		t.Fatal("GC changed ranking", e)
	}
}
func TestReuseDeletionCleanEquality(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "alpha one")
	files, e := s.Files(ctx, model.Query{Root: root.AbsolutePath})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Abort(ctx)
	if e = p.Reuse(ctx, files[0]); e != nil {
		t.Fatal(e)
	}
	_, af := input("a.txt", "alpha one")
	rev, e = p.Commit(ctx, manifest(af), model.ResolutionResult{})
	if e != nil {
		t.Fatal(e)
	}
	fs, _ := s.Files(ctx, model.Query{Root: root.AbsolutePath})
	if len(fs) != 1 {
		t.Fatal("deletion failed")
	}
	clean, r2 := fixture(t)
	cp, _ := clean.Begin(ctx, r2, "")
	a, af := input("a.txt", "alpha one")
	cp.Put(ctx, a, af)
	cr, e := cp.Commit(ctx, manifest(af), model.ResolutionResult{})
	if e != nil || cr != rev {
		t.Fatalf("clean/incremental mismatch %s %s %v", cr, rev, e)
	}
}
func TestHistoryAtomicityAndWitness(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "alpha")
	id := strings.Repeat("1", 40)
	id2 := strings.Repeat("2", 40)
	blob := strings.Repeat("a", 40)
	b := model.HistoryBatch{Mode: model.HistoryMerge, TraversalComplete: true, Coverage: model.HistoryCoverage{Refs: []model.RefTarget{{Name: "HEAD", ObjectID: id}}}, Commits: []model.Commit{{ObjectID: id, Message: model.Text("initial")}}, Changes: []model.Change{{Commit: id, ParentOrdinal: -1, Path: "a.txt", Kind: model.Added, AfterBlob: blob}}}
	rev, e := s.PublishHistory(ctx, root, rev, b)
	if e != nil {
		t.Fatal(e)
	}
	sameRev, e := s.PublishHistory(ctx, root, rev, model.HistoryBatch{Mode: model.HistoryMerge, TraversalComplete: true, BaseRefs: b.Coverage.Refs, Coverage: b.Coverage})
	if e != nil || sameRev != rev {
		t.Fatal("idempotent history", e)
	}
	bad := b
	bad.BaseRefs = b.Coverage.Refs
	bad.Coverage.Refs = []model.RefTarget{{Name: "HEAD", ObjectID: id2}}
	bad.Commits = []model.Commit{{ObjectID: id2}}
	bad.Changes = nil
	_, e = s.PublishHistory(ctx, root, rev, bad)
	code(t, e, model.InvalidArgument)
	v, e := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath, Revision: rev})
	if e != nil {
		t.Fatal("failed history published", e)
	}
	v.Close()
	bad.Commits[0].Parents = []string{id}
	rev, e = s.PublishHistory(ctx, root, rev, bad)
	if e != nil {
		t.Fatal(e)
	}
	s.options.ReadBlob = func(ctx context.Context, r model.BlobRequest) (model.BlobResult, error) {
		return model.BlobResult{ObjectID: r.ObjectID, Bytes: []byte("old"), Content: model.HashContent([]byte("old"))}, nil
	}
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	v, _ = s.Snapshot(ctx, q)
	defer v.Close()
	r, e := v.Inspect(ctx, model.InspectRequest{Query: q, Historical: &model.HistoricalSource{Commit: id, ParentOrdinal: -1, Side: model.AfterChange, Blob: blob, Path: "a.txt"}})
	if e != nil || string(r.Excerpt) != "old" {
		t.Fatal("historical inspect", e)
	}
	h, e := v.History(ctx, model.HistoryRequest{Query: q})
	if e != nil || len(h.Commits) != 2 || h.Commits[0].ObjectID != id2 || !h.CoverageHistory.Complete {
		t.Fatalf("history %+v %v", h, e)
	}
}
func TestReplacementRemovesHistoryCorpusAndKeepsSource(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "alpha")
	a, b := strings.Repeat("1", 40), strings.Repeat("2", 40)
	batch := func(id, msg string) model.HistoryBatch {
		return model.HistoryBatch{Mode: model.HistoryReplace, TraversalComplete: true, Coverage: model.HistoryCoverage{Refs: []model.RefTarget{{Name: "HEAD", ObjectID: id}}}, Commits: []model.Commit{{ObjectID: id, Message: model.Text(msg)}}}
	}
	var e error
	rev, e = s.PublishHistory(ctx, root, rev, batch(a, "obsolete"))
	if e != nil {
		t.Fatal(e)
	}
	rev, e = s.PublishHistory(ctx, root, rev, batch(b, "retained"))
	if e != nil {
		t.Fatal(e)
	}
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	v, _ := s.Snapshot(ctx, q)
	defer v.Close()
	h, e := v.Search(ctx, model.SearchRequest{Query: q, Corpus: model.HistoryMessages, Text: "obsolete"})
	if e != nil || len(h.Hits) != 0 {
		t.Fatal("obsolete historical corpus", e)
	}
	h, e = v.Search(ctx, model.SearchRequest{Query: q, Text: "alpha"})
	if e != nil || len(h.Hits) != 2 {
		t.Fatal("history changed source", e)
	}
	// Re-publishing unchanged source after history must preserve the common revision.
	p, e := s.Begin(ctx, root, rev)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Abort(ctx)
	files, _ := s.Files(ctx, q)
	for _, f := range files {
		if e = p.Reuse(ctx, f); e != nil {
			t.Fatal(e)
		}
	}
	m, _ := s.Manifest(ctx, q)
	again, e := p.Commit(ctx, m, model.ResolutionResult{})
	if e != nil || again != rev {
		t.Fatalf("unchanged source changed revision %s %s %v", again, rev, e)
	}
}
func TestResolutionRecomputedWhenDefinitionIntroducesAmbiguity(t *testing.T) {
	s, root := fixture(t)
	a, af := input("a.txt", "target")
	b, bf := input("b.txt", "target")
	resolve := func(fs []model.FileFacts) model.ResolutionResult {
		state := model.Confirmed
		if len(fs) > 1 {
			state = model.Candidate
		}
		p := model.Provenance{Method: "fake-name-only"}
		e := model.Edge{From: "reference", To: fs[0].File.ID, Kind: model.Calls, State: state, Provenance: p}
		e.ID = model.EdgeID(e.From, e.To, "", e.Kind, e.State, p)
		return model.ResolutionResult{Edges: []model.Edge{e}}
	}
	p, _ := s.Begin(ctx, root, "")
	p.Put(ctx, a, af)
	rev, e := p.Commit(ctx, manifest(af), resolve([]model.FileFacts{af}))
	if e != nil {
		t.Fatal(e)
	}
	p, _ = s.Begin(ctx, root, rev)
	p.Reuse(ctx, af.File)
	p.Put(ctx, b, bf)
	rev, e = p.Commit(ctx, manifest(af, bf), resolve([]model.FileFacts{af, bf}))
	if e != nil {
		t.Fatal(e)
	}
	v, _ := s.Snapshot(ctx, model.Query{Root: root.AbsolutePath, Revision: rev})
	defer v.Close()
	got, e := v.Related(ctx, model.RelatedRequest{Query: model.Query{Root: root.AbsolutePath}, ID: "reference"})
	if e != nil || len(got.Edges) != 0 {
		t.Fatal("old confirmed edge survived ambiguity", e)
	}
	got, e = v.Related(ctx, model.RelatedRequest{Query: model.Query{Root: root.AbsolutePath}, ID: "reference", IncludeCandidates: true})
	if e != nil || len(got.Edges) != 1 || got.Edges[0].State != model.Candidate {
		t.Fatal("candidate missing", e)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].Path != af.File.Path || got.Nodes[0].ID != af.File.ID {
		t.Fatalf("wrong indexed endpoint: %+v", got.Nodes)
	}
}
