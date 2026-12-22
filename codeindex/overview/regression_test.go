package overview

import (
	"github.com/sirmick/wash/codeindex/model"
	"strings"
	"testing"
)

func TestCommentedDeclarations(t *testing.T) {
	fs := []model.FileFacts{facts(t, "go.mod", "// module fake\nmodule real\n"), facts(t, "pyproject.toml", "[project.scripts]\n# disabled = \"demo:main\"\nreal = \"demo:run\" # explain\n"), facts(t, "Cargo.toml", "# [[bin]]\n# disabled\n[package]\nname = \"lib\"\n"), facts(t, "CMakeLists.txt", "#[=[\nadd_executable(fake fake.cc)\n]=]\nset(x \"add_library(fake x)\")\nadd_library(real x.cc)\n"), facts(t, "src/main.rs", "// #![no_main]\nfn main() {}")}
	o := Build(fs)
	joined := strings.Join(componentNames(o), "\n")
	for _, bad := range []string{"fake", "disabled", "no-main", "rust-bin", "explain"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("invented %s: %s", bad, joined)
		}
	}
	for _, want := range []string{"go-module:real", "python-console-script:real -> demo:run", "add_library:real"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s: %s", want, joined)
		}
	}
	if len(o.EntryPoints) != 1 || o.EntryPoints[0].Kind != "rust-main" {
		t.Fatalf("comment hid actual main: %+v", o.EntryPoints)
	}
}
func TestRustTargetsAndNesting(t *testing.T) {
	for _, tc := range []struct {
		p, src string
		want   int
	}{{"src/lib.rs", "pub fn main() {}", 0}, {"src/main.rs", "fn main() { fn main() {} }", 1}, {"src/main.rs", "mod nested { fn main() {} }", 0}, {"src/main.rs", "#![no_main]\nfn main() {}", 0}, {"other.rs", "fn main() {}", 0}} {
		o := Build([]model.FileFacts{facts(t, "Cargo.toml", "[package]\nname=\"app\"\n"), facts(t, tc.p, tc.src)})
		if len(o.EntryPoints) != tc.want {
			t.Fatalf("%s %s: %+v", tc.p, tc.src, o.EntryPoints)
		}
	}
}
func TestGoBuildAndTestCandidates(t *testing.T) {
	for _, p := range []string{"cmd/main.go", "examples/demo/main.go", "cmd/main_test.go"} {
		o := Build([]model.FileFacts{facts(t, p, "//go:build multicall && linux\n\npackage main\nfunc main() {}")})
		if len(o.EntryPoints) != 1 || !strings.Contains(o.EntryPoints[0].Condition, "//go:build multicall && linux") {
			t.Fatalf("lost condition %+v", o)
		}
		if p != "cmd/main.go" && !strings.Contains(o.EntryPoints[0].Kind, "test-example-candidate") {
			t.Fatal("lost test/example classification")
		}
	}
	o := Build([]model.FileFacts{facts(t, "main.go", "/* package main\nfunc main() {} */\npackage lib\nfunc f() {}")})
	if len(o.EntryPoints) != 0 {
		t.Fatal("commented main")
	}
}
