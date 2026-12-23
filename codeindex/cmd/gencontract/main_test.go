package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestGeneratedFresh(t *testing.T) {
	c := exec.Command("go", "run", ".", "-root", "../../..", "-check")
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatalf("generated artifacts stale: %v\n%s", e, b)
	}
}

func TestLosslessModelTypes(t *testing.T) {
	s := modelTS()
	for _, name := range []string{"Path", "Text", "RefName"} {
		if !strings.Contains(s, "export type "+name+" = string | { base64: string };") {
			t.Fatalf("missing lossless %s", name)
		}
	}
	for _, part := range []string{"directory?: Path;", "indexed_text?: boolean;", "current_revision?: Revision;", "interface OpenResult", "interface HistoryResult"} {
		if !strings.Contains(s, part) {
			t.Fatalf("missing declaration %s", part)
		}
	}
}
