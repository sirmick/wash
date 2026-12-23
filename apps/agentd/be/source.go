package agentd

// Source credentials exposed to providers are agentd capabilities, never the
// service grant. Every request rechecks the live hosted object and its policy.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

const sourceServerName = "wash_source"

type sourceGrant struct {
	h           *hosted
	binding     p.Binding
	credentials p.Credentials
	client      *http.Client
}
type sourceService struct {
	mu     sync.Mutex
	tokens map[string]*sourceGrant
	socket string
	bus    *sdk.Bus
}

var sources *sourceService

func startSources(bus *sdk.Bus) error {
	dir, err := sourceSocketDirectory()
	if err != nil {
		return err
	}
	socket := filepath.Join(dir, "source.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		l.Close()
		os.RemoveAll(dir)
		return err
	}
	s := &sourceService{tokens: map[string]*sourceGrant{}, socket: socket, bus: bus}
	server := &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	sources = s
	go server.Serve(l)
	sdk.OnTerminate(func() { server.Close(); os.RemoveAll(dir) })
	return nil
}

// The first installed candidate is authoritative. A broken selected artifact
// must not silently run a different binary found later on PATH.
func sourceExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	for _, candidate := range []string{filepath.Join(dir, "codeindex"), filepath.Join(filepath.Dir(dir), "codeindex")} {
		st, e := os.Stat(candidate)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
			return "", fmt.Errorf("Source executable is not executable: %s", candidate)
		}
		return candidate, nil
	}
	return exec.LookPath("codeindex")
}
func reserveSource(servers []acp.McpServer) error {
	for _, m := range servers {
		if m.Name == sourceServerName {
			return errors.New("reserved MCP server name: wash_source")
		}
	}
	return nil
}
func (s *sourceService) sdkCall(ctx context.Context, req p.SDKRequest) (p.SDKResponse, error) {
	var out p.SDKResponse
	if s.bus == nil {
		return out, errors.New("Source SDK unavailable")
	}
	req.ID = swarm.ID()
	payload, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	raw, err := sdk.RawCall(ctx, s.bus, wire.Recipient{AppID: "com.wash.sourcegraphd"}, req.Kind, payload)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err == nil && out.Error != nil {
		err = out.Error
	}
	return out, err
}
func (s *sourceService) inject(h *hosted) error {
	bin, err := sourceExecutable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.sdkCall(ctx, p.SDKRequest{Kind: "source_binding_provision", Provision: &p.ProvisionRequest{Root: h.cwd, OwnerSession: h.key, ReadOnly: h.capability == "reviewer"}})
	if err != nil {
		return err
	}
	if out.Binding == nil || out.Credentials == nil {
		return errors.New("Source provisioning returned no binding")
	}
	b, c := *out.Binding, *out.Credentials
	installed := false
	defer func() {
		if !installed && b.BindingID != "" {
			cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			_, _ = s.sdkCall(cleanup, p.SDKRequest{Kind: "source_binding_revoke", BindingID: b.BindingID})
		}
	}()

	if b.Root != h.cwd || b.ReadOnly != (h.capability == "reviewer") || b.BindingID == "" || c.BindingID != b.BindingID || c.Socket == "" || c.Token == "" {
		return errors.New("Source provisioning returned an incompatible binding")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	}}
	grant := &sourceGrant{h: h, binding: b, credentials: c, client: &http.Client{Transport: transport, Timeout: 30 * time.Second}}
	// Authenticate and check the service description before giving the provider
	// a bridge. This handshake performs no Source operation or implicit scan.
	request, err := http.NewRequestWithContext(ctx, "GET", "http://source/source/binding?binding_id="+url.QueryEscape(b.BindingID), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := grant.client.Do(request)
	if err != nil {
		transport.CloseIdleConnections()
		return errors.New("Source binding handshake unavailable")
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, p.MaxFrameBytes+1))
	response.Body.Close()
	var description p.BindingResponse
	if readErr != nil || len(raw) > p.MaxFrameBytes || json.Unmarshal(raw, &description) != nil || response.StatusCode != http.StatusOK || description.Error != nil || description.Binding == nil || *description.Binding != b || description.APIVersion != p.APIVersion || description.SchemaHash != p.SchemaHash {
		transport.CloseIdleConnections()
		return errors.New("Source binding handshake mismatch")
	}
	installed = true
	token := swarm.ID() + swarm.ID()
	s.mu.Lock()
	s.tokens[token] = grant
	h.sourceBound.Store(true)
	s.mu.Unlock()
	h.mcp = append(h.mcp, acp.McpServer{Name: sourceServerName, Command: bin, Args: []string{"serve", "--mcp", "--host", "wash"}, Env: []acp.EnvVar{{Name: "WASH_SOURCE_SOCKET", Value: s.socket}, {Name: "WASH_SOURCE_TOKEN", Value: token}, {Name: "WASH_SOURCE_BINDING", Value: b.BindingID}}})
	return nil
}
func (s *sourceService) revoke(h *hosted) {
	h.sourceBound.Store(false)
	var grants []*sourceGrant
	s.mu.Lock()
	for token, g := range s.tokens {
		if g.h == h {
			delete(s.tokens, token)
			grants = append(grants, g)
		}
	}
	s.mu.Unlock()
	for _, g := range grants {
		g.client.CloseIdleConnections()
		go func(g *sourceGrant) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = s.sdkCall(ctx, p.SDKRequest{Kind: "source_binding_revoke", BindingID: g.binding.BindingID})
		}(g)
	}
}
func (s *sourceService) live(token string, g *sourceGrant) bool {
	s.mu.Lock()
	same := s.tokens[token] == g
	s.mu.Unlock()
	if !same || g.h.closing.Load() || g.h.cwd != g.binding.Root || (g.h.capability == "reviewer") != g.binding.ReadOnly || (g.h.sessionReady.Load() && lookupHosted(g.h.key) != g.h) {
		return false
	}
	if g.h.conn == nil {
		return false
	}
	select {
	case <-g.h.conn.Done():
		return false
	default:
		return true
	}
}
func sourceError(code, message string) p.JobResponse {
	return p.JobResponse{Error: &p.APIError{Code: code, Message: message}}
}
func (s *sourceService) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	respond := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	g := s.tokens[token]
	s.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || g == nil || !s.live(token, g) {
		w.WriteHeader(401)
		respond(sourceError("host_unavailable", "Source session expired or revoked"))
		return
	}
	var body []byte
	switch {
	case r.Method == "GET" && r.URL.Path == "/source/binding":
		q, err := parseSourceSelector(r)
		if err != nil || q != g.binding.BindingID {
			respond(sourceError("invalid_argument", "Source binding does not match session"))
			return
		}
	case r.Method == "POST" && r.URL.Path == "/source/call":
		if !g.h.sessionReady.Load() {
			respond(sourceError("host_unavailable", "Source session is not ready"))
			return
		}
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, p.MaxFrameBytes+1))
		if err != nil || len(body) > p.MaxFrameBytes || sourceUniqueJSON(body) != nil {
			respond(sourceError("invalid_argument", "invalid Source call"))
			return
		}
		var call p.CallRequest
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if dec.Decode(&call) != nil || dec.Decode(new(any)) != io.EOF || call.BindingID != g.binding.BindingID {
			respond(sourceError("invalid_argument", "invalid Source binding or call"))
			return
		}
		// DecodeFrame checks duplicates and lossless JSON as well as the envelope.
		framed, _ := json.Marshal(p.Frame{V: p.Version, Type: "call", ID: "host", Operation: call.Operation, Arguments: call.Arguments})
		if _, err = p.DecodeFrame(framed); err != nil {
			respond(sourceError("invalid_argument", "invalid Source arguments"))
			return
		}
		var args map[string]json.RawMessage
		if json.Unmarshal(call.Arguments, &args) != nil {
			respond(sourceError("invalid_argument", "invalid Source arguments"))
			return
		}
		if raw, ok := args["root"]; ok {
			var root string
			if json.Unmarshal(raw, &root) != nil || root != g.binding.Root {
				respond(sourceError("invalid_argument", "Source root does not match session"))
				return
			}
		}
		for _, key := range []string{"index", "read_only", "native_context", "socket", "binding_id"} {
			if _, ok := args[key]; ok {
				respond(sourceError("invalid_argument", "Source binding is host-owned"))
				return
			}
		}
		read := sourceRead(call.Operation, call.Arguments)
		if g.binding.ReadOnly && !read {
			respond(sourceError("unsupported", "reviewer Source access permits only six read operations"))
			return
		}
		if !sourceKnown(call.Operation) {
			respond(sourceError("invalid_argument", "unknown Source operation"))
			return
		}
		if !g.h.authorizeSource(r.Context(), call, read) {
			respond(sourceError("unsupported", "Source operation denied by session policy"))
			return
		}
	case strings.HasPrefix(r.URL.Path, "/source/jobs/"):
		id := strings.TrimPrefix(r.URL.Path, "/source/jobs/")
		cancel := strings.HasSuffix(id, "/cancel")
		if cancel {
			id = strings.TrimSuffix(id, "/cancel")
		}
		if id == "" || strings.Contains(id, "/") || r.URL.RawQuery != "" || (cancel && r.Method != "POST") || (!cancel && r.Method != "GET") {
			respond(sourceError("invalid_argument", "invalid Source job request"))
			return
		}
	default:
		w.WriteHeader(404)
		respond(sourceError("invalid_argument", "unknown Source endpoint"))
		return
	}
	if !s.live(token, g) {
		respond(sourceError("host_unavailable", "Source session expired or revoked"))
		return
	}
	// Forward only the fixed grant, never caller-selected headers or credentials.
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "http://source"+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		respond(sourceError("invalid_argument", "invalid Source request"))
		return
	}
	req.Header.Set("Authorization", "Bearer "+g.credentials.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := g.client.Do(req)
	if err != nil {
		respond(sourceError("io_failure", "Source transport unavailable; operation outcome may be unknown"))
		return
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, p.MaxFrameBytes+1))
	if err != nil || len(raw) > p.MaxFrameBytes || !json.Valid(raw) {
		respond(sourceError("io_failure", "invalid Source transport response; operation outcome may be unknown"))
		return
	}
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(raw)
}
func parseSourceSelector(r *http.Request) (string, error) {
	q := r.URL.Query()
	if len(q) != 1 || len(q["binding_id"]) != 1 {
		return "", errors.New("invalid selector")
	}
	return q.Get("binding_id"), nil
}
func sourceRead(op string, args json.RawMessage) bool {
	switch op {
	case "overview", "inspect", "search", "related", "status":
		return true
	case "history":
		var a struct {
			Enrich bool `json:"enrich"`
		}
		return json.Unmarshal(args, &a) == nil && !a.Enrich
	}
	return false
}
func sourceKnown(op string) bool {
	return sourceRead(op, json.RawMessage(`{}`)) || op == "scan" || op == "open"
}
func sourceTool(call p.CallRequest) acp.ToolCall {
	meta, _ := json.Marshal(map[string]any{"claudeCode": map[string]any{"toolName": "mcp__wash_source__source_" + call.Operation, "mcpServer": map[string]string{"name": sourceServerName, "source": "dynamic"}}})
	return acp.ToolCall{Kind: "other", Title: "Source " + call.Operation, RawInput: call.Arguments, Meta: meta}
}
func (h *hosted) authorizeSource(ctx context.Context, call p.CallRequest, read bool) bool {
	tc := sourceTool(call)
	_, _, wp := workspaceApprovalPolicy(h.sessionID)
	decision, _ := decideWithWorkspace(hostedPolicy(), wp, toolRequest(tc, h.cwd))
	if decision.Decision == agentpolicy.DecisionDeny {
		return false
	}
	if read {
		return true
	}
	res, err := h.RequestPermission(context.WithValue(ctx, sourceAuthorizationKey{}, true), acp.RequestPermissionRequest{SessionID: h.sessionID, ToolCall: tc, Options: []acp.PermissionOption{{OptionID: "allow", Kind: acp.OptionAllowOnce}, {OptionID: "deny", Kind: acp.OptionRejectOnce}}})
	return err == nil && res.Outcome.Outcome == acp.OutcomeSelected && res.Outcome.OptionID == "allow"
}

