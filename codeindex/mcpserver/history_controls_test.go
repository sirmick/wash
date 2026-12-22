package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/cli/clitest"
	"github.com/sirmick/wash/codeindex/model"
)

func TestHistoryCollectionControlsParity(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		invalid bool
	}{
		{`{}`, false},
		{`{"enrich":true,"mode":"merge","max_commits":7,"limit":2}`, false},
		{`{"enrich":true,"mode":"replace","max_commits":0}`, false},
		{`{"enrich":true,"max_commits":-1}`, true},
		{`{"enrich":true,"mode":"rewrite"}`, true},
		{`{"mode":"merge"}`, true},
		{`{"max_commits":1}`, true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var requests []model.HistoryRequest
			fake := &clitest.Fake{Call: func(_ context.Context, n string, r any) (any, error) {
				if n != "history" {
					t.Fatal(n)
				}
				requests = append(requests, r.(model.HistoryRequest))
				return model.HistoryResult{}, nil
			}}
			cs := connect(t, false, fake)
			var stdout, stderr bytes.Buffer
			code := cli.Run(context.Background(), []string{"history", "--root=/repo", "--request", tc.raw}, strings.NewReader(""), &stdout, &stderr,
				func(context.Context, cli.Config) (model.Operations, func() error, error) { return fake, nil, nil })
			result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "source_history", Arguments: json.RawMessage(tc.raw)})
			if err != nil {
				t.Fatal(err)
			}
			want := stdout.String()
			if tc.invalid {
				want = stderr.String()
			}
			if (code == 2) != tc.invalid || result.IsError != tc.invalid || strings.TrimSpace(want) != result.Content[0].(*mcp.TextContent).Text {
				t.Fatalf("CLI exit=%d stdout=%s stderr=%s; MCP=%+v", code, stdout.String(), stderr.String(), result)
			}
			if tc.invalid {
				if len(requests) != 0 {
					t.Fatal("invalid request reached operations")
				}
			} else {
				var expected model.HistoryRequest
				if err := json.Unmarshal([]byte(tc.raw), &expected); err != nil {
					t.Fatal(err)
				}
				expected.Root = "/repo"
				if len(requests) != 2 || !reflect.DeepEqual(requests[0], expected) || !reflect.DeepEqual(requests[1], expected) {
					t.Fatal(requests, expected)
				}
			}
		})
	}
}

func TestHistoryCollectionSchemaAndReadOnly(t *testing.T) {
	fake := &clitest.Fake{Call: func(context.Context, string, any) (any, error) {
		t.Fatal("enrichment reached read-only operations")
		return nil, nil
	}}
	cs := connect(t, true, fake)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name != "source_history" {
			continue
		}
		found = true
		b, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(b, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Properties["max_commits"]["minimum"] != float64(0) || !reflect.DeepEqual(schema.Properties["mode"]["enum"], []any{"", "merge", "replace"}) {
			t.Fatalf("schema=%s", b)
		}
	}
	if !found {
		t.Fatal("missing history schema")
	}
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "source_history", Arguments: json.RawMessage(`{"enrich":true,"mode":"replace","max_commits":2}`)})
	if err != nil || !r.IsError {
		t.Fatal(r, err)
	}
}
