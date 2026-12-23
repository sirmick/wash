package extract_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
)

func TestAcceptedPrefix(t *testing.T) {
	src := []byte("groups:\n  - name: example\n    rules:\n" + strings.Repeat("      - record: example\n        expr: vector(1)\n        labels:\n          job: job1\n", 10000) + "# suffixneedle\n")
	checkPrefix(t, src, "suffixneedle")
}

// Set CODEINDEX_PROMETHEUS_YAML to the untouched tracked file at source pin
// a207b18efa17111cde9efef8db1ed63fe5d22f8c. No corpus copy is committed.
func TestPinnedPrometheusAcceptedPrefix(t *testing.T) {
	path := os.Getenv("CODEINDEX_PROMETHEUS_YAML")
	if path == "" {
		t.Skip("set CODEINDEX_PROMETHEUS_YAML to pinned rules_large.yml")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if model.HashContent(src) != "638a946a91220e2d61a96c505587dca3a74e21d7c6f3fdcd1c94a1a403e994a0" || len(src) != 1168055 || bytes.Count(src, []byte("\n")) != 40011 {
		t.Fatal("wrong corpus fixture")
	}
	checkPrefix(t, src, "job9999")
}

func checkPrefix(t *testing.T, src []byte, needle string) {
	t.Helper()
	ctx := context.Background()
	ent := grammars.DetectLanguageByName("yaml")
	p := gts.NewParser(ent.Language())
	tree, err := p.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	if tree.ParseStopReason() != gts.ParseStopAcceptedPrefix {
		t.Fatalf("fixture must reproduce accepted_prefix: %v", tree.ParseStopReason())
	}
	end := int64(tree.RootNode().EndByte())
	if !bytes.Contains(src[end:], []byte(needle)) {
		t.Fatal("needle must be beyond parser prefix")
	}
	t.Logf("accepted_prefix root_end=%d source_bytes=%d", end, len(src))
	in := model.FileInput{File: model.FileRecord{Path: "rules.yml", Kind: model.Regular, Source: model.WorkingTree}, Content: src}
	f, err := extract.New().Extract(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if f.File.Disposition != model.DispositionTextOnly || !strings.Contains(f.File.Reason, "accepted_prefix") {
		t.Fatalf("disposition: %+v", f.File)
	}
	if len(f.Definitions)+len(f.References)+len(f.Scopes) != 0 {
		t.Fatal("prefix syntax escaped")
	}
	if f.Capabilities.Text.Support != model.Supported {
		t.Fatal("text unsupported")
	}
	for _, c := range []model.Capability{f.Capabilities.Parse, f.Capabilities.Definitions, f.Capabilities.Calls, f.Capabilities.Imports, f.Capabilities.Resolution} {
		if c.Support != model.Unsupported || c.Reason == "" {
			t.Fatal(c)
		}
	}
	wantRange, _ := model.RangeFor(src, end, int64(len(src)))
	if len(f.Diagnostics) != 1 || f.Diagnostics[0].Code != "parse_accepted_prefix" || f.Diagnostics[0].Severity != model.Warning || f.Diagnostics[0].Range == nil || *f.Diagnostics[0].Range != wantRange {
		t.Fatal(f.Diagnostics)
	}
	var joined []byte
	for _, c := range f.Chunks {
		joined = append(joined, c.Text...)
	}
	if !bytes.Equal(src, joined) {
		t.Fatal("source bytes lost")
	}
	again, err := extract.New().Extract(ctx, in)
	if err != nil || !reflect.DeepEqual(f, again) {
		t.Fatal("repeat extraction differs", err)
	}
	resolved, err := extract.NewResolver().Resolve(ctx, []model.FileFacts{f})
	if err != nil || len(resolved.Edges) != 0 || len(resolved.Dependencies) != 0 {
		t.Fatal("incomplete syntax inferred links", resolved, err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "rules.yml"), src, 0644); err != nil {
		t.Fatal(err)
	}
	var baseline []model.FileFacts
	for _, clean := range []bool{false, true} {
		e, err := engine.New(engine.Options{Root: root, Index: filepath.Join(t.TempDir(), "index.db")})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer e.Close()
			var rev model.Revision
			for i := 0; i < 3; i++ {
				result, err := e.Scan(ctx, model.ScanRequest{Root: root, Verify: i == 2})
				if err != nil {
					t.Fatal(err)
				}
				if i > 0 && (result.Revision != rev || result.Reused != 1) {
					t.Fatal("refresh not reused", result)
				}
				rev = result.Revision
				facts, err := e.Facts(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for j := range facts {
					facts[j].File.Stat = model.Stat{}
				}
				if !clean && i == 0 {
					baseline = facts
				} else if !reflect.DeepEqual(baseline, facts) {
					t.Fatal("refresh/clean facts differ")
				}
				st, err := e.Status(ctx, model.StatusRequest{Root: root})
				if err != nil {
					t.Fatal(err)
				}
				if len(st.Coverage) != 1 || st.Coverage[0].TextOnly != 1 || st.Coverage[0].Parsed != 0 || st.Coverage[0].Errors != 0 || st.Coverage[0].Bytes != int64(len(src)) {
					t.Fatal("coverage", st.Coverage)
				}
				q := model.Query{Root: root}
				hits, err := e.Search(ctx, model.SearchRequest{Query: q, Text: needle})
				if err != nil || len(hits.Hits) == 0 {
					t.Fatal("suffix unsearchable", err)
				}
				found := false
				for _, hit := range hits.Hits {
					inspected, err := e.Inspect(ctx, model.InspectRequest{Query: q, ID: hit.ID})
					if err != nil {
						t.Fatal(err)
					}
					if bytes.Contains(inspected.Excerpt, []byte(needle)) {
						found = true
					}
				}
				if !found {
					t.Fatal("suffix not inspectable")
				}
			}
		}()
	}
}
