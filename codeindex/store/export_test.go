package store

import (
	"context"
	"github.com/sirmick/wash/codeindex/model"
	"reflect"
	"testing"
)

func TestExport(t *testing.T) {
	s, root := fixture(t)
	_, err := s.Export(ctx, model.Query{Root: root.AbsolutePath})
	code(t, err, model.NotIndexed)
	p, err := s.Begin(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Abort(ctx)
	in, f := input("a.txt", "original")
	if err = p.Put(ctx, in, f); err != nil {
		t.Fatal(err)
	}
	deps := []model.LookupDependency{{Reference: "missing-ref", Scope: "scope", Name: "negative", ScopeVersion: "v1", Matches: []model.ID{}}}
	rev, err := p.Commit(ctx, manifest(f), model.ResolutionResult{Dependencies: deps})
	if err != nil {
		t.Fatal(err)
	}
	q := model.Query{Root: root.AbsolutePath, Revision: rev}
	before, err := s.Export(ctx, q)
	if err != nil || !reflect.DeepEqual(before.Resolution.Dependencies, deps) || before.Files[0].File.Content != in.File.Content {
		t.Fatal(before, err)
	}
	if err = s.GC(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := s.Export(ctx, q)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("GC changed export", err)
	}
	// Hold the same transaction used by Export across a real publication.
	snap, err := s.Snapshot(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	publish(t, s, root, rev, "replacement")
	held, err := snap.(*snapshot).export(ctx)
	if err != nil || !reflect.DeepEqual(before, held) {
		t.Fatal("export mixed revisions", err)
	}
	zero, err := s.Export(ctx, q)
	code(t, err, model.StaleRevision)
	if !reflect.DeepEqual(zero, Export{}) {
		t.Fatal("partial stale export")
	}
	_, err = s.Export(ctx, model.Query{Root: t.TempDir()})
	code(t, err, model.InvalidArgument)
	c, cancel := context.WithCancel(ctx)
	cancel()
	zero, err = s.Export(c, model.Query{Root: root.AbsolutePath})
	code(t, err, model.Canceled)
	if !reflect.DeepEqual(zero, Export{}) {
		t.Fatal("partial canceled export")
	}
}
