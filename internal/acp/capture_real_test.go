package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Wire capture against a REAL adapter (docs/AGENT_APP.md §6).
//
// Runs one adapter through a fixed list of scenarios and saves every frame,
// both directions, as JSONL under testdata/wire/<label>-<version>/. The
// captures are what the per-adapter unit tests replay, so a new adapter
// release shows up as a diff against the last capture instead of as a
// broken session. Skipped unless told what to run; it spends a few cents of
// the provider's money per adapter. tools/acp-capture/capture.sh sets up
// each adapter the way agentd launches it:
//
//	tools/acp-capture/capture.sh codex-openrouter
//
// By hand:
//
//	WASH_ACP_ADAPTER='npx --yes opencode-ai acp' WASH_ACP_CAPTURE_LABEL=opencode-openrouter \
//	WASH_ACP_SET='model=openrouter/deepseek/deepseek-v4.1-flash' \
//	go test ./internal/acp/ -run CaptureAgainstRealAdapter -v
//
// WASH_ACP_CAPTURE_SCENARIOS limits the run (comma-separated names below);
// WASH_ACP_SET is `id=value;id=value`, config options applied in order after
// every session/new and session/load, as agentd applies a slot's settings.
func TestCaptureAgainstRealAdapter(t *testing.T) {
	cmdline, label := os.Getenv("WASH_ACP_ADAPTER"), os.Getenv("WASH_ACP_CAPTURE_LABEL")
	if cmdline == "" || label == "" {
		t.Skip("set WASH_ACP_ADAPTER and WASH_ACP_CAPTURE_LABEL to capture a real adapter's wire")
	}
	only := map[string]bool{}
	for _, s := range strings.Split(os.Getenv("WASH_ACP_CAPTURE_SCENARIOS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			only[s] = true
		}
	}
	out := os.Getenv("WASH_ACP_CAPTURE_DIR")
	if out == "" {
		out = filepath.Join("testdata", "wire")
	}
	for _, sc := range captureScenarios {
		if len(only) > 0 && !only[sc.name] {
			continue
		}
		t.Run(sc.name, func(t *testing.T) {
			run := newCaptureRun(t, cmdline)
			err := sc.run(run)
			run.stop()
			if err != nil {
				run.rec.note("error", err.Error())
				t.Errorf("%s: %v", sc.name, err)
			}
			dir := filepath.Join(out, label+"-"+run.version)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, sc.name+".jsonl")
			if err := os.WriteFile(path, run.rec.jsonl(run.redactions()), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Logf("wrote %s (%d frames)", path, run.rec.len())
		})
	}
}

