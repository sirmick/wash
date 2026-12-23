package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/cli/clitest"
	"github.com/sirmick/wash/codeindex/mcpserver"
	"github.com/sirmick/wash/codeindex/model"
)

func connect(t *testing.T, ro bool, f model.Operations) *mcp.ClientSession {
	t.Helper()
	s, e := mcpserver.New("/repo", ro, f)
	if e != nil {
		t.Fatal(e)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, e := s.Connect(context.Background(), st, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, e := c.Connect(context.Background(), ct, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}
func TestSourceGuidance(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		cs := connect(t, readOnly, &clitest.Fake{})
		prompt := cs.InitializeResult().Instructions
		t.Logf("readOnly=%t (%d bytes) %s", readOnly, len(prompt), prompt)
		if len(prompt) > 256 || !strings.Contains(prompt, "Source graph") || !strings.Contains(prompt, `mode "symbols"`) {
			t.Errorf("expected concise Source guidance, got %q", prompt)
		}
		if strings.Contains(prompt, "Read-only") != readOnly || strings.Contains(prompt, "Scan only") == readOnly {
			t.Errorf("guidance disagrees with readOnly=%t", readOnly)
		}
		list, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		tools := map[string]string{}
		for _, tool := range list.Tools {
			if tool.Description == "" {
				t.Errorf("missing description for %s", tool.Name)
			}
			tools[tool.Name] = tool.Description
		}
		for _, name := range []string{"source_status", "source_search", "source_related", "source_inspect"} {
			if !strings.Contains(prompt, name) || tools[name] == "" {
				t.Errorf("missing %s in guidance or advertised tools", name)
			}
		}
		if strings.Contains(tools["source_history"], "enrich=true") == readOnly {
			t.Errorf("wrong history guidance for readOnly=%t", readOnly)
		}
	}
}

func TestProtocolParity(t *testing.T) {
	cases := []struct {
		name, raw string
		result    any
	}{
		{"scan", `{"verify":true}`, model.ScanResult{Read: 3}},
		{"status", `{}`, model.StatusResult{Indexed: true}},
		{"overview", `{"limit":20}`, model.OverviewResult{}},
		{"inspect", `{"id":"symbol"}`, clitest.Inspect(model.Text("λ source"))},
		{"search", `{"text":"foo.bar fmt::runtime","path_prefix":{"base64":"/w=="}}`, model.SearchResult{Hits: []model.SearchHit{{Excerpt: model.Text{255}}}}},
		{"related", `{"id":"symbol","include_candidates":true}`, model.RelatedResult{}},
		{"history", `{"ref":"refs/heads/main","enrich":true}`, model.HistoryResult{}},
		{"open", `{"id":"file"}`, model.OpenResult{State: model.OpenedStale, Location: model.Location{Path: "file"}}},
		{"inspect", `{"historical":{"commit":"` + strings.Repeat("a", 40) + `","blob":"` + strings.Repeat("b", 40) + `","parent_ordinal":1,"side":"before","path":"deleted\nfile","start_byte":9}}`, clitest.Inspect(model.Text("historical"))},
	}
	for _, tc := range cases {
		t.Run(tc.name+tc.raw, func(t *testing.T) {
			var requests []any
			fake := &clitest.Fake{Call: func(_ context.Context, n string, r any) (any, error) {
				if n != tc.name {
					t.Fatal(n)
				}
				requests = append(requests, r)
				return tc.result, nil
			}}
			cs := connect(t, false, fake)
			list, err := cs.ListTools(context.Background(), nil)
			if err != nil || len(list.Tools) != 8 {
				t.Fatal(list, err)
			}
			var out, stderr bytes.Buffer
			factory := func(context.Context, cli.Config) (model.Operations, func() error, error) { return fake, nil, nil }
			if cli.Run(context.Background(), []string{tc.name, "--root=/repo", "--request", tc.raw}, strings.NewReader(""), &out, &stderr, factory) != 0 {
				t.Fatal(stderr.String())
			}
			result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "source_" + tc.name, Arguments: json.RawMessage(tc.raw)})
			if err != nil || result.IsError {
				t.Fatal(result, err)
			}
			if strings.TrimSpace(out.String()) != result.Content[0].(*mcp.TextContent).Text {
				t.Fatal(out.String(), result)
			}
			if len(requests) != 2 || !reflect.DeepEqual(requests[0], requests[1]) {
				t.Fatal(requests)
			}
		})
	}
}
func TestReadOnlyConfinementAndErrors(t *testing.T) {
	fake := &clitest.Fake{Call: func(context.Context, string, any) (any, error) {
		return nil, &model.APIError{Code: model.StaleRevision, Message: "stale", CurrentRevision: "current"}
	}}
	cs := connect(t, true, fake)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(list.Tools) != 6 {
		t.Fatal(list, err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "source_open" || tool.Name == "source_scan" {
			t.Fatal(tool.Name)
		}
	}
	for _, tc := range []struct{ name, raw, code string }{
		{"status", `{"root":"/elsewhere"}`, "invalid_argument"}, {"status", `{"surprise":1}`, "invalid_argument"}, {"history", `{"enrich":true}`, "unsupported"}, {"related", fmt.Sprintf(`{"id":"node","depth":%d}`, model.MaxRelatedDepth+1), "invalid_argument"}, {"search", `{"limit":501}`, "invalid_argument"}, {"status", `{}`, "stale_revision"},
	} {
		r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "source_" + tc.name, Arguments: json.RawMessage(tc.raw)})
		if err != nil || !r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, tc.code) {
			t.Fatal(r, err)
		}
	}
	for _, n := range []string{"source_scan", "source_open", "source_explain"} {
		if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: n, Arguments: map[string]any{}}); err == nil {
			t.Fatal("hidden tool callable", n)
		}
	}
	if _, err := mcpserver.New("", true, fake); err == nil {
		t.Fatal("empty root accepted")
	}
}
func TestProtocolCancellation(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	fake := &clitest.Fake{Call: func(ctx context.Context, _ string, _ any) (any, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}}
	cs := connect(t, true, fake)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cs.CallTool(ctx, &mcp.CallToolParams{Name: "source_status", Arguments: map[string]any{}})
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("call did not start")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("protocol cancellation did not reach operations")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("client blocked")
	}
}

