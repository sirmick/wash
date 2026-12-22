package extract

import (
	"bytes"
	"context"
	"errors"
	gts "github.com/odvcencio/gotreesitter"
	"github.com/sirmick/wash/codeindex/model"
	"testing"
	"time"
)

func TestRangeIndex(t *testing.T) {
	src := []byte("é\r\nx\n")
	idx, e := indexLines(context.Background(), src)
	if e != nil {
		t.Fatal(e)
	}
	for a := 0; a <= len(src); a++ {
		for b := a; b <= len(src); b++ {
			got, e := idx.span(int64(a), int64(b))
			want, _ := model.RangeFor(src, int64(a), int64(b))
			if e != nil || got != want {
				t.Fatalf("%d:%d got %+v want %+v", a, b, got, want)
			}
		}
	}
}
func TestForcedResourceLimits(t *testing.T) {
	input := model.FileInput{File: model.FileRecord{Path: "a.go"}, Content: []byte("package p\nfunc a() { b() }\nfunc b() {}\n")}
	for _, e := range []*Extractor{{queryBudget: 1}, {parseLimits: gts.ParseWorkLimits{NodeLimit: 1}}, {parseLimits: gts.ParseWorkLimits{IterationLimit: 1}}} {
		if _, err := e.Extract(context.Background(), input); err == nil {
			t.Fatal("resource limit silently returned facts")
		} else {
			t.Log(err)
		}
	}
}
func TestUnknownSizeAndInflightCancellation(t *testing.T) {
	for _, size := range []int{1, 2, 4, 8} {
		src := bytes.Repeat([]byte("text café\n"), size*1024*1024/11)
		input := model.FileInput{File: model.FileRecord{Path: "unknown.zzz"}, Content: src}
		start := time.Now()
		f, err := New().Extract(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if f.File.Disposition != model.DispositionUnsupported {
			t.Fatal(f.File.Disposition)
		}
		n := 0
		for _, c := range f.Chunks {
			n += len(c.Text)
		}
		if n != len(src) {
			t.Fatal("lost bytes")
		}
		t.Logf("bytes=%d uncanceled=%s chunks=%d", len(src), time.Since(start), len(f.Chunks))
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		start = time.Now()
		_, err = New().Extract(ctx, input)
		observed := ctx.Err()
		cancel()
		if !(err == nil && observed == nil) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("inflight cancellation error=%v", err)
		}
		t.Logf("bytes=%d canceled=%s", len(src), time.Since(start))
	}
}