// captureScenarios: each one settles a question the audit left open.
var captureScenarios = []struct {
	name string
	run  func(*captureRun) error
}{
	// The handshake and the settings block, with no prompt: what models,
	// modes and options the adapter reports, and in which shape.
	{"handshake", func(r *captureRun) error { _, err := r.open(); return err }},
	// One plain turn: message chunks and usage (used, size, cost).
	{"reply", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("Reply with the single word: ok"))
	}},
	// A shell command that should ask: the execute permission's rawInput
	// (is `command` a string or an argv list?) and whether terminal/* is used.
	{"shell", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("Use your shell tool to run exactly this command: `touch probe-shell.txt && echo created`. Then reply with the single word: done"))
	}},
	// A file edit: the edit permission's shape and whether fs/* is used.
	{"edit", func(r *captureRun) error {
		if err := os.WriteFile(filepath.Join(r.cwd, "notes.txt"), []byte("I like apple pie.\n"), 0o644); err != nil {
			return err
		}
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("In notes.txt, replace the word apple with pear using your file editing tool. Then reply with the single word: done"))
	}},
	// MCP calls, to a server named like Wash's own and to an ordinary one:
	// the tool call's kind, title and _meta, which decide whether
	// coordination calls are auto-approved and what "Always allow" writes.
	{"mcp", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("Call the wash_workspace server's workspace_get tool once, then the probe server's echo tool once with text \"hi\". Then reply with the single word: done. Do not use any other tools."))
	}},
	// An image block: accepted, refused, or silently ignored by a text-only model.
	{"image", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("What colour is this image? Answer in one word."), Image("image/png", redSquare()))
	}},
	// A plan update, which the transcript does not render yet.
	{"plan", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		return r.prompt(sid, Text("Using your plan or todo tool, record a three-step plan for adding a README.md to this folder. Do not carry it out and do not create any file. Then reply with the single word: planned"))
	}},
	// Every select option set to another of its values, effort last, as a
	// launch applies a slot: which ids and categories exist, and what moves.
	{"config", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		for _, o := range r.configs {
			if o.Category == "model" || len(o.Options) < 2 {
				continue
			}
			v := o.Options[0].Value
			if v == o.CurrentValue {
				v = o.Options[1].Value
			}
			if _, err := r.client.SetConfigOption(r.ctx, sid, o.ID, v); err != nil {
				r.rec.note("set_config_failed", o.ID+"="+v+": "+err.Error())
			}
		}
		return nil
	}},
	// Stop mid-turn: the stopReason and how long the adapter takes to end it.
	{"cancel", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		go func() {
			select {
			case <-r.h.firstChunk:
			case <-time.After(20 * time.Second):
			}
			r.rec.note("cancel", "sending session/cancel")
			_ = r.client.Cancel(sid)
		}()
		return r.prompt(sid, Text("Count from 1 to 300, one number per line, with no other text."))
	}},
	// Resume as agentd does it: a new adapter process, then session/load.
	{"load", func(r *captureRun) error {
		sid, err := r.open()
		if err != nil {
			return err
		}
		if err := r.prompt(sid, Text("Remember the word kumquat. Reply with the single word: ok")); err != nil {
			return err
		}
		r.restart()
		if _, err := r.init(); err != nil {
			return err
		}
		res, err := r.client.LoadSession(r.ctx, sid, r.cwd, r.mcp())
		if err != nil {
			return fmt.Errorf("session/load: %w", err)
		}
		r.configs = res.ConfigOptions
		r.applySet(sid)
		return r.prompt(sid, Text("Which word did I ask you to remember? Answer in one word."))
	}},
}

// captureRun is one scenario's adapter process, scratch folder and recording.
type captureRun struct {
	t       *testing.T
	cmdline string
	cwd     string
	ctx     context.Context
	cancel  context.CancelFunc
	rec     *wireRecorder
	h       *captureHandler
	cmd     *exec.Cmd
	client  *Client
	version string
	configs []ConfigOption
}

func newCaptureRun(t *testing.T, cmdline string) *captureRun {
	cwd := t.TempDir()
	// Some adapters treat a folder outside a repository as untrusted.
	_ = exec.Command("git", "-C", cwd, "init", "-q").Run()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	r := &captureRun{t: t, cmdline: cmdline, cwd: cwd, ctx: ctx, cancel: cancel, rec: &wireRecorder{start: time.Now()}}
	r.h = &captureHandler{run: r, terms: map[string]*captureTerm{}, firstChunk: make(chan struct{})}
	r.start()
	return r
}

func (r *captureRun) start() {
	f := strings.Fields(r.cmdline)
	r.cmd = exec.Command(f[0], f[1:]...)
	r.cmd.Dir = r.cwd
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := r.cmd.StdinPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	stdout, err := r.cmd.StdoutPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	stderr, err := r.cmd.StderrPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.cmd.Start(); err != nil {
		r.t.Fatalf("cannot start %q: %v", r.cmdline, err)
	}
	go func() {
		b, _ := io.ReadAll(stderr)
		if len(b) > 0 {
			r.rec.note("stderr", string(b))
		}
	}()
	r.client = NewClient(r.rec.reader(stdout), r.rec.writer(stdin), r.h)
}

