package extract

import (
	"bytes"
	"context"
	"github.com/sirmick/wash/codeindex/model"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRedoubtDefinitions(t *testing.T) {
	root := os.Getenv("CODEINDEX_CORPUS")
	if root == "" {
		t.Skip("set CODEINDEX_CORPUS for pinned corpus measurement")
	}
	root = filepath.Join(root, "redoubt")
	raw, e := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if e != nil {
		t.Fatal(e)
	}
	type counts struct{ Files, Bytes, Definitions, ParseErrors, Failures int }
	stats := map[string]*counts{".ex": {}, ".exs": {}, ".erl": {}}
	for _, p := range bytes.Split(raw, []byte{0}) {
		c := stats[filepath.Ext(string(p))]
		if c == nil {
			continue
		}
		b, e := os.ReadFile(filepath.Join(root, string(p)))
		if e != nil {
			t.Fatal(e)
		}
		c.Files++
		c.Bytes += len(b)
		f, e := New().Extract(context.Background(), model.FileInput{File: model.FileRecord{Path: model.Path(p)}, Content: b})
		if e != nil {
			c.Failures++
			t.Errorf("operational failure %s: %v", p, e)
			continue
		}
		c.Definitions += len(f.Definitions)
		for _, d := range f.Diagnostics {
			if d.Code == "parse_error" {
				c.ParseErrors++
			}
		}
	}
	for _, ext := range []string{".ex", ".exs", ".erl"} {
		t.Logf("%s %+v", ext, *stats[ext])
	}
}

// TestPinnedLinks reads immutable Git objects, never the owner's working files.
func TestPinnedLinks(t *testing.T) {
	if os.Getenv("CODEINDEX_LINK_CORPUS") != "1" {
		t.Skip("set CODEINDEX_LINK_CORPUS=1 for pinned Wash/Vite links")
	}
	for _, repo := range []struct{ name, root, pin string }{
		{"wash", "/home/mcloonan/wash", "a9c2fd4ddf08a39b4406f38f59d0da512c952ebc"},
		{"vite", "/tmp/wash-qa-vite", "9bf54fbb0d5b51cafc6032c589d466df2a3f1021"},
	} {
		t.Run(repo.name, func(t *testing.T) {
			raw, err := exec.Command("git", "-C", repo.root, "ls-tree", "-r", "-z", repo.pin).Output()
			if err != nil {
				t.Fatal(err)
			}
			var files []model.FileFacts
			failures, parseErrors := 0, 0
			for _, entry := range bytes.Split(raw, []byte{0}) {
				parts := bytes.SplitN(entry, []byte{'\t'}, 2)
				if len(parts) != 2 {
					continue
				}
				p := string(parts[1])
				ext := filepath.Ext(p)
				if ext != ".go" && ext != ".js" && ext != ".ts" && ext != ".tsx" && ext != ".jsx" && filepath.Base(p) != "go.mod" {
					continue
				}
				fields := bytes.Fields(parts[0])
				if len(fields) != 3 || string(fields[0]) == "120000" {
					continue
				}
				source, err := exec.Command("git", "-C", repo.root, "cat-file", "blob", string(fields[2])).Output()
				if err != nil {
					t.Fatal(err)
				}
				f, err := New().Extract(context.Background(), model.FileInput{File: model.FileRecord{Path: model.Path(p)}, Content: source})
				if err != nil {
					failures++
					t.Logf("failure %s: %v", p, err)
					continue
				}
				if len(f.Diagnostics) > 0 {
					parseErrors++
				}
				files = append(files, f)
			}
			result, err := NewResolver().Resolve(context.Background(), files)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("pin=%s files=%d failures=%d files_with_diagnostics=%d call_candidates=%d import_candidates=%d import_confirmed=%d imports_external=%d calls_unresolved=%d imports_unresolved=%d", repo.pin, len(files), failures, parseErrors, countLinks(result, model.Calls, model.Candidate), countLinks(result, model.Imports, model.Candidate), countLinks(result, model.Imports, model.Confirmed), countLinks(result, model.Imports, model.External), countLinks(result, model.Calls, model.Unresolved), countLinks(result, model.Imports, model.Unresolved))
			if countLinks(result, model.Calls, model.Candidate) == 0 {
				t.Error("no useful call candidates")
			}
			if countLinks(result, model.Calls, model.Confirmed) != 0 {
				t.Error("confirmed calls")
			}
			if failures > 0 {
				t.Errorf("%d extraction failures", failures)
			}
		})
	}
}
