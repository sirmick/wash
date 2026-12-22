package overview

import (
	"github.com/sirmick/wash/codeindex/model"
	"go/build"
	"go/build/constraint"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEffectiveGoHeadersAgainstExplicitContexts(t *testing.T) {
	contexts := []build.Context{{GOOS: "linux", GOARCH: "amd64", Compiler: "gc", BuildTags: []string{"feature"}}, {GOOS: "windows", GOARCH: "arm64", Compiler: "gc"}}
	for _, tc := range []struct {
		name, header string
		want         []string
		invalid      bool
	}{
		{"legacy_without_separator", "// +build never_selected\n", nil, false},
		{"blank_only_before_legacy", "\n// +build never_selected\n", nil, false},
		{"legacy_with_separator", "// +build linux\n\n", []string{"// +build linux"}, false},
		{"legacy_multiple", "// +build linux windows\n// +build feature\n\n", []string{"// +build linux windows", "// +build feature"}, false},
		{"legacy_doc_comment", "// +build never_selected\n// package documentation\n", nil, false},
		{"legacy_before_doc_comment", "// +build linux\n\n// package documentation\n", []string{"// +build linux"}, false},
		{"modern_precedence", "//go:build linux\n// +build never_selected\n\n", []string{"//go:build linux"}, false},
		{"modern_without_separator", "//go:build linux\n", []string{"//go:build linux"}, false},
		{"modern_after_block", "/* license */\n//go:build linux\n\n", []string{"//go:build linux"}, false},
		{"legacy_after_block", "/* license */\n// +build never_selected\n\n", nil, false},
		{"legacy_before_block", "// +build linux\n\n/* license */\n", []string{"// +build linux"}, false},
		{"block_comment_lookalike", "/*\n//go:build never_selected\n*/\n", nil, false},
		{"modern_same_line_as_block", "/* license */ //go:build never_selected\n", nil, false},
		{"modern_duplicate", "//go:build linux\n//go:build windows\n\n", nil, true},
		{"modern_invalid", "//go:build linux &&\n\n", nil, true},
		{"crlf", "// +build linux\r\n\r\n", []string{"// +build linux"}, false},
		{"bom", "\xef\xbb\xbf//go:build linux\n\n", []string{"//go:build linux"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.header + "package main\nfunc main() {}\n"
			got, err := effectiveGoConstraints([]byte(src))
			if (err != nil) != tc.invalid {
				t.Fatalf("header error=%v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("effective=%q want=%q", got, tc.want)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			for _, ctx := range contexts {
				matches, err := ctx.MatchFile(dir, "main.go")
				if tc.invalid {
					if err == nil {
						t.Fatal("stdlib accepted invalid header")
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				evaluated := true
				for _, line := range got {
					x, err := constraint.Parse(line)
					if err != nil {
						t.Fatal(err)
					}
					evaluated = evaluated && x.Eval(func(tag string) bool {
						if tag == ctx.GOOS || tag == ctx.GOARCH || tag == ctx.Compiler {
							return true
						}
						for _, v := range ctx.BuildTags {
							if tag == v {
								return true
							}
						}
						return false
					})
				}
				if matches != evaluated {
					t.Fatalf("explicit %s/%s: stdlib=%v expressions=%v", ctx.GOOS, ctx.GOARCH, matches, evaluated)
				}
			}
			f := facts(t, "main.go", src)
			o := Build([]model.FileFacts{f})
			if tc.invalid {
				if len(o.EntryPoints) != 0 {
					t.Fatal("invalid header emitted entry")
				}
				return
			}
			if len(o.EntryPoints) != 1 {
				t.Fatal("missing candidate")
			}
			for _, line := range got {
				if !strings.Contains(o.EntryPoints[0].Condition, line) {
					t.Fatal("effective header missing from result")
				}
			}
			if len(got) == 0 && strings.Contains(o.EntryPoints[0].Condition, "build never_selected") {
				t.Fatal("ignored comment emitted as condition")
			}
		})
	}
}
