package agentd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sourcegraphd "github.com/sirmick/wash/apps/sourcegraphd/be"
	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// The pipe router supplies attestation; the service manager, worker, MCP server,
// SDK client and agentd HTTP proxy are real. No provider/inference is invoked.
func sourceSDKFixture(t *testing.T, m *sourcegraphd.Manager, root string) (*sdk.Conn, *sdk.Bus, func(agentproto.AgentStart) agentproto.AgentStarted) {
	t.Helper()
	pp := wiretest.NewPipePair()
	t.Cleanup(pp.Close)
	router := pp.EndB()
	connected := make(chan *sdk.Conn, 1)
	go func() {
		c, e := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: sdk.Manifest{ID: "com.wash.agentd"}})
		if e == nil {
			connected <- c
		}
	}()
	if _, e := router.ReadFrame(); e != nil {
		t.Fatal(e)
	}
	ack := wire.NewIdentityAck("agentd-fixture", 0)
	ack.Session = &wire.Session{Root: root, NativeContext: "fixture"}
	raw, _ := wire.EncodeCtrl(ack)
	if e := router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 0, Payload: raw}); e != nil {
		t.Fatal(e)
	}
	var conn *sdk.Conn
	select {
	case conn = <-connected:
	case <-time.After(time.Second):
		t.Fatal("SDK connect timeout")
	}
	t.Cleanup(func() { conn.Close() })
	bus := sdk.NewBus(conn)
	registerACPHandlers(bus, conn)
	replies := make(chan agentproto.AgentStarted, 8)
	go conn.Run(context.Background())
	go func() {
		for {
			f, e := router.ReadFrame()
			if e != nil {
				return
			}
			evt, e := wire.DecodeEvt(f.Payload)
			if e != nil {
				return
			}
			msg, ok := evt.(wire.EvtAppMsg)
			if !ok {
				continue
			}
			var kind struct {
				Kind string `json:"kind"`
			}
			json.Unmarshal(msg.Data, &kind)
			if kind.Kind == "agent_started" {
				var reply agentproto.AgentStarted
				json.Unmarshal(msg.Data, &reply)
				replies <- reply
				continue
			}
			if !strings.HasPrefix(kind.Kind, "source_") {
				continue
			}
			var req p.SDKRequest
			var envelope struct {
				RequestID string `json:"req_id"`
			}
			if json.Unmarshal(msg.Data, &req) != nil || json.Unmarshal(msg.Data, &envelope) != nil {
				return
			}
			out := m.Handle(sourcegraphd.Principal{Sender: wire.Sender{AppID: "com.wash.agentd", InstanceID: "agentd-fixture"}, Root: root, NativeContext: "fixture"}, req)
			data, _ := json.Marshal(out)
			var fields map[string]json.RawMessage
			json.Unmarshal(data, &fields)
			fields["req_id"], _ = json.Marshal(envelope.RequestID)
			data, _ = json.Marshal(fields)
			reply, _ := wire.EncodeEvt(wire.NewEvtAppMsgFrom(0, json.RawMessage(data), wire.Sender{AppID: "com.wash.sourcegraphd", InstanceID: "source-fixture"}))
			if router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 1, Payload: reply}) != nil {
				return
			}
		}
	}()
	return conn, bus, func(req agentproto.AgentStart) agentproto.AgentStarted {
		t.Helper()
		data, _ := json.Marshal(req)
		var fields map[string]any
		json.Unmarshal(data, &fields)
		fields["kind"] = "agent_start"
		frame, _ := wire.EncodeEvt(wire.NewEvtAppMsgFrom(0, fields, wire.Sender{AppID: "com.wash.ai", InstanceID: "launcher-fixture"}))
		if err := router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 1, Payload: frame}); err != nil {
			t.Fatal(err)
		}
		select {
		case reply := <-replies:
			return reply
		case <-time.After(15 * time.Second):
			t.Fatal("registered agent_start timed out")
			return agentproto.AgentStarted{}
		}
	}
}

type sourceMCPFixture struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Scanner
	seq int
}

