package overview

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	lockBytes, err := os.ReadFile("../../design/code-index/qa/corpus.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	var lock struct{ Projects []struct{ ID, Commit string } }
	if err = json.Unmarshal(lockBytes, &lock); err != nil {
		t.Fatal(err)
	}
	pins := map[string]string{}
	for _, p := range lock.Projects {
		pins[p.ID] = p.Commit
	}
	for _, tc := range []struct {
		repo  string
		paths []string
	}{{"wash", []string{"cmd/wash/main.go", "examples/go-about/main.go", "e2e/fixtures/acp-fake/main.go", "go.mod"}}, {"redoubt", []string{"Cargo.toml", "kernel/src/main.rs", "libs/wire/elixir/lib/wire.ex", "tools/testbench/src/userland.exs"}}, {"flask", []string{"pyproject.toml", "src/flask/cli.py"}}, {"ripgrep", []string{"Cargo.toml", "crates/core/main.rs"}}, {"curl", []string{"CMakeLists.txt", "src/CMakeLists.txt", "lib/CMakeLists.txt", "src/tool_main.c", "lib/easy.c"}}, {"fmt", []string{"CMakeLists.txt", "include/fmt/format.h"}}, {"vite", []string{"packages/vite/package.json", "packages/vite/src/node/cli.ts"}}, {"prometheus", []string{"cmd/prometheus/main.go", "go.mod"}}} {
		t.Run(tc.repo, func(t *testing.T) {
			head, err := exec.Command("git", "-C", filepath.Join(root, tc.repo), "rev-parse", "HEAD").Output()
			if err != nil || strings.TrimSpace(string(head)) != pins[tc.repo] {
				t.Fatalf("corpus pin mismatch: %s %s %v", tc.repo, head, err)
			}
			status, err := exec.Command("git", "-C", filepath.Join(root, tc.repo), "status", "--porcelain", "--untracked-files=no").Output()
			if err != nil || len(status) != 0 {
				t.Fatalf("corpus dirty: %s %s %v", tc.repo, status, err)
			}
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
			expected := map[string]int{"wash": 3, "redoubt": 0, "flask": 0, "ripgrep": 1, "curl": 1, "fmt": 0, "vite": 0, "prometheus": 1}
			if len(o.EntryPoints) != expected[tc.repo] {
				t.Fatalf("%s entrypoint count=%d want=%d", tc.repo, len(o.EntryPoints), expected[tc.repo])
			}
			expectedPath := map[string]model.Path{"wash": "cmd/wash/main.go", "ripgrep": "crates/core/main.rs", "curl": "src/tool_main.c", "prometheus": "cmd/prometheus/main.go"}
			for _, entry := range o.EntryPoints {
				found := false
				var entryPath model.Path
				var fileID model.ID
				for _, f := range fs {
					for _, d := range f.Definitions {
						if entry.Definition == d.ID {
							found = true
							entryPath = f.File.Path
							fileID = f.File.ID
							if d.Name != "main" || (tc.repo != "wash" && f.File.Path != expectedPath[tc.repo]) {
								t.Fatalf("wrong entrypoint %s %s", f.File.Path, d.Name)
							}
						}
					}
				}
				if !found {
					t.Fatal("entrypoint has no definition")
				}
				if tc.repo == "wash" && entryPath == "cmd/wash/main.go" && !strings.Contains(entry.Condition, "//go:build multicall") {
					t.Fatalf("lost Wash build constraint: %+v", entry)
				}
				if tc.repo == "wash" {
					roles := map[model.Path]string{"cmd/wash/main.go": "unknown", "examples/go-about/main.go": "example", "e2e/fixtures/acp-fake/main.go": "test-helper"}
					role, ok := roles[entryPath]
					if !ok || !strings.Contains(entry.Condition, "role="+role) {
						t.Fatalf("wrong Wash role: %s %+v", entryPath, entry)
					}
					if role != "unknown" && !strings.Contains(entry.Provenance.Method, "path-role-heuristic") {
						t.Fatalf("missing Wash heuristic provenance: %+v", entry)
					}
					hasFile := false
					for _, id := range entry.Provenance.Evidence {
						if id == fileID {
							hasFile = true
						}
					}
					if !hasFile {
						t.Fatal("missing file/path evidence")
					}
					t.Logf("entry=%s kind=%s condition=%q method=%s", entryPath, entry.Kind, entry.Condition, entry.Provenance.Method)
				}
			}
			wanted := map[string][]string{"wash": {"argv0-dispatch:cmd/wash/main.go"}, "redoubt": {"rust-no-main:kernel/src/main.rs", "rust-workspace:."}, "flask": {"python-console-script:flask -> flask.cli:main"}, "ripgrep": {"rust-bin:rg -> crates/core/main.rs"}, "curl": {"add_executable:${EXE_NAME}", "add_library:${LIB_STATIC}"}, "fmt": {"add_library:fmt"}, "vite": {"npm-bin:vite -> bin/vite.js"}, "prometheus": {"go-module:github.com/prometheus/prometheus"}}
			names := strings.Join(componentNames(o), "\n")
			for _, want := range wanted[tc.repo] {
				if !strings.Contains(names, want) {
					t.Fatalf("missing %s in %s", want, names)
				}
			}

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
