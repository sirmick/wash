package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
)

type sourceRoundTrip func(*http.Request) (*http.Response, error)

func (f sourceRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func sourceFixture(t *testing.T, reviewer bool) (*sourceService, *hosted, *int) {
	t.Helper()
	h := &hosted{key: "source-test", cwd: t.TempDir(), conn: &sdk.Conn{}}
	if reviewer {
		h.capability = "reviewer"
	}
	h.sessionReady.Store(true)
	h.sourceBound.Store(true)
	hostedMu.Lock()
	hostedAll[h.key] = h
	hostedMu.Unlock()
	t.Cleanup(func() { hostedMu.Lock(); delete(hostedAll, h.key); hostedMu.Unlock() })
	calls := new(int)
	g := &sourceGrant{h: h, binding: p.Binding{BindingID: "binding", Root: h.cwd, ReadOnly: reviewer}, credentials: p.Credentials{Token: "private-service-grant"}}
	g.client = &http.Client{Transport: sourceRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer private-service-grant" {
			t.Error("wrong forwarded credential")
		}
		*calls++
		w := httptest.NewRecorder()
		w.WriteString(`{"error":{"code":"stale_revision","message":"changed","retryable":false,"current_revision":"9007199254740993"}}`)
		return w.Result(), nil
	})}
	return &sourceService{tokens: map[string]*sourceGrant{"child": g}}, h, calls
}
func sourceRequest(s *sourceService, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.serve(w, r)
	return w
}
func TestSourceReviewerHostBoundary(t *testing.T) {
	s, h, calls := sourceFixture(t, true)
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{} }
	t.Cleanup(func() { hostedPolicy = old })
	for _, op := range []string{"overview", "inspect", "search", "related", "history", "status"} {
		body, _ := json.Marshal(p.CallRequest{BindingID: "binding", Operation: op, Arguments: json.RawMessage(`{}`)})
		w := sourceRequest(s, "POST", "/source/call", string(body), "child")
		if !strings.Contains(w.Body.String(), `"current_revision":"9007199254740993"`) {
			t.Fatalf("%s: %s", op, w.Body)
		}
	}
	if *calls != 6 {
		t.Fatal(*calls)
	}
	for _, body := range []string{
		`{"binding_id":"binding","operation":"scan","arguments":{}}`,
		`{"binding_id":"binding","operation":"open","arguments":{"directory":"."}}`,
		`{"binding_id":"binding","operation":"history","arguments":{"enrich":true}}`,
		`{"binding_id":"other","operation":"status","arguments":{}}`,
		`{"binding_id":"binding","operation":"status","arguments":{"root":"/wrong"}}`,
		`{"binding_id":"binding","operation":"status","arguments":{"index":"/wrong"}}`,
		`{"binding_id":"binding","operation":"history","arguments":{"enrich":true,"enrich":false}}`,
	} {
		w := sourceRequest(s, "POST", "/source/call", body, "child")
		if !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatal(w.Body)
		}
	}
	if *calls != 6 {
		t.Fatal("forged request reached service", *calls)
	}
	if w := sourceRequest(s, "GET", "/source/binding?binding_id=other", "", "child"); !strings.Contains(w.Body.String(), "invalid_argument") {
		t.Fatal(w.Body)
	}
	s.revoke(h)
	if w := sourceRequest(s, "GET", "/source/binding?binding_id=binding", "", "child"); w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestSourceLiveObjectAndRoot(t *testing.T) {
	for _, change := range []string{"root", "capability", "closing", "replacement"} {
		t.Run(change, func(t *testing.T) {
			s, h, calls := sourceFixture(t, true)
			switch change {
			case "root":
				h.cwd = t.TempDir()
			case "capability":
				h.capability = ""
			case "closing":
				h.closing.Store(true)
			case "replacement":
				hostedMu.Lock()
				hostedAll[h.key] = &hosted{key: h.key}
				hostedMu.Unlock()
			}
			if w := sourceRequest(s, "GET", "/source/binding?binding_id=binding", "", "child"); w.Code != 401 {
				t.Fatal(w.Code)
			}
			if *calls != 0 {
				t.Fatal("dead grant forwarded")
			}
		})
	}
}
func TestSourceReservationAndProviderMetadata(t *testing.T) {
	if reserveSource([]acp.McpServer{{Name: sourceServerName}}) == nil {
		t.Fatal("reserved name allowed")
	}
	h := &hosted{capability: "reviewer"}
	h.sourceBound.Store(true)
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{} }
	t.Cleanup(func() { hostedPolicy = old })
	tc := sourceTool(p.CallRequest{Operation: "status", Arguments: json.RawMessage(`{}`)})
	opts := []acp.PermissionOption{{OptionID: "yes", Kind: acp.OptionAllowOnce}, {OptionID: "no", Kind: acp.OptionRejectOnce}}
	answer := func(tc acp.ToolCall) string {
		r, e := h.RequestPermission(context.Background(), acp.RequestPermissionRequest{ToolCall: tc, Options: opts})
		if e != nil {
			t.Fatal(e)
		}
		return r.Outcome.OptionID
	}
	if answer(tc) != "yes" {
		t.Fatal("trusted read denied")
	}
	tc.Meta = json.RawMessage(strings.ReplaceAll(string(tc.Meta), "wash_source", "foreign"))
	tc.Kind = acp.ToolKindRead
	if answer(tc) != "no" {
		t.Fatal("foreign MCP read trusted")
	}
	tc = sourceTool(p.CallRequest{Operation: "history", Arguments: json.RawMessage(`{"enrich":true}`)})
	if answer(tc) != "no" {
		t.Fatal("enrichment permitted")
	}
}
func TestSourceExplicitDenyWins(t *testing.T) {
	s, h, calls := sourceFixture(t, false)
	h.yolo = true
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{Enabled: true, Default: "deny"} }
	t.Cleanup(func() { hostedPolicy = old })
	for _, op := range []string{"status", "scan", "open"} {
		body, _ := json.Marshal(p.CallRequest{BindingID: "binding", Operation: op, Arguments: json.RawMessage(`{}`)})
		if w := sourceRequest(s, "POST", "/source/call", string(body), "child"); !strings.Contains(w.Body.String(), "unsupported") {
			t.Fatal(w.Body)
		}
	}
	if *calls != 0 {
		t.Fatal("explicit denial bypassed")
	}
}

