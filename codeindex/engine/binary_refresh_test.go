package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/scan"
)

// Seed a precisely controlled non-racy cache from bytes acquired by a real scan.
// Only operational metadata changes; publication still validates stored bytes.
func seedAgedCache(t *testing.T, e *Engine) {
	t.Helper()
	facts, err := e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.Manifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := e.Status(ctx, model.StatusRequest{Root: e.root.AbsolutePath})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.store.Begin(ctx, e.root, st.Revision)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Abort(ctx)
	for _, f := range facts {
		f.File.Stat.RacyClean = false
		f.File.Stat.ValidationWatermarkNS = max(f.File.Stat.MTimeNS, f.File.Stat.CTimeNS) + int64(2*time.Second)
		if err := p.Reuse(ctx, f.File); err != nil {
			t.Fatal(err)
		}
	}
	// These fixtures have no references; retain an empty resolution.
	if _, err := p.Commit(ctx, m, model.ResolutionResult{}); err != nil {
		t.Fatal(err)
	}
}

func TestBinaryRefreshAgedCache(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "asset.bin", "binaryneedle\x00payload")
	r := model.ScanRequest{Root: root}
	first := scanOK(t, e, r)
	seedAgedCache(t, e)
	facts, err := e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Prove the scanner actually supplies nil content before exercising the engine.
	inv, err := scan.New(scan.Options{Previous: []model.FileRecord{facts[0].File}}).Scan(ctx, r, func(in model.FileInput) error {
		if in.Content != nil || in.File.Disposition != model.DispositionBinary {
			t.Fatalf("not binary stat reuse: %+v", in)
		}
		return nil
	})
	if err != nil || !inv.Complete {
		t.Fatal(inv, err)
	}
	second := scanOK(t, e, r)
	if second.Read != 0 || second.Reused != 0 || second.Revision != first.Revision {
		t.Fatal(first, second)
	}
	got, err := e.Facts(ctx)
	if err != nil || !reflect.DeepEqual(facts, got) {
		t.Fatal("metadata changed", got, err)
	}
	assertBinary(t, e, "asset.bin")
	checkCleanGC(t, e, r)
	// Touch forces acquisition but equal content must still preserve binary metadata.
	now := time.Now().Add(time.Second)
	if err := os.Chtimes(filepath.Join(root, "asset.bin"), now, now); err != nil {
		t.Fatal(err)
	}
	touched := scanOK(t, e, r)
	if touched.Read != 1 || touched.Reused != 0 || touched.Revision != first.Revision {
		t.Fatal(touched)
	}
	got, err = e.Facts(ctx)
	if err != nil || got[0].File.Stat.MTimeNS != now.UnixNano() {
		t.Fatal(got, err)
	}
	r.Verify = true
	verified := scanOK(t, e, r)
	if verified.Read != 1 || verified.Reused != 0 || verified.Revision != first.Revision {
		t.Fatal(verified)
	}
	checkCleanGC(t, e, r)
	// A failed binary-to-text refresh retains both revision and exact export.
	before, err := e.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "asset.bin", "textneedle")
	e.beforeCommit = func() error { return errors.New("injected failure") }
	if _, err := e.Scan(ctx, r); err == nil {
		t.Fatal("expected failure")
	}
	e.beforeCommit = nil
	after, err := e.Export(ctx)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed refresh changed export", err)
	}
	st, err := e.Status(ctx, model.StatusRequest{Root: root})
	if err != nil || st.Revision != first.Revision {
		t.Fatal(st, err)
	}
	scanOK(t, e, r)
	hits, err := e.Search(ctx, model.SearchRequest{Query: model.Query{Root: root}, Text: "textneedle"})
	if err != nil || len(hits.Hits) != 1 {
		t.Fatal(hits, err)
	}
	checkCleanGC(t, e, r)
	write(t, root, "asset.bin", "binaryneedle\x00payload")
	scanOK(t, e, r)
	assertBinary(t, e, "asset.bin")
	checkCleanGC(t, e, r)
	for _, req := range []model.ScanRequest{
		{Root: root, Exclusions: []string{"asset.bin"}},
		{Root: root, LanguageOverrides: map[string]string{"asset.bin": "go"}},
		{Root: root},
	} {
		result := scanOK(t, e, req)
		if result.Reused != 0 {
			t.Fatal(result)
		}
		checkCleanGC(t, e, req)
	}
	assertBinary(t, e, "asset.bin")
}

