package scan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sirmick/wash/codeindex/model"
)

func TestGitIgnoreNestedTrackedAndRawPaths(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = root
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("git: %v %s", e, b)
		}
	}
	git("init", "-q")
	write := func(path, text string) {
		t.Helper()
		p := filepath.Join(root, path)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("tracked.log", "tracked")
	git("add", "tracked.log")
	write(".gitignore", "build/\n*.log\n!keep.log\n.wash/\n")
	write("build/large.bin", "ignored")
	write(".wash/local/data", "ignored")
	write("keep.log", "included")
	write("drop.log", "ignored")
	write("nested/.gitignore", "!local.log\nsecret.txt\n")
	write("nested/local.log", "included")
	write("nested/secret.txt", "ignored")
	write("nested/line\nname.go", "package sample")
	write("nested/\xff.go", "package sample")
	write(".git/info/exclude", "local-only.txt\n")
	write("local-only.txt", "ignored")
	for _, rootPath := range []string{root, filepath.Join(root, "nested")} {
		got := map[string]bool{}
		inv, e := New(Options{}).Scan(context.Background(), model.ScanRequest{Root: rootPath}, func(in model.FileInput) error { got[string(in.File.Path)] = true; return nil })
		if e != nil || !inv.Complete {
			t.Fatal(e)
		}
		for _, path := range []string{"build/large.bin", ".wash/local/data", "drop.log", "local-only.txt", "nested/secret.txt", "secret.txt"} {
			if got[path] {
				t.Fatalf("included ignored %q", path)
			}
		}
		prefix := "nested/"
		if rootPath != root {
			prefix = ""
		} else {
			for _, path := range []string{"tracked.log", "keep.log"} {
				if !got[path] {
					t.Fatalf("missing %s", path)
				}
			}
		}
		for _, path := range []string{"local.log", "line\nname.go", "\xff.go"} {
			if !got[prefix+path] {
				t.Fatalf("missing %q: %v", prefix+path, got)
			}
		}
	}
}

func TestNonRepositoryIgnoreAndRuleChanges(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{".gitignore": "*.tmp\n", "a.go": "package a", "data.tmp": "ignored"} {
		if e := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for n := 0; n < 2; n++ {
		got := map[string]bool{}
		_, e := New(Options{}).Scan(context.Background(), model.ScanRequest{Root: root}, func(in model.FileInput) error { got[string(in.File.Path)] = true; return nil })
		if e != nil {
			t.Fatal(e)
		}
		if got["data.tmp"] != (n == 1) {
			t.Fatalf("rules not applied: %v", got)
		}
		if e := os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
}
