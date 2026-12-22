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