func assertBinary(t *testing.T, e *Engine, path model.Path) {
	t.Helper()
	facts, err := e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range facts {
		if f.File.Path == path {
			found = true
			if f.File.Disposition != model.DispositionBinary || f.File.Reason != "NUL byte in content" || f.File.Size != 20 || f.File.Content != model.HashContent([]byte("binaryneedle\x00payload")) || len(f.Chunks)+len(f.Definitions)+len(f.References)+len(f.Scopes) != 0 {
				t.Fatalf("binary metadata/facts: %+v", f)
			}
		}
	}
	if !found {
		t.Fatal("binary missing")
	}
	hits, err := e.Search(ctx, model.SearchRequest{Query: model.Query{Root: e.root.AbsolutePath}, Text: "binaryneedle"})
	if err != nil || len(hits.Hits) != 0 {
		t.Fatal(hits, err)
	}
}
func checkCleanGC(t *testing.T, e *Engine, r model.ScanRequest) {
	t.Helper()
	clean, err := New(Options{Root: r.Root, Index: filepath.Join(t.TempDir(), "clean.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer clean.Close()
	scanOK(t, clean, r)
	a, err := e.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := clean.Export(ctx)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("clean/incremental export mismatch", err)
	}
	if err := e.GC(ctx); err != nil {
		t.Fatal(err)
	}
	b, err = e.Export(ctx)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("GC changed export", err)
	}
}

func TestBinaryRefreshRealAgedScan(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "asset.bin", "binaryneedle\x00payload")
	write(t, root, "empty.zzz", "")
	write(t, root, "unknown.zzz", "unknownneedle")
	write(t, root, "script", "#!/bin/sh\necho shellneedle\n")
	r := model.ScanRequest{Root: root}
	// Acquire actual ctime/mtime, then wait until both are outside the scanner's
	// documented one-second race window. Assert the resulting cache is non-racy.
	scanOK(t, e, r)
	facts, err := e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deadline := int64(0)
	for _, f := range facts {
		deadline = max(deadline, f.File.Stat.MTimeNS, f.File.Stat.CTimeNS)
	}
	time.Sleep(max(0, time.Until(time.Unix(0, deadline).Add(time.Second+time.Millisecond))))
	r.Verify = true
	first := scanOK(t, e, r)
	facts, err = e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range facts {
		switch f.File.Path {
		case "empty.zzz":
			if f.File.Size != 0 || f.File.Content != model.HashContent([]byte{}) || !eligible(f.File) {
				t.Fatalf("empty source lost: %+v", f.File)
			}
		case "unknown.zzz":
			if f.File.Language != "" || f.File.Disposition != model.DispositionUnsupported {
				t.Fatalf("unknown language changed: %+v", f.File)
			}
		case "script":
			if f.File.Language != "bash" || !eligible(f.File) {
				t.Fatalf("shebang detection lost: %+v", f.File)
			}
		}
		if f.File.Stat.RacyClean {
			t.Fatalf("fixture still racy: %+v", f.File)
		}
	}
	r.Verify = false
	second := scanOK(t, e, r)
	// Shebang language differs from the scanner's filename-only preliminary
	// language and is currently reread; its extracted facts are still reused.
	if second.Read != 1 || second.Reused != 3 || second.Revision != first.Revision {
		t.Fatal(first, second)
	}
	assertBinary(t, e, "asset.bin")
	checkCleanGC(t, e, r)
}