func TestSourceOrdinaryMutationUsesSessionApproval(t *testing.T) {
	s, h, calls := sourceFixture(t, false)
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{} }
	t.Cleanup(func() { hostedPolicy = old })
	h.yolo = true
	for _, op := range []string{"scan", "open", "history"} {
		args := json.RawMessage(`{}`)
		if op == "history" {
			args = json.RawMessage(`{"enrich":true}`)
		}
		body, _ := json.Marshal(p.CallRequest{BindingID: "binding", Operation: op, Arguments: args})
		sourceRequest(s, "POST", "/source/call", string(body), "child")
	}
	if *calls != 3 {
		t.Fatal("host auto approval did not reach service", *calls)
	}
	h.yolo = false
	// Disabling desktop prompts is an existing policy decision; Source must not
	// manufacture approval when that leaves no affirmative answer.
	no := false
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{Enabled: true, AskDesktop: &no} }
	body := `{"binding_id":"binding","operation":"scan","arguments":{}}`
	w := sourceRequest(s, "POST", "/source/call", body, "child")
	if !strings.Contains(w.Body.String(), "unsupported") || *calls != 3 {
		t.Fatal("unapproved mutation forwarded", w.Body)
	}
}
func TestSourceStartupOnlyAllowsBindingHandshake(t *testing.T) {
	s, h, calls := sourceFixture(t, true)
	h.sessionReady.Store(false)
	hostedMu.Lock()
	delete(hostedAll, h.key)
	hostedMu.Unlock()
	sourceRequest(s, "GET", "/source/binding?binding_id=binding", "", "child")
	if *calls != 1 {
		t.Fatal("pre-session binding handshake denied")
	}
	w := sourceRequest(s, "POST", "/source/call", `{"binding_id":"binding","operation":"status","arguments":{}}`, "child")
	if *calls != 1 || !strings.Contains(w.Body.String(), "host_unavailable") {
		t.Fatal("pre-session source operation allowed", w.Body)
	}
}

func TestSourceCodexPermissionMetadata(t *testing.T) {
	h := &hosted{agent: "codex", capability: "reviewer"}
	h.sourceBound.Store(true)
	old := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy { return agentpolicy.Policy{} }
	defer func() { hostedPolicy = old }()
	tc := acp.ToolCall{Kind: acp.ToolKindExecute, Meta: json.RawMessage(`{"is_mcp_tool_call":true}`), RawInput: json.RawMessage(`{"server":"wash_source","tool":"source_history","arguments":{}}`)}
	options := []acp.PermissionOption{{OptionID: "yes", Kind: acp.OptionAllowOnce}, {OptionID: "no", Kind: acp.OptionRejectOnce}}
	answer := func() string {
		r, e := h.RequestPermission(context.Background(), acp.RequestPermissionRequest{ToolCall: tc, Options: options})
		if e != nil {
			t.Fatal(e)
		}
		return r.Outcome.OptionID
	}
	if answer() != "yes" {
		t.Fatal("Codex MCP read not recognized")
	}
	hostedPolicy = func() agentpolicy.Policy {
		return agentpolicy.Policy{Enabled: true, Rules: []agentpolicy.Rule{{Match: "mcp__wash_source__source_history", Decision: "deny"}}}
	}
	if answer() != "no" {
		t.Fatal("Codex execute kind bypassed Source deny rule")
	}
	tc.RawInput = json.RawMessage(`{"server":"foreign","tool":"source_history","arguments":{}}`)
	tc.Kind = acp.ToolKindRead
	if _, ok := h.sourcePermissionCall(tc); ok {
		t.Fatal("foreign MCP promoted to Source")
	}
}
