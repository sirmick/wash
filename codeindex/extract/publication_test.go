package extract_test

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/store"
)

// Exercise the public storage boundary: extraction-only tests cannot establish
// that a fact set is canonical enough to publish.
func TestCanonicalPublication(t *testing.T) {
	ctx := context.Background()
	sources := []struct{ path, text string }{
		{"go.mod", "module example.test/app\n"},
		{"lib/lib.go", "package lib\nfunc Exported() {}\n"},
		{"main.go", "package main\nimport \"example.test/app/lib\"\nfunc Main() { lib.Exported(); missing() }\n"},
		{"dep.js", "export function target() {}\n"},
		{"main.js", "import { target } from './dep.js'; function local() {} local(); missing();\n"},
		{"main.ts", "import { target } from './dep.js'; function local(): void {} local(); missing();\n"},
	}
	var baseline []model.FileFacts
	var resolution model.ResolutionResult
	var revision model.Revision
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "forward", true: "reverse"}[reverse], func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "index.db"), store.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			root := model.Root{ID: "publication", AbsolutePath: t.TempDir()}
			p, err := s.Begin(ctx, root, "")
			if err != nil {
				t.Fatal(err)
			}
			defer p.Abort(ctx)
			var facts []model.FileFacts
			manifest := model.Manifest{}
			for n := range sources {
				i := n
				if reverse {
					i = len(sources) - 1 - n
				}
				src := sources[i]
				in := model.FileInput{File: model.FileRecord{Path: model.Path(src.path), Kind: model.Regular, Source: model.WorkingTree}, Content: []byte(src.text)}
				f, err := extract.New().Extract(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				if len(f.Diagnostics) > 0 {
					t.Fatalf("%s diagnostics: %+v", src.path, f.Diagnostics)
				}
				in.File, in.Versions = f.File, f.Versions
				// Put must run before local assertions so the unfixed regression exposes
				// the production invalid_argument error at the actual publication boundary.
				if err := p.Put(ctx, in, f); err != nil {
					t.Fatalf("Put(%s): %v", src.path, err)
				}
				checkCanonical(t, f)
				facts = append(facts, f)
				manifest.Versions = f.Versions
				manifest.Files = append(manifest.Files, model.ManifestFile{Path: f.File.Path, Content: f.File.Content, Kind: f.File.Kind, Source: f.File.Source, Language: f.File.Language, Disposition: f.File.Disposition, Reason: f.File.Reason, ExclusionReason: f.File.ExclusionReason})
			}
			r, err := extract.NewResolver().Resolve(ctx, facts)
			if err != nil {
				t.Fatal(err)
			}
			checkResolutionLinks(t, facts, r)
			rev, err := p.Commit(ctx, manifest, r)
			if err != nil {
				t.Fatal(err)
			}
			q := model.Query{Root: root.AbsolutePath, Revision: rev}
			read, err := s.Facts(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			sort.Slice(facts, func(i, j int) bool { return facts[i].File.Path < facts[j].File.Path })
			sort.Slice(read, func(i, j int) bool { return read[i].File.Path < read[j].File.Path })
			if !reflect.DeepEqual(facts, read) {
				t.Fatal("stored facts changed")
			}
			rerun, err := extract.NewResolver().Resolve(ctx, read)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r, rerun) {
				t.Fatal("resolution changed after storage")
			}
			snap, err := s.Snapshot(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			defer snap.Close()
			// Read persisted edges through the public query API, including candidates
			// and misses. Each source must return exactly its freshly resolved edges.
			for _, f := range facts {
				ids := []model.ID{f.File.ID}
				for _, d := range f.Definitions {
					ids = append(ids, d.ID)
				}
				for _, id := range ids {
					got, err := snap.Related(ctx, model.RelatedRequest{Query: q, ID: id, IncludeCandidates: true})
					if err != nil {
						t.Fatal(err)
					}
					var want []model.Edge
					for _, e := range r.Edges {
						if e.From == id {
							want = append(want, e)
						}
					}
					if len(got.Edges) != len(want) {
						t.Fatalf("persisted edges for %s: got %d want %d", id, len(got.Edges), len(want))
					}
					if f.File.Path == "main.go" && id != f.File.ID {
						found := false
						for _, node := range got.Nodes {
							if node.Name == "Exported" && node.Package == "lib" && node.Path == "lib/lib.go" {
								found = true
							}
						}
						if !found {
							t.Fatalf("missing qualified Go callee: %+v", got.Nodes)
						}
					}
					for i := range want {
						if !reflect.DeepEqual(got.Edges[i], want[i]) {
							t.Fatal("persisted edge changed")
						}
					}
				}
			}
			if reverse {
				if !reflect.DeepEqual(baseline, facts) || !reflect.DeepEqual(resolution, r) || revision != rev {
					t.Fatal("input ordering changed facts, resolution, or revision")
				}
			} else {
				baseline, resolution, revision = facts, r, rev
			}
		})
	}
}

