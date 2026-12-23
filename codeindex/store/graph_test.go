package store

import (
	"github.com/sirmick/wash/codeindex/model"
	"testing"
)

func TestMissingEndpointsAreLeaves(t *testing.T) {
	s, root := fixture(t)
	p, err := s.Begin(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Abort(ctx)
	in, f := input("a.go", "abc")
	if err = p.Put(ctx, in, f); err != nil {
		t.Fatal(err)
	}
	var r model.ResolutionResult
	link := func(a, b model.ID, name string, state model.EdgeState) {
		prov := model.Provenance{Method: "test", Version: "1", Evidence: []model.ID{"one", "two"}}
		r.Edges = append(r.Edges, model.Edge{ID: model.EdgeID(a, b, name, model.Calls, state, prov), From: a, To: b, Kind: model.Calls, State: state, ExternalTarget: name, Provenance: prov})
	}
	link("main", "a", "", model.Candidate)
	link("a", "main", "", model.Candidate)
	link("main", "", "missing", model.Unresolved)
	link("foreign", "", "missing", model.Unresolved)
	link("foreign", "", "outside", model.External)
	link("a", "a", "", model.Confirmed)
	if _, err = p.Commit(ctx, manifest(f), r); err != nil {
		t.Fatal(err)
	}
	q := model.Query{Root: root.AbsolutePath}
	v, err := s.Snapshot(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	for _, tc := range []struct {
		dir      model.Direction
		depth, n int
		incl     bool
	}{
		{model.Both, 2, 4, true}, {model.Both, 32, 4, true}, {model.Outgoing, 1, 2, true}, {model.Incoming, 1, 1, true}, {model.Both, 2, 0, false},
	} {
		got, err := v.Related(ctx, model.RelatedRequest{Query: q, ID: "main", Depth: tc.depth, Direction: tc.dir, IncludeCandidates: tc.incl})
		if err != nil || len(got.Edges) != tc.n {
			t.Fatalf("%+v: got %d edges, %v", tc, len(got.Edges), err)
		}
		for _, e := range got.Edges {
			if e.From == "foreign" || len(e.Provenance.Evidence) != 2 {
				t.Fatal(e)
			}
		}
	}
}

func TestReuseLeavesProjectionsUntouched(t *testing.T) {
	s, root := fixture(t)
	s.options.Materialize = true
	in, f := input("a.txt", "stable")
	scan := func(prev model.Revision) model.Revision {
		t.Helper()
		p, err := s.BeginScan(ctx, root, prev)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Abort(ctx)
		if prev == "" {
			err = p.Put(ctx, in, f)
		} else {
			err = p.Reuse(ctx, f.File)
		}
		if err != nil {
			t.Fatal(err)
		}
		rev, err := p.CommitScan(ctx, manifest(f))
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	rev := scan("")
	for _, table := range []string{"files", "summaries", "bodies", "fact_index", "chunks", "edges", "lookup_inputs", "payloads", "current_fts_data"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := s.writeDB.Exec("CREATE TRIGGER guard_" + table + "_" + op + " BEFORE " + op + " ON " + table + " BEGIN SELECT RAISE(ABORT,'rewrote unchanged projection'); END"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if scan(rev) != rev {
		t.Fatal("no-op changed revision")
	}
}

func TestExternalContentRollbackAndRemoval(t *testing.T) {
	s, root := fixture(t)
	rev := publish(t, s, root, "", "marker old")
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	snap, err := s.Snapshot(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	a, f := input("a.txt", "marker new")
	p, err := s.Begin(ctx, root, rev)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Put(ctx, a, f); err != nil {
		t.Fatal(err)
	}
	if err = p.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	assertHits := func(v model.Snapshot, query model.Query, term string, n int) {
		t.Helper()
		got, err := v.Search(ctx, model.SearchRequest{Query: query, Text: term})
		if err != nil || len(got.Hits) != n {
			t.Fatalf("search %q: %d hits, %v", term, len(got.Hits), err)
		}
	}
	v, err := s.Snapshot(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	assertHits(v, q, "old", 1)
	assertHits(v, q, "new", 0)
	v.Close()
	next := publish(t, s, root, rev, "marker new")
	assertHits(snap, q, "old", 1)
	assertHits(snap, q, "new", 0)
	q.Revision = next
	v, err = s.Snapshot(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	assertHits(v, q, "old", 0)
	assertHits(v, q, "new", 1)
	v.Close()
	if _, err = s.writeDB.Exec("INSERT INTO current_fts(current_fts, rank) VALUES('integrity-check',1)"); err != nil {
		t.Fatal(err)
	}
}
