package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/overview"
)

// Compare incremental state to a clean database and also to the independent
// full resolver, so both paths cannot hide the same stale edge or missing miss.
func TestDifferentialPublication(t *testing.T) {
	e, root := fixture(t)
	if err := os.Mkdir(filepath.Join(root, "pkg"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, root, "go.mod", "module app\n")
	write(t, root, "main.go", "package main\nimport \"app/pkg\"\nfunc main(){pkg.F()}\n")
	write(t, root, "index.ts", "import './other.ts'; function start(){ start() }")
	write(t, root, "a.txt", "marker unchanged")
	write(t, root, "b.txt", "marker marker temporary")
	r := model.ScanRequest{Root: root}
	q := model.Query{Root: root}
	for _, step := range []struct{ path, text string }{
		{"", ""}, {"pkg/a.go", "package pkg\nfunc F(){}"}, {"other.ts", "export function F() {}"},
		{"pkg/b.go", "package pkg\nfunc F(){}"}, {"pkg/a.go", "package pkg\nfunc G(){}"},
		{"pkg/go.mod", "module nested\n"}, {"pkg/go.mod", ""}, {"pkg/b.go", ""},
		{"other.ts", ""}, {"b.txt", "marker replaced"}, {"b.txt", ""}, {"main.go", "package main\nfunc hello(){}"},
		{"Cargo.toml", "[package]\nname='foo'\n[[bin]]\npath='run.rs'\n"}, {"run.rs", "fn main() {}"}, {"Cargo.toml", ""},
	} {
		if step.path != "" {
			if step.text == "" {
				if err := os.Remove(filepath.Join(root, step.path)); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, root, step.path, step.text)
			}
		}
		got := scanOK(t, e, r)
		clean, err := New(Options{Root: root, Index: filepath.Join(t.TempDir(), "new.db")})
		if err != nil {
			t.Fatal(err)
		}
		want := scanOK(t, clean, r)
		if got.Revision != want.Revision {
			t.Fatalf("%s: revision mismatch", step.path)
		}
		a, err := e.Export(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, err := clean.Export(ctx)
		if err != nil || !bytes.Equal(a, b) {
			t.Fatalf("%s: exports differ %v", step.path, err)
		}
		facts, err := e.Facts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		full, err := extract.NewResolver().Resolve(ctx, facts)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := e.store.Export(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(saved.Resolution.Edges, full.Edges) {
			t.Fatalf("%s: incorrect edges\n%+v\n%+v", step.path, saved.Resolution.Edges, full.Edges)
		}
		if len(full.Dependencies) != len(saved.Resolution.Dependencies) {
			t.Fatal("lost dependencies")
		}
		for i, d := range full.Dependencies {
			if d.Matches == nil {
				d.Matches = []model.ID{}
			}
			if !reflect.DeepEqual(saved.Resolution.Dependencies[i], d) {
				t.Fatalf("%s dependency %d differs", step.path, i)
			}
		}
		ov, err := e.Overview(ctx, model.OverviewRequest{Query: q})
		expected := overview.Build(facts)
		if err != nil || !reflect.DeepEqual(ov.Components, expected.Components) || !reflect.DeepEqual(ov.EntryPoints, expected.EntryPoints) {
			t.Fatalf("%s: stale overview %v", step.path, err)
		}
		for _, term := range []string{"marker", "temporary", "replaced", "pkg/a.go", "main"} {
			req := model.SearchRequest{Query: q, Text: term}
			hits, err := e.Search(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			ref, err := clean.Search(ctx, req)
			if err != nil || !reflect.DeepEqual(hits, ref) {
				t.Fatalf("%s %q search differs: %v", step.path, term, err)
			}
		}
		if err := clean.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