func (r *captureRun) stop() {
	if r.cmd != nil && r.cmd.Process != nil {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		_ = r.cmd.Wait()
	}
}

// restart replaces the adapter process, keeping the folder and recording.
func (r *captureRun) restart() {
	r.stop()
	r.rec.note("restart", "new adapter process")
	r.start()
}

// init is the handshake with the capabilities agentd advertises
// (apps/agentd/be/adapters.go), so the adapter behaves as it does under wash.
func (r *captureRun) init() (InitializeResponse, error) {
	res, err := r.client.Initialize(r.ctx, ClientCapabilities{
		Fs:          FsCapability{ReadTextFile: true, WriteTextFile: true},
		Terminal:    true,
		Elicitation: &ElicitationCapabilities{Form: &struct{}{}},
	}, Implementation{Name: "wash", Title: "wash", Version: "capture"})
	if err != nil {
		return res, fmt.Errorf("initialize: %w", err)
	}
	r.version = res.AgentInfo.Version
	if r.version == "" {
		r.version = "unknown"
	}
	return res, nil
}

// open is initialize and session/new, then WASH_ACP_SET.
func (r *captureRun) open() (string, error) {
	if _, err := r.init(); err != nil {
		return "", err
	}
	res, err := r.client.NewSession(r.ctx, r.cwd, r.mcp())
	if err != nil {
		return "", fmt.Errorf("session/new: %w", err)
	}
	r.configs = res.ConfigOptions
	r.applySet(res.SessionID)
	return res.SessionID, nil
}

func (r *captureRun) applySet(sid string) {
	for _, kv := range strings.Split(os.Getenv("WASH_ACP_SET"), ";") {
		id, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if !ok {
			continue
		}
		res, err := r.client.SetConfigOption(r.ctx, sid, id, v)
		if err != nil {
			r.rec.note("set_config_failed", id+"="+v+": "+err.Error())
			continue
		}
		if len(res.ConfigOptions) > 0 {
			r.configs = res.ConfigOptions
		}
	}
}

func (r *captureRun) prompt(sid string, blocks ...ContentBlock) error {
	_, err := r.client.Prompt(r.ctx, sid, blocks...)
	if err != nil {
		return fmt.Errorf("session/prompt: %w", err)
	}
	return nil
}

// mcp is two stdio servers, both this test binary: one named like Wash's own
// coordination server, one ordinary.
func (r *captureRun) mcp() []McpServer {
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	server := func(name string) McpServer {
		return McpServer{Name: name, Command: self, Args: []string{"-test.run=^TestCaptureMCPServer$"},
			Env: []EnvVar{{Name: "WASH_ACP_CAPTURE_MCP", Value: name}}}
	}
	return []McpServer{server("wash_workspace"), server("probe")}
}

// redactions are the strings a capture must not carry: the scratch folder
// (so captures diff cleanly), home, and any key in the environment.
func (r *captureRun) redactions() [][2]string {
	out := [][2]string{{r.cwd, "$CWD"}}
	if self, err := os.Executable(); err == nil {
		out = append(out, [2]string{self, "$MCP_SERVER"})
	}
	for _, k := range []string{"OPENROUTER_API_KEY", "OPENAI_API_KEY", "CODEX_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		if v := os.Getenv(k); len(v) >= 8 {
			out = append(out, [2]string{v, "$" + k})
		}
	}
	if home, _ := os.UserHomeDir(); home != "" {
		out = append(out, [2]string{home, "$HOME"})
	}
	return out
}

// captureHandler answers the adapter as a person who allows everything once
// would, so each turn runs to its end and every follow-on frame is recorded.
type captureHandler struct {
	run        *captureRun
	mu         sync.Mutex
	terms      map[string]*captureTerm
	seq        int
	chunkOnce  sync.Once
	firstChunk chan struct{}
}