// Provider approval authorizes dispatch to our bridge. The bridge itself checks
// policy and asks once for mutations, including direct HTTP calls.
type sourceAuthorizationKey struct{}

func (h *hosted) sourcePermissionCall(tc acp.ToolCall) (p.CallRequest, bool) {
	if !h.sourceBound.Load() {
		return p.CallRequest{}, false
	}
	meta, ok := claudeToolMeta(tc)
	const prefix = "mcp__wash_source__source_"
	if ok && meta.Server.Name == sourceServerName && meta.Server.Source == "dynamic" && strings.HasPrefix(meta.Tool, prefix) {
		op := strings.TrimPrefix(meta.Tool, prefix)
		args := tc.RawInput
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		return p.CallRequest{Operation: op, Arguments: args}, sourceKnown(op)
	}
	// Codex ACP's recorded wire uses an explicit MCP marker and a wrapped
	// server/tool/arguments input. Do not infer trust from kind=read/execute.
	// This server name is reserved before any user MCP is supplied to ACP.
	if h.agent == "codex" {
		var marker struct {
			MCP bool `json:"is_mcp_tool_call"`
		}
		var input struct {
			Server    string          `json:"server"`
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(tc.Meta, &marker) == nil && marker.MCP && json.Unmarshal(tc.RawInput, &input) == nil && input.Server == sourceServerName && strings.HasPrefix(input.Tool, "source_") {
			op := strings.TrimPrefix(input.Tool, "source_")
			return p.CallRequest{Operation: op, Arguments: input.Arguments}, sourceKnown(op)
		}
	}
	return p.CallRequest{}, false
}

// Validate transport JSON before interpreting authority-bearing fields. Decoding
// into a map alone would hide duplicate keys from the host's policy checks.
func sourceUniqueJSON(raw []byte) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func() error
	value = func() error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return e
				}
				name, ok := k.(string)
				if !ok || seen[name] {
					return errors.New("duplicate JSON key")
				}
				seen[name] = true
				if e = value(); e != nil {
					return e
				}
			}
		case '[':
			for d.More() {
				if e := value(); e != nil {
					return e
				}
			}
		default:
			return errors.New("invalid JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

// Unix socket addresses are bounded (typically 108 bytes). Managed worktree
// TMPDIR paths may already consume that budget; keep the capability socket in
// a fresh private short directory in that case.
func sourceSocketDirectory() (string, error) {
	base := os.TempDir()
	if len(filepath.Join(base, "wash-source-agent-0123456789", "source.sock")) >= 104 {
		base = "/tmp"
	}
	return os.MkdirTemp(base, "wash-source-agent-")
}
