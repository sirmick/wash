package main

import (
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/hostproto"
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

func TestProvisionSchemaAndType(t *testing.T) {
	schema := cli.Schema(hostproto.ProvisionRequest{})
	properties := schema["properties"].(map[string]any)
	if len(properties) != 3 || properties["read_only"].(map[string]any)["type"] != "boolean" || properties["owner_session"].(map[string]any)["type"] != "string" || properties["root"].(map[string]any)["type"] != "string" {
		t.Fatalf("unexpected provisioning schema: %#v", schema)
	}
	src := strings.ReplaceAll(strings.ReplaceAll(transport, "SCHEMA_HASH", "hash"), "CATALOG_JSON", `"{}"`)
	ts := transportTS(src)
	if !strings.Contains(ts, "native_context?: string;") {
		t.Fatal("native context must be typed string")
	}
	start := strings.Index(ts, "export interface WireProvisionRequest {")
	if start < 0 {
		t.Fatal("missing provision declaration")
	}
	end := strings.Index(ts[start:], "}")
	declaration := ts[start : start+end+1]
	for _, field := range []string{"root: string;", "owner_session: string;", "read_only: boolean;"} {
		if !strings.Contains(declaration, field) {
			t.Fatalf("missing required field %s: %s", field, declaration)
		}
	}
}