func (h *captureHandler) RequestPermission(_ context.Context, req RequestPermissionRequest) (RequestPermissionResponse, error) {
	for _, o := range req.Options {
		if o.Kind == "allow_once" {
			return Selected(o.OptionID), nil
		}
	}
	for _, o := range req.Options {
		if strings.HasPrefix(o.Kind, "allow") {
			return Selected(o.OptionID), nil
		}
	}
	return Cancelled(), nil
}

func (h *captureHandler) SessionUpdate(_ context.Context, n SessionNotification) {
	if n.Update.SessionUpdate == "agent_message_chunk" {
		h.chunkOnce.Do(func() { close(h.firstChunk) })
	}
}

func (h *captureHandler) Elicit(context.Context, ElicitRequest) (ElicitResponse, error) {
	return ElicitResponse{Action: "decline"}, nil
}

// inside keeps the adapter's fs/* calls to the scratch folder.
func (h *captureHandler) inside(p string) error {
	rel, err := filepath.Rel(h.run.cwd, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("%s is outside the session folder", p)
	}
	return nil
}

func (h *captureHandler) ReadTextFile(_ context.Context, req ReadTextFileRequest) (ReadTextFileResponse, error) {
	if err := h.inside(req.Path); err != nil {
		return ReadTextFileResponse{}, err
	}
	b, err := os.ReadFile(req.Path)
	return ReadTextFileResponse{Content: string(b)}, err
}

func (h *captureHandler) WriteTextFile(_ context.Context, req WriteTextFileRequest) error {
	if err := h.inside(req.Path); err != nil {
		return err
	}
	return os.WriteFile(req.Path, []byte(req.Content), 0o644)
}

type captureTerm struct {
	out  bytes.Buffer
	done chan struct{}
	code int
}

func (h *captureHandler) CreateTerminal(_ context.Context, req CreateTerminalRequest) (CreateTerminalResponse, error) {
	cmd := exec.Command(req.Command, req.Args...)
	cmd.Dir = h.run.cwd
	if req.Cwd != "" {
		if err := h.inside(req.Cwd); err != nil {
			return CreateTerminalResponse{}, err
		}
		cmd.Dir = req.Cwd
	}
	term := &captureTerm{done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = &term.out, &term.out
	if err := cmd.Start(); err != nil {
		return CreateTerminalResponse{}, err
	}
	h.mu.Lock()
	h.seq++
	id := fmt.Sprintf("term-%d", h.seq)
	h.terms[id] = term
	h.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		term.code = cmd.ProcessState.ExitCode()
		close(term.done)
	}()
	return CreateTerminalResponse{TerminalID: id}, nil
}

func (h *captureHandler) term(ref TerminalRef) (*captureTerm, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.terms[ref.TerminalID]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("no terminal %s", ref.TerminalID)
}

func (h *captureHandler) TerminalOutput(_ context.Context, ref TerminalRef) (TerminalOutputResponse, error) {
	t, err := h.term(ref)
	if err != nil {
		return TerminalOutputResponse{}, err
	}
	res := TerminalOutputResponse{}
	select {
	case <-t.done:
		code := t.code
		res.ExitStatus = &ExitStatus{ExitCode: &code}
	default:
	}
	res.Output = t.out.String()
	return res, nil
}

func (h *captureHandler) WaitForExit(ctx context.Context, ref TerminalRef) (ExitStatus, error) {
	t, err := h.term(ref)
	if err != nil {
		return ExitStatus{}, err
	}
	select {
	case <-t.done:
		code := t.code
		return ExitStatus{ExitCode: &code}, nil
	case <-ctx.Done():
		return ExitStatus{}, ctx.Err()
	}
}

func (h *captureHandler) KillTerminal(context.Context, TerminalRef) error    { return nil }
func (h *captureHandler) ReleaseTerminal(context.Context, TerminalRef) error { return nil }

