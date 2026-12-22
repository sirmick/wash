package overview

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"os"
	"path/filepath"
	"testing"
)

func facts(t *testing.T, p, s string) model.FileFacts {
	t.Helper()
	f, e := extract.New().Extract(context.Background(), model.FileInput{File: model.FileRecord{Path: model.Path(p)}, Content: []byte(s)})
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func TestDeclarations(t *testing.T) {
	fs := []model.FileFacts{facts(t, "pyproject.toml", "[project.scripts]\nflask = \"flask.cli:main\"\n"), facts(t, "Cargo.toml", "[workspace]\n[[bin]]\nname = \"rg\"\npath = \"src/main.rs\"\n"), facts(t, "package.json", `{"name":"vite","bin":{"vite":"bin/vite.js"}}`), facts(t, "CMakeLists.txt", "add_library(fmt a.cc)\nadd_executable(curl tool_main.c)\n"), facts(t, "cmd/wash/main.go", "package main\nfunc main(){ name := filepath.Base(os.Args[0]); switch name { case \"wash\": println(name) } }"), facts(t, "kernel/main.rs", "#![no_main]\nfn _start() {}")}
	o := Build(fs)
	kinds := map[string]bool{}
	for _, c := range o.Components {
		kinds[c.Kind] = true
		if len(c.Evidence) == 0 {
			t.Fatal("no evidence")
		}
	}
	for _, k := range []string{"python-console-script", "rust-bin", "rust-workspace", "npm-bin", "add_library", "add_executable", "argv0-dispatch", "rust-no-main"} {
		if !kinds[k] {
			t.Error("missing", k)
		}
	}
	a, _ := json.Marshal(o)
	for i, j := 0, len(fs)-1; i < j; i, j = i+1, j-1 {
		fs[i], fs[j] = fs[j], fs[i]
	}
	b, _ := json.Marshal(Build(fs))
	if string(a) != string(b) {
		t.Fatal("order dependence")
	}
	if len(o.EntryPoints) != 2 {
		t.Fatalf("entries: %+v", o.EntryPoints)
	}
}
func TestPinnedCorpus(t *testing.T) {
	root := os.Getenv("CODEINDEX_CORPUS")
	if root == "" {
		t.Skip("set CODEINDEX_CORPUS to prepared pinned corpus")
	}
	for _, tc := range []struct {
		repo  string
		paths []string
	}{{"wash", []string{"cmd/wash/main.go", "go.mod"}}, {"redoubt", []string{"Cargo.toml", "kernel/src/main.rs", "libs/wire/elixir/lib/wire.ex", "tools/testbench/src/userland.exs"}}, {"flask", []string{"pyproject.toml", "src/flask/cli.py"}}, {"ripgrep", []string{"Cargo.toml", "crates/core/main.rs"}}, {"curl", []string{"CMakeLists.txt", "src/CMakeLists.txt", "lib/CMakeLists.txt", "src/tool_main.c", "lib/easy.c"}}, {"fmt", []string{"CMakeLists.txt", "include/fmt/format.h"}}, {"vite", []string{"packages/vite/package.json", "packages/vite/src/node/cli.ts"}}, {"prometheus", []string{"cmd/prometheus/main.go", "go.mod"}}} {
		t.Run(tc.repo, func(t *testing.T) {
			var fs []model.FileFacts
			for _, p := range tc.paths {
				b, e := os.ReadFile(filepath.Join(root, tc.repo, p))
				if e != nil {
					t.Fatal(e)
				}
				f := facts(t, p, string(b))
				fs = append(fs, f)
				t.Logf("%s bytes=%d defs=%d refs=%d diagnostics=%d", p, len(b), len(f.Definitions), len(f.References), len(f.Diagnostics))
			}
			o := Build(fs)
			t.Logf("components=%+v entrypoints=%d", componentNames(o), len(o.EntryPoints))
		})
	}
}
func componentNames(o model.OverviewResult) []string {
	var names []string
	for _, c := range o.Components {
		names = append(names, c.Kind+":"+c.Name)
	}
	return names
}
