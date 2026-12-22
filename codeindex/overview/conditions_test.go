package overview

import (
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"strings"
	"testing"
)

func TestFilenameBuildTags(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{"main_linux.go", "linux"}, {"main_windows_amd64.go", "windows && amd64"}, {"main_arm64.go", "arm64"}, {"main_linux_riscv64_test.go", "linux && riscv64"}, {"main_amd64_test.go", "amd64"}, {"main_plan9.go", "plan9"}, {"main_hurd.go", "hurd"}, {"main_amd64p32.go", "amd64p32"},
		{"main_unix.go", ""}, {"main_custom.go", ""}, {"main_linux_custom.go", ""}, {"main_mylinux.go", ""}, {"main_AMD64.go", ""}, {"linux.go", ""}, {"linux/main.go", ""}, {"main_linux.txt", ""}, {"_main_linux.go", ""}, {".main_linux.go", ""}, {"main_test.go", ""}, {"main.go", ""}, {"main_amd64_linux.go", "linux"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			if got := filenameBuildTags(tc.file); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}
func TestFilenameAndExplicitConstraints(t *testing.T) {
	for _, p := range []string{"cmd/main_windows_arm64.go", "cmd/main_linux_riscv64_test.go", "cmd/main_custom.go"} {
		f := facts(t, p, "//go:build feature\n// +build feature\n\npackage main\nfunc main() {}\n")
		o := Build([]model.FileFacts{f})
		if len(o.EntryPoints) != 1 {
			t.Fatalf("host filtering removed %s", p)
		}
		e := o.EntryPoints[0]
		for _, want := range []string{"//go:build feature", "build configuration not evaluated"} {
			if !strings.Contains(e.Condition, want) {
				t.Fatalf("missing %q: %+v", want, e)
			}
		}
		if strings.Contains(e.Condition, "// +build") {
			t.Fatal("legacy directive ignored by modern header became effective")
		}
		tags := filenameBuildTags(p)
		if tags == "" {
			if strings.Contains(e.Condition, "filename build tags=") {
				t.Fatal("unknown suffix became platform")
			}
		} else {
			if !strings.Contains(e.Condition, "filename build tags="+tags) || !strings.Contains(e.Condition, FilenamePlatformVersion) || !strings.Contains(e.Provenance.Method, "filename-build-tags") {
				t.Fatalf("missing suffix provenance: %+v", e)
			}
		}
	}
}
func TestEntryRolesAndOrder(t *testing.T) {
	var fs []model.FileFacts
	roles := map[model.ID]string{}
	for _, tc := range []struct{ p, role string }{{"examples/go-about/main.go", "example"}, {"e2e/fixtures/acp-fake/main.go", "test-helper"}, {"cmd/wash/main.go", "unknown"}, {"cmd/main_test.go", "test-helper"}, {"examples/foo/main_test.go", "test-helper"}, {"someexamples/main.go", "unknown"}, {"fixtures/main.go", "unknown"}} {
		f := facts(t, tc.p, "package main\nfunc main() {}\n")
		fs = append(fs, f)
		for _, d := range f.Definitions {
			roles[d.ID] = tc.role
		}
	}
	out := Build(fs)
	if len(out.EntryPoints) != len(fs) {
		t.Fatal("lost source candidates")
	}
	for _, e := range out.EntryPoints {
		role := roles[e.Definition]
		if !strings.Contains(e.Condition, "role="+role) || strings.Contains(e.Condition, "primary") {
			t.Fatalf("wrong role %+v", e)
		}
		if role == "unknown" {
			if strings.Contains(e.Provenance.Method, "path-role-heuristic") || !strings.Contains(e.Condition, "role_basis=unclassified") {
				t.Fatal("unknown promoted by heuristic")
			}
		} else if !strings.Contains(e.Provenance.Method, "path-role-heuristic") || !strings.Contains(e.Condition, "role_basis=path-heuristic") {
			t.Fatal("missing heuristic provenance")
		}
	}
	a, _ := json.Marshal(out)
	for i, j := 0, len(fs)-1; i < j; i, j = i+1, j-1 {
		fs[i], fs[j] = fs[j], fs[i]
	}
	b, _ := json.Marshal(Build(fs))
	if string(a) != string(b) {
		t.Fatal("role output depends on worker order")
	}
}