// wireRecorder keeps every frame in the order it crossed the wire.
type wireRecorder struct {
	mu     sync.Mutex
	start  time.Time
	frames []wireFrame
}

type wireFrame struct {
	// Dir is "in" (agent→wash), "out" (wash→agent) or "note" (the harness).
	Dir   string          `json:"dir"`
	MS    int64           `json:"ms"`
	Frame json.RawMessage `json:"frame,omitempty"`
	Kind  string          `json:"kind,omitempty"`
	Text  string          `json:"text,omitempty"`
}

func (w *wireRecorder) add(f wireFrame) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f.MS = time.Since(w.start).Milliseconds()
	w.frames = append(w.frames, f)
}

func (w *wireRecorder) line(dir string, b []byte) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return
	}
	if !json.Valid(b) {
		w.add(wireFrame{Dir: "note", Kind: "non_json_" + dir, Text: string(b)})
		return
	}
	w.add(wireFrame{Dir: dir, Frame: append(json.RawMessage(nil), b...)})
}

func (w *wireRecorder) note(kind, text string) { w.add(wireFrame{Dir: "note", Kind: kind, Text: text}) }

func (w *wireRecorder) len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.frames)
}

// reader records each newline-delimited frame as the client reads it.
func (w *wireRecorder) reader(r io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		for sc.Scan() {
			w.line("in", sc.Bytes())
			if _, err := pw.Write(append(sc.Bytes(), '\n')); err != nil {
				return
			}
		}
		pw.CloseWithError(sc.Err())
	}()
	return pr
}

type recWriter struct {
	w   io.Writer
	rec *wireRecorder
}

func (x recWriter) Write(p []byte) (int, error) {
	for _, l := range bytes.Split(p, []byte("\n")) {
		x.rec.line("out", l)
	}
	return x.w.Write(p)
}

func (w *wireRecorder) writer(wr io.Writer) io.Writer { return recWriter{w: wr, rec: w} }

var emailRE = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

func (w *wireRecorder) jsonl(redact [][2]string) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	var buf bytes.Buffer
	for _, f := range w.frames {
		b, _ := json.Marshal(f)
		s := string(b)
		for _, r := range redact {
			// Both the raw string and its JSON-escaped form, since frames
			// are nested JSON.
			esc, _ := json.Marshal(r[0])
			s = strings.ReplaceAll(s, strings.Trim(string(esc), `"`), r[1])
			s = strings.ReplaceAll(s, r[0], r[1])
		}
		// An adapter on a personal login reports the account (Codex's
		// auth/status_update carries the ChatGPT email), so no address
		// survives into a capture.
		s = emailRE.ReplaceAllString(s, "$$EMAIL")
		buf.WriteString(s)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// redSquare is a 16×16 solid red PNG, base64.
func redSquare() string {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// TestCaptureMCPServer is not a test: it is the stdio MCP server the capture
// hands the adapter, run as this test binary with WASH_ACP_CAPTURE_MCP set to
// the server's name. wash_workspace offers workspace_get; probe offers echo.
func TestCaptureMCPServer(t *testing.T) {
	name := os.Getenv("WASH_ACP_CAPTURE_MCP")
	if name == "" {
		t.Skip("run by the capture as an MCP server")
	}
	tool := map[string]any{"name": "echo", "description": "Echo the given text back.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}}}
	if name == "wash_workspace" {
		tool = map[string]any{"name": "workspace_get", "description": "Read the workspace's state.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}
	}
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ProtocolVersion string         `json:"protocolVersion"`
				Arguments       map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue // a notification
		}
		var result any
		switch req.Method {
		case "initialize":
			v := req.Params.ProtocolVersion
			if v == "" {
				v = "2025-06-18"
			}
			result = map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": name, "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{tool}}
		case "tools/call":
			text := `{"probe":"wash-workspace-ok"}`
			if name == "probe" {
				text = fmt.Sprint(req.Params.Arguments["text"])
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
		default:
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	os.Exit(0)
}
