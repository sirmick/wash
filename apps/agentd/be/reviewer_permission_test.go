package agentd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	p "github.com/sirmick/wash/internal/sourceproto"
)

// Exercise the final decision, including every fallback, rather than only the
// Source metadata helper. A failed trust check must not become a builtin read.
func TestReviewerFinalPermissionMatrix(t *testing.T) {
	old := hostedPolicy
	defer func() { hostedPolicy = old }()
	options := []acp.PermissionOption{{OptionID: "yes", Kind: acp.OptionAllowOnce}, {OptionID: "no", Kind: acp.OptionRejectOnce}}
	type testCase struct {
		name, agent string
		call        acp.ToolCall
		allow       bool
	}
	var cases []testCase
	codex := func(server, op, args string) acp.ToolCall {
		return acp.ToolCall{Kind: acp.ToolKindRead, Meta: json.RawMessage(`{"is_mcp_tool_call":true}`), RawInput: json.RawMessage(`{"server":"` + server + `","tool":"source_` + op + `","arguments":` + args + `}`)}
	}
	for _, agent := range []string{"codex", "claude"} {
		for _, op := range []string{"overview", "inspect", "search", "related", "history", "status", "scan", "open"} {
			tc := sourceTool(p.CallRequest{Operation: op, Arguments: json.RawMessage(`{}`)})
			if agent == "codex" {
				tc = codex("wash_source", op, `{}`)
			}
			for _, kind := range []string{acp.ToolKindRead, acp.ToolKindSearch, acp.ToolKindExecute} {
				tc.Kind = kind
				cases = append(cases, testCase{agent + "/source/" + op + "/" + kind, agent, tc, op != "scan" && op != "open"})
			}
		}
		enriched := sourceTool(p.CallRequest{Operation: "history", Arguments: json.RawMessage(`{"enrich":true}`)})
		if agent == "codex" {
			enriched = codex("wash_source", "history", `{"enrich":true}`)
		}
		enriched.Kind = acp.ToolKindRead
		cases = append(cases, testCase{agent + "/source/enrich", agent, enriched, false})
		foreign := sourceTool(p.CallRequest{Operation: "history", Arguments: json.RawMessage(`{}`)})
		foreign.Meta = json.RawMessage(strings.ReplaceAll(string(foreign.Meta), "wash_source", "foreign"))
		if agent == "codex" {
			foreign = codex("foreign", "history", `{}`)
		}
		for _, kind := range []string{acp.ToolKindRead, acp.ToolKindSearch} {
			foreign.Kind = kind
			cases = append(cases, testCase{agent + "/foreign/" + kind, agent, foreign, false})
		}
		for _, meta := range []string{"", `{}`, `{"trace_id":"builtin"}`, `{"is_mcp_tool_call":false}`, `{"claudeCode":{"toolName":"Read"}}`} {
			for _, kind := range []string{acp.ToolKindRead, acp.ToolKindSearch} {
				cases = append(cases, testCase{agent + "/builtin/" + kind + "/" + meta, agent, acp.ToolCall{Kind: kind, Meta: json.RawMessage(meta), RawInput: json.RawMessage(`{"file_path":"a.go"}`)}, true})
			}
		}
		for _, meta := range []string{
			`{"is_mcp_tool_call":true}`, `{"is_mcp_tool_call":"true"}`, `{"is_mcp_tool_call":null}`,
			`{"is_mcp_tool_call":true,"is_mcp_tool_call":false}`,
			`{"claudeCode":{"mcpServer":{}}}`, `{"claudeCode":{"mcpServer":null}}`,
			`{"unknownProvider":{"mcpServer":{"name":"foreign"}}}`,
			`{"unknownProvider":{"toolName":"mcp__foreign__read"}}`,
			`{"mcp":{"name":"foreign"}}`, `{"mcpServer":{"name":"foreign"}}`,
			`{"claudeCode":null}`, `{"claudeCode":[]}`, `{"claudeCode":{"toolName":42}}`, `{"claudeCode":{"toolName":null}}`, `null`, `[]`, `"invalid"`, `{"broken":`,
		} {
			cases = append(cases, testCase{agent + "/malformed-or-unknown/" + meta, agent, acp.ToolCall{Kind: acp.ToolKindRead, Meta: json.RawMessage(meta)}, false})
		}
		for _, meta := range []string{"", `{}`, `{"is_mcp_tool_call":false}`} {
			tc := codex("foreign", "history", `{}`)
			tc.Meta = json.RawMessage(meta)
			cases = append(cases, testCase{agent + "/unmarked-wrapper/" + meta, agent, tc, false})
		}
	}
	for _, tool := range []string{"workspace_get", "plan_get", "inbox_read", "member_update", "message_send", "assignment_update", "decision_request", "flash_message"} {
		cases = append(cases, testCase{"workspace/" + tool, "claude", washCall(tool, "dynamic"), true})
	}
	for _, tool := range []string{"workspace_end", "workspace_configure", "unknown"} {
		tc := washCall(tool, "dynamic")
		tc.Kind = acp.ToolKindRead
		cases = append(cases, testCase{"workspace/forbidden/" + tool, "claude", tc, false})
	}
	plugin := washCall("workspace_get", "plugin")
	plugin.Kind = acp.ToolKindRead
	cases = append(cases, testCase{"workspace/configured", "claude", plugin, false})
	mixed := sourceTool(p.CallRequest{Operation: "status", Arguments: json.RawMessage(`{}`)})
	mixed.Meta = json.RawMessage(strings.TrimSuffix(string(mixed.Meta), "}") + `,"unknownProvider":{"mcpServer":{"name":"foreign"}}}`)
	mixed.Kind = acp.ToolKindRead
	cases = append(cases, testCase{"source/conflicting-metadata", "claude", mixed, false})
	unmarked := codex("foreign", "history", `{}`)
	unmarked.Meta = nil
	unmarked.RawInput = json.RawMessage(`{"Server":"foreign","Tool":"source_history","arguments":{}}`)
	cases = append(cases, testCase{"codex/unmarked-case-variant", "codex", unmarked, false})
	for _, denied := range []bool{false, true} {
		policy := "allow"
		if denied {
			policy = "deny"
		}
		hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{Enabled: true, Default: policy} }
		for _, tc := range cases {
			t.Run(policy+"/"+tc.name, func(t *testing.T) {
				h := &hosted{agent: tc.agent, capability: "reviewer", yolo: true}
				h.sourceBound.Store(true)
				got, err := h.RequestPermission(context.Background(), acp.RequestPermissionRequest{ToolCall: tc.call, Options: options})
				want := "no"
				if tc.allow && !denied {
					want = "yes"
				}
				if err != nil || got.Outcome.OptionID != want {
					t.Fatalf("final decision=%+v error=%v, want %s", got, err, want)
				}
			})
		}
	}
}

func TestReviewerFinalPermissionRequiresInjectedSource(t *testing.T) {
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{Enabled: true, Default: "allow"} }
	defer func() { hostedPolicy = old }()
	for _, agent := range []string{"claude", "codex"} {
		h := &hosted{agent: agent, capability: "reviewer", yolo: true}
		tc := sourceTool(p.CallRequest{Operation: "status", Arguments: json.RawMessage(`{}`)})
		if agent == "codex" {
			tc = acp.ToolCall{Meta: json.RawMessage(`{"is_mcp_tool_call":true}`), RawInput: json.RawMessage(`{"server":"wash_source","tool":"source_status","arguments":{}}`)}
		}
		tc.Kind = acp.ToolKindRead
		got, err := h.RequestPermission(context.Background(), acp.RequestPermissionRequest{ToolCall: tc, Options: []acp.PermissionOption{{OptionID: "yes", Kind: acp.OptionAllowOnce}, {OptionID: "no", Kind: acp.OptionRejectOnce}}})
		if err != nil || got.Outcome.OptionID != "no" {
			t.Fatalf("%s unbound Source=%+v error=%v", agent, got, err)
		}
	}
}
