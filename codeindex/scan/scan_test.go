package scan

import (
	"context"
	"errors"
	"github.com/sirmick/wash/codeindex/model"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInventoryReuseVerifyAndExclusions(t *testing.T) {
	root := t.TempDir()
	for p, text := range map[string]string{"a.go": "package a", "node_modules/a.js": "root", "fixtures/node_modules/a.js": "fixture", "generated.go": "// generated", "lang.ex": "defmodule A"} {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0755)
		if e := os.WriteFile(full, []byte(text), 0644); e != nil {
			t.Fatal(e)
		}
	}
	os.Symlink("a.go", filepath.Join(root, "link"))
	req := model.ScanRequest{Root: root, Exclusions: []string{"node_modules/"}}
	inputs := []model.FileInput{}
	inv, e := New(Options{}).Scan(context.Background(), req, func(in model.FileInput) error { inputs = append(inputs, in); return nil })
	if e != nil || !inv.Complete || len(inv.Files) != 6 {
		t.Fatalf("inventory %v %+v", e, inv)
	}
	for _, f := range inv.Files {
		if f.Path == "node_modules/a.js" && f.Disposition != model.DispositionSkipped {
			t.Fatal("root exclusion ignored")
		}
		if f.Path == "fixtures/node_modules/a.js" && f.Disposition == model.DispositionSkipped {
			t.Fatal("nested fixture excluded")
		}
	}
	// Allow the conservative racy window to pass, then revalidate once to clear persistent suspicion.
	time.Sleep(1100 * time.Millisecond)
	inv, e = New(Options{Previous: inv.Files}).Scan(context.Background(), req, func(model.FileInput) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	reads := 0
	_, e = New(Options{Previous: inv.Files}).Scan(context.Background(), req, func(in model.FileInput) error {
		if in.Content != nil {
			reads++
		}
		return nil
	})
	if e != nil || reads != 0 {
		t.Fatalf("unchanged reads=%d err=%v", reads, e)
	}
	old, _ := os.Stat(filepath.Join(root, "a.go"))
	os.WriteFile(filepath.Join(root, "a.go"), []byte("package b"), 0644)
	os.Chtimes(filepath.Join(root, "a.go"), old.ModTime(), old.ModTime())
	var changed model.FileInput
	_, e = New(Options{Previous: inv.Files}).Scan(context.Background(), req, func(in model.FileInput) error {
		if in.File.Path == "a.go" {
			changed = in
		}
		return nil
	})
	if e != nil || string(changed.Content) != "package b" {
		t.Fatalf("same-size change lost: %v", e)
	}
	req.Verify = true
	reads = 0
	_, e = New(Options{Previous: inv.Files}).Scan(context.Background(), req, func(in model.FileInput) error {
		if in.Content != nil {
			reads++
		}
		return nil
	})
	if e != nil || reads != 4 {
		t.Fatalf("verify reads %d %v", reads, e)
	}
}
func TestAbortAndPatterns(t *testing.T) {
	os.WriteFile(filepath.Join(t.TempDir(), "unused"), nil, 0644)
	for _, p := range []string{"/abs", "a/../b", "["} {
		_, e := New(Options{}).Scan(context.Background(), model.ScanRequest{Root: t.TempDir(), Exclusions: []string{p}}, func(model.FileInput) error { return nil })
		if e == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0644)
	inv, e := New(Options{}).Scan(context.Background(), model.ScanRequest{Root: root}, func(model.FileInput) error { return context.Canceled })
	if e == nil || inv.Complete {
		t.Fatal("partial scan complete")
	}
	for _, tc := range []struct {
		p, n string
		yes  bool
	}{{"**/node_modules/**", "fixtures/node_modules/a", true}, {"node_modules/", "fixtures/node_modules/a", false}, {"a/*", "a/b/c", false}} {
		if excluded(tc.p, tc.n) != tc.yes {
			t.Fatal(tc)
		}
	}
}

func TestReviewedFinalCallbackCancellation(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a"), []byte("text"), 0600)
	cc, cancel := context.WithCancel(context.Background())
	defer cancel()
	inv, e := New(Options{}).Scan(cc, model.ScanRequest{Root: root}, func(model.FileInput) error { cancel(); return nil })
	var a *model.APIError
	if !errors.As(e, &a) || a.Code != model.Canceled || inv.Complete {
		t.Fatalf("Complete=%v error=%v", inv.Complete, e)
	}
}

type cancelReader struct{ cancel context.CancelFunc }

func (r cancelReader) Read(b []byte) (int, error) { r.cancel(); copy(b, "text"); return 4, nil }
func TestReviewedReadCancellation(t *testing.T) {
	cc, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, e := readContent(cc, cancelReader{cancel})
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