func checkCanonical(t *testing.T, f model.FileFacts) {
	t.Helper()
	seen := map[model.ID]bool{}
	check := func(id, want model.ID) {
		t.Helper()
		if id != want || seen[id] {
			t.Fatalf("noncanonical/duplicate ID %s (want %s)", id, want)
		}
		seen[id] = true
	}
	check(f.File.ID, model.FileID(f.File.Path))
	scopes := map[model.ID]bool{}
	for _, s := range f.Scopes {
		check(s.ID, model.ScopeID(f.File.Path, f.File.Content, f.Versions.Extractor, s.Kind, s.Name, s.Range))
		scopes[s.ID] = true
	}
	link := func(id model.ID) {
		t.Helper()
		if !scopes[id] {
			t.Fatalf("dangling scope %s", id)
		}
	}
	for _, s := range f.Scopes {
		if s.Parent != "" {
			link(s.Parent)
		}
	}
	for _, d := range f.Definitions {
		check(d.ID, model.DefinitionID(f.File.Path, f.File.Content, f.Versions.Extractor, d.Name, d.Kind, d.Range))
		link(d.Scope)
	}
	for _, r := range f.References {
		check(r.ID, model.ReferenceID(f.File.Path, f.File.Content, f.Versions.Extractor, string(r.Kind), r.WrittenTarget, r.Range))
		link(r.Scope)
	}
	for _, c := range f.Chunks {
		check(c.ID, model.ChunkID(f.File.Path, f.File.Content, f.Versions.Extractor, c.Range))
	}
}

func checkResolutionLinks(t *testing.T, fs []model.FileFacts, r model.ResolutionResult) {
	t.Helper()
	ids := map[model.ID]bool{}
	scopes := map[model.ID]bool{}
	refs := map[model.ID]model.Reference{}
	for _, f := range fs {
		ids[f.File.ID] = true
		for _, d := range f.Definitions {
			ids[d.ID] = true
		}
		for _, s := range f.Scopes {
			ids[s.ID] = true
			scopes[s.ID] = true
		}
		for _, ref := range f.References {
			ids[ref.ID] = true
			refs[ref.ID] = ref
		}
	}
	require := func(id model.ID) {
		t.Helper()
		if !ids[id] {
			t.Fatalf("dangling resolution ID %s", id)
		}
	}
	misses, positive := 0, 0
	if len(r.Dependencies) != len(refs) {
		t.Fatal("missing reference dependencies")
	}
	for _, d := range r.Dependencies {
		require(d.Reference)
		if !scopes[d.Scope] || d.Scope != refs[d.Reference].Scope {
			t.Fatal("dependency has stale scope")
		}
		if len(d.Matches) == 0 {
			misses++
		} else {
			positive++
		}
		for _, id := range d.Matches {
			require(id)
		}
	}
	if misses == 0 || positive == 0 {
		t.Fatal("fixture must cover positive and negative lookups")
	}
	seen := map[model.ID]bool{}
	goCall, jsImport := false, false
	for _, e := range r.Edges {
		if e.ID != model.EdgeID(e.From, e.To, e.ExternalTarget, e.Kind, e.State, e.Provenance) || seen[e.ID] {
			t.Fatal("noncanonical/duplicate edge")
		}
		seen[e.ID] = true
		require(e.From)
		if e.To != "" {
			require(e.To)
		}
		for _, id := range e.Provenance.Evidence {
			require(id)
			ref := refs[id]
			if ref.WrittenTarget == "lib.Exported" && e.Kind == model.Calls && e.State == model.Candidate {
				goCall = true
			}
		}
		if e.To == model.FileID("dep.js") && e.Kind == model.Imports && e.State == model.Confirmed {
			jsImport = true
		}
	}
	if !goCall || !jsImport {
		t.Fatalf("link metadata lost: Go call=%v JS import=%v", goCall, jsImport)
	}
}