func startSourceMCP(t *testing.T, h *hosted) *sourceMCPFixture {
	t.Helper()
	var serverCommand string
	var args, env []string
	for _, m := range h.mcp {
		if m.Name == sourceServerName {
			if serverCommand != "" {
				t.Fatal("duplicate Source injection")
			}
			serverCommand = m.Command
			args = m.Args
			for _, e := range m.Env {
				env = append(env, e.Name+"="+e.Value)
			}
		}
	}
	if serverCommand == "" || len(env) != 3 {
		t.Fatal("missing Source injection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, serverCommand, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Dir = h.cwd
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), p.MaxFrameBytes)
	f := &sourceMCPFixture{cmd: cmd, in: in, out: scanner}
	init := f.call(t, "initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "agentd-fixture", "version": "1"}})
	var hello struct {
		Instructions string `json:"instructions"`
	}
	if json.Unmarshal(init, &hello) != nil || !strings.Contains(hello.Instructions, "Source graph") || !strings.Contains(hello.Instructions, "source_search") {
		t.Fatal("injected MCP server omitted Source graph guidance")
	}
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return f
}
func (f *sourceMCPFixture) call(t *testing.T, method string, params any) json.RawMessage {
	t.Helper()
	f.seq++
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": f.seq, "method": method, "params": params})
	if _, e := fmt.Fprintln(f.in, string(raw)); e != nil {
		t.Fatal(e)
	}
	for f.out.Scan() {
		var r struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if e := json.Unmarshal(f.out.Bytes(), &r); e != nil {
			t.Fatal(e)
		}
		if r.ID == f.seq {
			if len(r.Error) > 0 {
				t.Fatalf("MCP %s: %s", method, r.Error)
			}
			return r.Result
		}
	}
	t.Fatal("MCP closed before response", f.out.Err())
	return nil
}
func (f *sourceMCPFixture) tool(t *testing.T, op string, args any) json.RawMessage {
	t.Helper()
	raw := f.call(t, "tools/call", map[string]any{"name": "source_" + op, "arguments": args})
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil || result.IsError || len(result.Content) != 1 {
		t.Fatalf("%s failed: %s", op, raw)
	}
	return json.RawMessage(result.Content[0].Text)
}
func TestSourceRealEngineWorktreeMCP(t *testing.T) {
	worker := os.Getenv("CODEINDEX_TEST_WORKER")
	if worker == "" {
		t.Skip("requires independently built CODEINDEX_TEST_WORKER")
	}
	withState(t, 0)
	withStateDir(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	bin := filepath.Join(base, "bin")
	os.Mkdir(bin, 0700)
	if e := os.Symlink(worker, filepath.Join(bin, "codeindex")); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := filepath.Join(base, "repo")
	os.Mkdir(repo, 0700)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("git: %v %s", e, out)
		}
	}
	git("init")
	os.WriteFile(filepath.Join(repo, "meaning.go"), []byte("package meaning\n// Meaning returns the answer.\nfunc Meaning() int { return 42 }\n"), 0600)
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "fixture")
	other := filepath.Join(base, "other")
	git("worktree", "add", "--detach", other)
	socketDir, e := os.MkdirTemp("/tmp", "wsrc-test-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(socketDir)
	state := filepath.Join(base, "service")
	var serviceTime atomic.Int64
	serviceTime.Store(time.Now().UnixNano())
	m, e := sourcegraphd.NewManager(sourcegraphd.ManagerOptions{Now: func() time.Time { return time.Unix(0, serviceTime.Load()) }, StateDir: state, SocketPath: filepath.Join(socketDir, "service.sock"), WorkerPath: worker})
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	serviceHTTP, e := m.ServeHTTP()
	if e != nil {
		t.Fatal(e)
	}
	defer serviceHTTP.Close()
	conn, bus, launchFromBus := sourceSDKFixture(t, m, base)
	socket := filepath.Join(socketDir, "agent.sock")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	s := &sourceService{tokens: map[string]*sourceGrant{}, socket: socket, bus: bus}
	server := &http.Server{Handler: http.HandlerFunc(s.serve)}
	go server.Serve(listener)
	defer server.Close()
	oldSources, oldWorkspaces := sources, workspaces
	sources = s
	workspaces = nil
	defer func() { sources = oldSources; workspaces = oldWorkspaces }()
	oldPolicy := hostedPolicy
	hostedPolicy = func() agentpolicy.Policy {
		return agentpolicy.Policy{Agents: map[string]agentpolicy.AgentConfig{"codex": {Command: os.Args[0], Args: []string{"-test.run=^TestSourceFakeACP$"}, Env: map[string]string{"WASH_SOURCE_FAKE_ACP": "1"}, MCPServers: []agentpolicy.MCPServer{{Name: "foreign", Command: "must-not-run"}}}}}
	}
	defer func() { hostedPolicy = oldPolicy }()
	var hosts []*hosted
	defer func() {
		for _, h := range hosts {
			h.retire()
		}
	}()
	makeHost := func(key, root, capability string) *hosted {
		t.Helper()
		var h *hosted
		var err error
		if capability == "" {
			reply := launchFromBus(agentproto.AgentStart{Agent: "codex", Cwd: root, ReqID: key})
			if reply.ReqID != key || reply.Error != "" {
				t.Fatalf("registered start: %+v", reply)
			}
			h = lookupHosted(reply.Key)
			if h == nil {
				t.Fatal("started host missing")
			}
		} else {
			h, err = startHostedCapability("codex", root, conn, sessionLaunch{capability: capability})
		}
		if err != nil {
			t.Fatal(err)
		}
		h.yolo = true
		if h.cwd != root || h.sourceUnavailable != "" {
			t.Fatal("host binding unavailable", h.cwd, h.sourceUnavailable)
		}
		hosts = append(hosts, h)
		return h
	}
	bad := launchFromBus(agentproto.AgentStart{Agent: "no-such-adapter", Cwd: repo, ReqID: "failed-launch"})
	if bad.ReqID != "failed-launch" || bad.Error == "" || bad.Key != "" {
		t.Fatalf("uncorrelated launch failure: %+v", bad)
	}

	var bindings []p.Binding
	var rootIDs []string
	var lastResumed *hosted
	for i, root := range []string{repo, other} {
		ordinary := makeHost(fmt.Sprintf("writer-%d", i), root, "")
		client := startSourceMCP(t, ordinary)
		ordinary.sessionReady.Store(true)
		unindexed := client.tool(t, "status", map[string]any{})
		if !bytes.Contains(unindexed, []byte(`"indexed":false`)) {
			t.Fatal("binding implicitly indexed", string(unindexed))
		}
		client.tool(t, "scan", map[string]any{"verify": true})
		status := client.tool(t, "status", map[string]any{})
		var evidence struct {
			Root struct {
				ID string `json:"id"`
			} `json:"root"`
			Revision json.RawMessage `json:"revision"`
		}
		if json.Unmarshal(status, &evidence) != nil || evidence.Root.ID == "" || len(evidence.Revision) == 0 {
			t.Fatal("missing root/revision", string(status))
		}
		rootIDs = append(rootIDs, evidence.Root.ID)
		if !bytes.Contains(status, []byte(root)) {
			t.Fatalf("wrong actual root: %s", status)
		}
		reviewer := makeHost(fmt.Sprintf("reviewer-%d", i), root, "reviewer")
		reader := startSourceMCP(t, reviewer)
		reviewer.sessionReady.Store(true)
		listed := reader.call(t, "tools/list", map[string]any{})
		var list struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		json.Unmarshal(listed, &list)
		names := []string{}
		for _, tool := range list.Tools {
			names = append(names, tool.Name)
		}
		sort.Strings(names)
		if !reflect.DeepEqual(names, []string{"source_history", "source_inspect", "source_overview", "source_related", "source_search", "source_status"}) {
			t.Fatal(names)
		}
		reader.tool(t, "status", map[string]any{})
		if i == 0 {
			child := filepath.Join(root, "child")
			if err := os.Mkdir(child, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(child, "child.go"), []byte("package child\nfunc ChildOnly() {}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			client.tool(t, "scan", map[string]any{"root": "child"})
			status := reader.tool(t, "status", map[string]any{"root": child})
			if !bytes.Contains(status, []byte(`"indexed":true`)) || !bytes.Contains(status, []byte(child)) {
				t.Fatal(string(status))
			}
			hits := client.tool(t, "search", map[string]any{"root": "child", "mode": "symbols", "text": "ChildOnly"})
			if !bytes.Contains(hits, []byte("ChildOnly")) {
				t.Fatal(string(hits))
			}
			if !bytes.Contains(client.tool(t, "status", map[string]any{}), evidence.Revision) {
				t.Fatal("child call changed parent binding")
			}
			if err := os.Symlink(other, filepath.Join(root, "escape")); err != nil {
				t.Fatal(err)
			}
			for _, outside := range []string{"../other", other, "escape", "escape/.git"} {
				raw := client.call(t, "tools/call", map[string]any{"name": "source_status", "arguments": map[string]any{"root": outside}})
				if !bytes.Contains(raw, []byte("invalid_argument")) {
					t.Fatalf("accepted %s: %s", outside, raw)
				}
			}
		}
		var token string
		var grant *sourceGrant
		s.mu.Lock()
		for k, g := range s.tokens {
			if g.h == reviewer {
				token, grant = k, g
			}
		}
		s.mu.Unlock()
		bindings = append(bindings, grant.binding)
		snapshot := func() [][]byte {
			a, _ := os.ReadFile(grant.binding.Index)
			b, _ := os.ReadFile(grant.binding.Index + "-wal")
			return [][]byte{a, b}
		}
		before := snapshot()
		reader.tool(t, "overview", map[string]any{})
		search := reader.tool(t, "search", map[string]any{"text": "Meaning", "mode": "symbols"})
		var hits struct {
			Hits []struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			} `json:"hits"`
		}
		json.Unmarshal(search, &hits)
		if len(hits.Hits) == 0 || hits.Hits[0].Kind != "symbol" {
			t.Fatal("no real search evidence", string(search))
		}
		reader.tool(t, "inspect", map[string]any{"id": hits.Hits[0].ID, "navigation": true})
		reader.tool(t, "related", map[string]any{"id": hits.Hits[0].ID, "direction": "both", "include_candidates": true})
		reader.tool(t, "history", map[string]any{})
		for _, op := range []string{"scan", "open", "history"} {
			body, _ := json.Marshal(p.CallRequest{BindingID: grant.binding.BindingID, Operation: op, Arguments: json.RawMessage(`{"enrich":true}`)})
			w := sourceRequest(s, "POST", "/source/call", string(body), token)
			if !strings.Contains(w.Body.String(), "unsupported") {
				t.Fatal("forged mutation", w.Body)
			}
		}
		for _, args := range []string{`{"root":"/wrong"}`, `{"index":"/wrong"}`, `{"read_only":false}`} {
			body, _ := json.Marshal(p.CallRequest{BindingID: grant.binding.BindingID, Operation: "status", Arguments: json.RawMessage(args)})
			w := sourceRequest(s, "POST", "/source/call", string(body), token)
			if !strings.Contains(w.Body.String(), "invalid_argument") {
				t.Fatal("forged binding arguments", w.Body)
			}
		}
		forged, _ := json.Marshal(p.CallRequest{BindingID: "other-binding", Operation: "status", Arguments: json.RawMessage(`{}`)})
		if w := sourceRequest(s, "POST", "/source/call", string(forged), token); !strings.Contains(w.Body.String(), "invalid_argument") {
			t.Fatal("cross binding allowed", w.Body)
		}
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("reviewer changed full SQLite database/WAL bytes")
		}
		reviewer.retire()
		if w := sourceRequest(s, "GET", "/source/binding?binding_id="+grant.binding.BindingID, "", token); w.Code != 401 {
			t.Fatal("revoked credential survived")
		}
		resumed, err := resumeHostedCapability("codex", root, reviewer.sessionID, conn, sessionLaunch{capability: "reviewer"})
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, resumed)
		lastResumed = resumed
		if resumed.cwd != root || !resumed.sourceBound.Load() {
			t.Fatal("resume lost binding")
		}
		s.mu.Lock()
		for newToken, g := range s.tokens {
			if g.h == resumed && (newToken == token || g.binding.BindingID == grant.binding.BindingID) {
				t.Error("resume reused capability")
			}
		}
		s.mu.Unlock()
		startSourceMCP(t, resumed).tool(t, "status", map[string]any{})

	}
	t.Run("internal_poll_timeout_preserves_committed_outcome", func(t *testing.T) {
		writer := hosts[0]
		s.mu.Lock()
		var grant *sourceGrant
		var token string
		for k, g := range s.tokens {
			if g.h == writer {
				grant = g
				token = k
			}
		}
		s.mu.Unlock()
		if grant == nil {
			t.Fatal("writer grant missing")
		}
		upstream := grant.client.Transport
		var submissions, cancels atomic.Int32
		var acceptedID atomic.Value
		grant.client.Transport = sourceRoundTrip(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Path, "/source/jobs/") {
				if strings.HasSuffix(r.URL.Path, "/cancel") {
					cancels.Add(1)
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			response, err := upstream.RoundTrip(r)
			if r.URL.Path == "/source/call" && err == nil {
				submissions.Add(1)
				body, readErr := io.ReadAll(response.Body)
				response.Body.Close()
				if readErr != nil {
					return nil, readErr
				}
				response.Body = io.NopCloser(bytes.NewReader(body))
				var accepted p.CallResponse
				if json.Unmarshal(body, &accepted) == nil && accepted.Job != nil {
					acceptedID.Store(accepted.Job.ID)
				}
			}
			return response, err
		})
		defer grant.client.CloseIdleConnections()
		client := startSourceMCP(t, writer)
		raw := client.call(t, "tools/call", map[string]any{"name": "source_scan", "arguments": map[string]any{"verify": true}})
		var result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &result) != nil || !result.IsError || len(result.Content) != 1 {
			t.Fatalf("expected timeout error: %s", raw)
		}
		var failure p.JobResponse
		if json.Unmarshal([]byte(result.Content[0].Text), &failure) != nil || failure.Error == nil || failure.Error.Code != "io_failure" || failure.Error.Retryable || !strings.Contains(failure.Error.Message, "outcome") {
			t.Fatalf("internal deadline misclassified: %s", raw)
		}
		if submissions.Load() != 1 || cancels.Load() != 0 || acceptedID.Load() == nil {
			t.Fatal("deadline caused replay/cancel or lost admission", submissions.Load(), cancels.Load())
		}
		job := m.Job(sourcegraphd.Principal{Sender: wire.Sender{AppID: AppID, InstanceID: "agentd-fixture"}, Root: base, NativeContext: "fixture"}, acceptedID.Load().(string), false)
		if job.Error != nil || job.Job == nil || job.Job.State != "succeeded" || len(job.Job.Result) == 0 {
			t.Fatalf("timeout changed published job: %+v", job)
		}
		if !s.live(token, grant) {
			t.Fatal("HTTP polling timeout ended live hosted actor")
		}
		if transport, ok := upstream.(*http.Transport); ok {
			transport.CloseIdleConnections()
		}
	})
	// The host token remains live, but the underlying sealed service grant
	// expires. It must surface host_unavailable rather than fall back locally.
	serviceTime.Add(int64(25 * time.Hour))
	s.mu.Lock()
	var expiredToken string
	var expiredBinding string
	for token, g := range s.tokens {
		if g.h == lastResumed {
			expiredToken = token
			expiredBinding = g.binding.BindingID
		}
	}
	s.mu.Unlock()
	expired := sourceRequest(s, "GET", "/source/binding?binding_id="+expiredBinding, "", expiredToken)
	if expired.Code != 401 || !strings.Contains(expired.Body.String(), "host_unavailable") {
		t.Fatal("expired service grant survived", expired.Body)
	}
	if rootIDs[0] == rootIDs[1] || bindings[0].Root == bindings[1].Root || bindings[0].Index == bindings[1].Index || bindings[0].BindingID == bindings[1].BindingID {
		t.Fatal("distinct real worktrees collapsed", bindings)
	}
}

