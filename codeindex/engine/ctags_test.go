package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirmick/wash/codeindex/model"
)

func TestOptionalCtags(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "main.c", "int main(void) { return 0; }\nint i;\n")
	r := model.ScanRequest{Root: root}
	bin := t.TempDir()
	// Keep Git available to the scanner but isolate it from installed taggers.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	plain := scanOK(t, e, r)
	tool := filepath.Join(bin, "ctags")
	script := `#!/bin/sh
if [ "$2" = "--list-languages" ]; then echo C; exit 0; fi
echo '{"_type":"program","name":"Universal Ctags","version":"test"}'
read -r header
read -r line
read -r next
[ "$next" = "int i;" ] || exit 1
echo '{"_type":"tag","path":"input.c","kind":"function","name":"main","line":1}'
echo '{"_type":"tag","path":"input.c","kind":"variable","name":"i","line":2}'
echo '{"_type":"tag","path":"input.c","kind":"variable","name":"missing","line":2}'
echo '{"_type":"completed"}'
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tagged := scanOK(t, e, r)
	if tagged.Revision == plain.Revision || tagged.Health.CtagsSymbols != 1 || *tagged.Health.Symbols != *plain.Health.Symbols+1 {
		t.Fatalf("unexpected merge %+v", tagged.Health)
	}
	facts, err := e.Facts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range facts[0].Definitions {
		if d.Extractor == "ctags" {
			found = true
			if d.Name != "i" || d.Range.Start.Column != 4 || d.Range.Start.Line != 1 {
				t.Fatal(d)
			}
		}
	}
	if !found {
		t.Fatal("missing provenance")
	}
	reused := scanOK(t, e, r)
	if reused.Reused != 1 || reused.Health.CtagsSymbols != 1 || reused.Revision != tagged.Revision {
		t.Fatal("inconsistent refresh")
	}
	if err := os.WriteFile(tool, []byte(strings.Split(script, "read -r header")[0]+"exit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, root, "main.c", "int main(void) { return 1; }\n")
	failed := scanOK(t, e, r)
	if failed.Health.CtagsSymbols != 0 || len(failed.Diagnostics) == 0 || failed.Diagnostics[len(failed.Diagnostics)-1].Code != "ctags_failed" {
		t.Fatal(failed.Diagnostics)
	}
	if err := os.Remove(tool); err != nil {
		t.Fatal(err)
	}
	if scanOK(t, e, r).Revision != failed.Revision {
		t.Fatal("fallback did not publish plain index")
	}
}

func TestVerilogDetection(t *testing.T) {
	for src, want := range map[string]string{"module foo(input clk); endmodule": "verilog", "module main\nfn main() {}": "v"} {
		if got := detectLanguage("main.v", []byte(src)); got != want {
			t.Errorf("got %s want %s", got, want)
		}
	}
}
