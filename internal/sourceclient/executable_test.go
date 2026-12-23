package sourceclient

import (
	"path/filepath"
	"testing"
)

func TestExplicitExecutableSelection(t *testing.T) {
	if _, e := ResolveExecutable("relative-codeindex"); e == nil {
		t.Fatal("relative override accepted")
	}
	// Selection is final even if launch will fail; callers must not fall back.
	missing := filepath.Join(t.TempDir(), "missing-codeindex")
	got, e := ResolveExecutable(missing)
	if e != nil || got != missing {
		t.Fatal(got, e)
	}
}