// A free provider fixture speaks ACP only. During session/new and session/load
// it starts the actual injected codeindex MCP child and lists tools, exactly
// when a real provider first consumes the host's MCP configuration.
func TestSourceFakeACP(t *testing.T) {
	if os.Getenv("WASH_SOURCE_FAKE_ACP") != "1" {
		t.Skip("subprocess provider fixture")
	}
	decoder := json.NewDecoder(os.Stdin)
	for {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if decoder.Decode(&req) != nil {
			return
		}
		var result any = map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}, "agentInfo": map[string]string{"name": "fixture-acp", "version": "1"}}
		case "session/new", "session/load":
			var params acp.NewSessionRequest
			if json.Unmarshal(req.Params, &params) != nil {
				t.Fatal("invalid session params")
			}
			h := &hosted{cwd: params.Cwd, mcp: params.McpServers}
			mcp := startSourceMCP(t, h)
			listed := mcp.call(t, "tools/list", map[string]any{})
			var tools struct {
				Tools []json.RawMessage `json:"tools"`
			}
			json.Unmarshal(listed, &tools)
			if len(tools.Tools) == 6 && (len(params.McpServers) != 1 || params.McpServers[0].Name != sourceServerName) {
				t.Fatal("reviewer external MCP survived")
			}
			result = map[string]any{"sessionId": fmt.Sprintf("fixture-%d", os.Getpid())}
		}
		if len(req.ID) > 0 {
			json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
	}
}
