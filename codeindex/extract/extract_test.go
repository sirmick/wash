package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"testing"
)

func fixture(t *testing.T, path, src string) model.FileFacts {
	t.Helper()
	f, e := New().Extract(context.Background(), model.FileInput{File: model.FileRecord{Path: model.Path(path)}, Content: []byte(src)})
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func TestLanguages(t *testing.T) {
	for _, c := range []struct{ path, src, name string }{{"a.go", "package main\nfunc main(){ println(1) }", "main"}, {"a.py", "def café(x):\n    return x()\n", "café"}, {"a.rs", "fn main() { foo(); }", "main"}, {"a.c", "int main(void) { return 0; }", "main"}, {"a.cpp", "class Foo {};", "Foo"}, {"a.ts", "function hello() { return 1; }", "hello"}, {"a.ex", "defmodule Hello do\n def world(x), do: x\nend\n", "Hello"}, {"a.erl", "-module(hello).\nworld(X) -> X.\n", "world"}} {
		t.Run(c.path, func(t *testing.T) {
			f := fixture(t, c.path, c.src)
			found := false
			for _, d := range f.Definitions {
				if d.Name == c.name {
					found = true
				}
				r, _ := model.RangeFor([]byte(c.src), d.Range.Start.Byte, d.Range.End.Byte)
				if r != d.Range {
					t.Fatal("bad byte range")
				}
			}
			if !found {
				t.Fatalf("missing %s: %+v, diagnostics %+v", c.name, f.Definitions, f.Diagnostics)
			}
		})
	}
}
func TestTextRecoveryAndIdentity(t *testing.T) {
	for _, src := range []string{"docs café\r\n", "def broken(:\n pass\n"} {
		f := fixture(t, "a.py", src)
		var b []byte
		for _, c := range f.Chunks {
			b = append(b, c.Text...)
		}
		if !bytes.Equal(b, []byte(src)) {
			t.Fatal("text lost")
		}
		g := fixture(t, "b.py", src)
		if f.File.ID == g.File.ID {
			t.Fatal("path collision")
		}
		h := fixture(t, "a.py", src)
		a, _ := json.Marshal(f)
		z, _ := json.Marshal(h)
		if !bytes.Equal(a, z) {
			t.Fatal("nondeterminism")
		}
	}
}
func TestShadowAndOrder(t *testing.T) {
	a := fixture(t, "a.py", "def target():\n pass\ndef caller(target):\n target()\n")
	b := fixture(t, "b.py", "def target():\n pass\n")
	r := NewResolver()
	x, e := r.Resolve(context.Background(), []model.FileFacts{a, b})
	if e != nil {
		t.Fatal(e)
	}
	y, _ := r.Resolve(context.Background(), []model.FileFacts{b, a})
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	if !bytes.Equal(p, q) {
		t.Fatal("order dependent")
	}
	for _, edge := range x.Edges {
		if edge.Kind == model.Calls && edge.State == model.Confirmed {
			t.Fatal("guessed call")
		}
	}
}

func TestPacksAndScope(t *testing.T) {
	f := fixture(t, "shadow.py", "def target():\n pass\ndef caller(target):\n target()\n")
	var call *model.Reference
	for i := range f.References {
		if f.References[i].WrittenTarget == "target" {
			call = &f.References[i]
		}
	}
	if call == nil || call.Container == "" || call.Scope == "" {
		t.Fatal("missing lexical call container")
	}
	for _, d := range f.Definitions {
		if d.ID == call.Container && d.Name != "caller" {
			t.Fatal("wrong container")
		}
	}
	g := fixture(t, "a.go", "package p\nimport \"fmt\"\nfunc f(){ fmt.Println(1) }")
	calls, imports := 0, 0
	for _, r := range g.References {
		if r.Kind == model.Imports {
			imports++
		}
		if r.Kind == model.Calls {
			calls++
			if r.WrittenTarget != "fmt.Println" || r.Receiver != "fmt" {
				t.Fatalf("lost receiver: %+v", r)
			}
		}
	}
	if calls != 1 || imports != 1 {
		t.Fatalf("calls=%d imports=%d", calls, imports)
	}
}
func TestParallelAndOwnedBytes(t *testing.T) {
	src := []byte("package p\nfunc café() {}\n")
	input := model.FileInput{File: model.FileRecord{Path: "x.go"}, Content: src}
	base, err := New().Extract(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	expected, _ := json.Marshal(base)
	ch := make(chan []byte, 8)
	for i := 0; i < 8; i++ {
		go func() {
			f, e := New().Extract(context.Background(), input)
			if e != nil {
				ch <- nil
				return
			}
			b, _ := json.Marshal(f)
			ch <- b
		}()
	}
	for i := 0; i < 8; i++ {
		if !bytes.Equal(expected, <-ch) {
			t.Fatal("parallel nondeterminism")
		}
	}
	src[0] = 'X'
	if base.Chunks[0].Text[0] != 'p' {
		t.Fatal("aliased input")
	}
}
func TestUnsupportedAndCancellation(t *testing.T) {
	f := fixture(t, "README.unknown", "hello café\n")
	if f.Capabilities.Text.Support != model.Supported || f.Capabilities.Parse.Support != model.Unsupported || len(f.Chunks) != 1 {
		t.Fatalf("bad unsupported coverage %+v", f.Capabilities)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := New().Extract(ctx, model.FileInput{File: model.FileRecord{Path: "a.go"}}); e == nil {
		t.Fatal("ignored cancellation")
	}
}
