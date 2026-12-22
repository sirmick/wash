package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSubprocessParity(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codeindex")
	build := exec.Command("go", "build", "-o", binary, ".")
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	root := t.TempDir()
	index := filepath.Join(t.TempDir(), "index.sqlite")
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main(){ hello() }\nfunc hello(){}\n"), 0644)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module sample\n"), 0644)
	call := func(op, raw string) []byte {
		t.Helper()
		b, err := exec.Command(binary, op, "--root", root, "--index", index, "--request", raw).CombinedOutput()
		if err != nil {
			t.Fatal(string(b), err)
		}
		return b
	}
	call("scan", "{}")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "engine-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: exec.Command(binary, "serve", "--mcp", "--root", root, "--index", index)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 6 {
		t.Fatal(list, err)
	}
	var search struct {
		Hits []struct {
			ID string `json:"id"`
		} `json:"hits"`
	}
	json.Unmarshal(call("search", `{"text":"hello"}`), &search)
	if len(search.Hits) == 0 {
		t.Fatal("no hits")
	}
	cases := []struct{ op, raw string }{{"status", "{}"}, {"overview", "{}"}, {"search", `{"text":"hello"}`}, {"inspect", `{"id":"` + search.Hits[0].ID + `"}`}, {"related", `{"id":"` + search.Hits[0].ID + `"}`}, {"history", "{}"}}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			want := strings.TrimSpace(string(call(tc.op, tc.raw)))
			got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "source_" + tc.op, Arguments: json.RawMessage(tc.raw)})
			if err != nil || got.IsError {
				t.Fatal(got, err)
			}
			if got.Content[0].(*mcp.TextContent).Text != want {
				t.Fatalf("CLI %s MCP %v", want, got)
			}
		})
	}
	for _, op := range []string{"scan", "open", "history"} {
		got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "source_" + op, Arguments: json.RawMessage(`{"enrich":true}`)})
		if err == nil && !got.IsError {
			t.Fatalf("read-only accepted %s", op)
		}
	}
}
