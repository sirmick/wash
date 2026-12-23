package extract

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"testing"
)

func resolveFixtures(t *testing.T, sources map[string]string) ([]model.FileFacts, model.ResolutionResult) {
	t.Helper()
	var files []model.FileFacts
	for p, s := range sources {
		files = append(files, fixture(t, p, s))
	}
	out, err := NewResolver().Resolve(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	return files, out
}
func countLinks(r model.ResolutionResult, k model.EdgeKind, s model.EdgeState) int {
	n := 0
	for _, e := range r.Edges {
		if e.Kind == k && e.State == s {
			n++
		}
	}
	return n
}
func TestModuleLinksAndRecomputation(t *testing.T) {
	src := map[string]string{"go.mod": "module example.test/m\n", "a.go": `package main
import renamed "example.test/m/pkg"
import "fmt"
func caller(){renamed.Run();fmt.Println()}
`, "pkg/a.go": "package different\nfunc Run() {}", "pkg/b.go": "//go:build other\n\npackage different\nfunc Run() {}", "nested/go.mod": "module example.test/m/nested\n", "nested/pkg/a.go": "package different\nfunc Run() {}"}
	files, r := resolveFixtures(t, src)
	if countLinks(r, model.Imports, model.Candidate) != 2 || countLinks(r, model.Calls, model.Candidate) != 2 || countLinks(r, model.Imports, model.External) != 1 {
		t.Fatalf("unexpected links %+v", r.Edges)
	}
	for i, j := 0, len(files)-1; i < j; i, j = i+1, j-1 {
		files[i], files[j] = files[j], files[i]
	}
	reverse, _ := NewResolver().Resolve(context.Background(), files)
	a, _ := json.Marshal(r)
	b, _ := json.Marshal(reverse)
	if string(a) != string(b) {
		t.Fatal("order dependence")
	}
	delete(src, "pkg/a.go")
	delete(src, "pkg/b.go")
	_, missing := resolveFixtures(t, src)
	if countLinks(missing, model.Calls, model.Candidate) != 0 {
		t.Fatal("stale targets")
	}
	src["pkg/new.go"] = "package different\nfunc Run() {}"
	newFiles, added := resolveFixtures(t, src)
	again, _ := NewResolver().Resolve(context.Background(), newFiles)
	a, _ = json.Marshal(added)
	b, _ = json.Marshal(again)
	if string(a) != string(b) || countLinks(added, model.Calls, model.Candidate) != 1 {
		t.Fatal("recompute")
	}
}
func TestNestedBoundaryAndPackageName(t *testing.T) {
	_, r := resolveFixtures(t, map[string]string{"go.mod": "module m\n", "a.go": "package p\nimport \"m/sub\"\nfunc f(){actual.Run()}", "sub/a.go": "package actual\nfunc Run(){}"})
	if countLinks(r, model.Calls, model.Candidate) != 1 {
		t.Fatal("package name not derived")
	}
	_, r = resolveFixtures(t, map[string]string{"go.mod": "module m\n", "a.go": "package p\nimport \"m/sub\"\nfunc f(){actual.Run()}", "sub/go.mod": "module m/sub\n", "sub/a.go": "package actual\nfunc Run(){}"})
	if countLinks(r, model.Calls, model.Candidate) != 0 || countLinks(r, model.Imports, model.Candidate) != 0 {
		t.Fatal("crossed nested module")
	}
}
func TestExactJSImport(t *testing.T) {
	_, r := resolveFixtures(t, map[string]string{"src/a.ts": `import './b.ts'; import './b'; import '../other/b.ts'; import '../../escape.ts'; import 'alias/b.ts'; export * from './b.ts'; import('./b.ts');`, "src/b.ts": "export const b=1", "other/b.ts": "export const b=2"})
	if countLinks(r, model.Imports, model.Confirmed) != 2 {
		t.Fatalf("exact links: %+v", r.Edges)
	}
}
func TestCallBindings(t *testing.T) {
	for _, tc := range []struct {
		path, src string
		want      int
	}{
		{"init.go", "package p\nfunc init(){}\nfunc helper(){}\nfunc use(){ x:=make([]int,0); x=append(x,1); println(len(x)); otherFile(); helper() }", 1},
		{"a.go", "package p\nfunc target(){}\nfunc a(){target()}\nfunc b(target func()){target()}\nfunc c(){target:=func(){};target()}\nfunc d(){x:=struct{target func()}{};x.target()}", 1},
		{"a.ts", `function target(){} function a(){target()} function b(target:()=>void){target()} function c(){const target=()=>{};target()} function d(){obj.target()}`, 1},
		{"a.js", `function target(){} function a(){ function target(){} target(); } target();`, 2},
		{"a.js", `function target(){} function a(){if(true){var target=()=>{}} target()}`, 0},
		{"a.js", `function target(){} target=other; target()`, 0},
		{"a.js", `function target(){} const a=(target)=>target();`, 0},
		{"a.js", `function target(){} function a(){eval('');target()}`, 0},
	} {
		_, r := resolveFixtures(t, map[string]string{tc.path: tc.src})
		if got := countLinks(r, model.Calls, model.Candidate); got != tc.want {
			t.Errorf("%s: got %d want %d (%s)", tc.path, got, tc.want, tc.src)
		}
		if countLinks(r, model.Calls, model.Confirmed) != 0 {
			t.Fatal("confirmed call")
		}
	}
}
func TestImportedShadow(t *testing.T) {
	_, r := resolveFixtures(t, map[string]string{"go.mod": "module m", "p/p.go": "package p\nfunc Run(){}", "a.go": `package a
import p "m/p"
func a(){p.Run()}
func b(p interface{Run()}){p.Run()}
func c(){p:=struct{Run func()}{};p.Run()}
func d(){f:=func(p interface{Run()}){p.Run()};_ = f}
`})
	if countLinks(r, model.Calls, model.Candidate) != 1 {
		t.Fatalf("shadow %+v", r.Edges)
	}
}

func TestJSImportMissingNewDeleted(t *testing.T) {
	src := map[string]string{"a.ts": `import './dir/b.ts';`, "other/b.ts": "export const b=1"}
	files, missing := resolveFixtures(t, src)
	if countLinks(missing, model.Imports, model.Confirmed) != 0 {
		t.Fatal("basename matched")
	}
	src["dir/b.ts"] = "export const b=2"
	_, fresh := resolveFixtures(t, src)
	reused := append(files, fixture(t, "dir/b.ts", src["dir/b.ts"]))
	incremental, _ := NewResolver().Resolve(context.Background(), reused)
	a, _ := json.Marshal(fresh)
	b, _ := json.Marshal(incremental)
	if string(a) != string(b) || countLinks(fresh, model.Imports, model.Confirmed) != 1 {
		t.Fatal("clean/reused mismatch")
	}
	deleted, _ := NewResolver().Resolve(context.Background(), files)
	a, _ = json.Marshal(missing)
	b, _ = json.Marshal(deleted)
	if string(a) != string(b) {
		t.Fatal("deleted target survived")
	}
}
func TestNestedModuleOwnImports(t *testing.T) {
	_, r := resolveFixtures(t, map[string]string{"go.mod": "module outer", "sub/go.mod": "module inner", "sub/a.go": "package a\nimport \"inner/p\"\nfunc a(){p.Run()}", "sub/p/p.go": "package p\nfunc Run(){}", "p/p.go": "package p\nfunc Run(){}"})
	if countLinks(r, model.Imports, model.Candidate) != 1 || countLinks(r, model.Calls, model.Candidate) != 1 {
		t.Fatal("nearest module failed")
	}
}