func TestSharedDepthSchemaAndCLIParity(t *testing.T) {
	calls := 0
	fake := &clitest.Fake{Call: func(_ context.Context, name string, request any) (any, error) {
		calls++
		depth := request.(model.RelatedRequest).Depth
		if name != "related" || depth < 0 || depth > model.MaxRelatedDepth {
			t.Fatal(name, request)
		}
		return model.RelatedResult{}, nil
	}}
	cs := connect(t, true, fake)
	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range listed.Tools {
		if tool.Name != "source_related" {
			continue
		}
		found = true
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Minimum int `json:"minimum"`
				Maximum int `json:"maximum"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		depth, exists := schema.Properties["depth"]
		if !exists || depth.Minimum != 0 || depth.Maximum != model.MaxRelatedDepth {
			t.Fatalf("depth schema: %s", data)
		}
	}
	if !found {
		t.Fatal("related not advertised")
	}
	for _, depth := range []int{-1, 0, model.MaxRelatedDepth, model.MaxRelatedDepth + 1} {
		raw := fmt.Sprintf(`{"id":"node","depth":%d}`, depth)
		var out, stderr bytes.Buffer
		code := cli.Run(context.Background(), []string{"related", "--root=/repo", "--request", raw}, strings.NewReader(""), &out, &stderr,
			func(context.Context, cli.Config) (model.Operations, func() error, error) { return fake, nil, nil })
		result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "source_related", Arguments: json.RawMessage(raw)})
		if err != nil {
			t.Fatal(err)
		}
		invalid := depth < 0 || depth > model.MaxRelatedDepth
		expected := out.String()
		if invalid {
			expected = stderr.String()
		}
		if result.IsError != invalid || (code == 2) != invalid || strings.TrimSpace(expected) != result.Content[0].(*mcp.TextContent).Text {
			t.Fatalf("depth %d: exit %d, stdout=%s stderr=%s MCP=%+v", depth, code, out.String(), stderr.String(), result)
		}
	}
	if calls != 4 {
		t.Fatalf("invalid depth reached operations: calls=%d", calls)
	}
}
