package hostclient_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/hostclient"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
)

// timeoutFixture can publish a real scan before deliberately losing the job
// observation. A transport deadline is not evidence that publication rolled back.
type timeoutFixture struct {
	socket, root, index   string
	calls, cancels, polls atomic.Int32
	published             atomic.Bool
	accepted              chan struct{}
	once                  sync.Once
}

func newTimeoutFixture(t *testing.T, stage string) *timeoutFixture {
	t.Helper()
	f := &timeoutFixture{root: t.TempDir(), index: filepath.Join(t.TempDir(), "db"), accepted: make(chan struct{})}
	os.WriteFile(filepath.Join(f.root, "source.txt"), []byte("publication survives transport timeout"), 0600)
	e, err := engine.New(engine.Options{Root: f.root, Index: f.index})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	stall := func(w http.ResponseWriter, r *http.Request) {
		if stage == "poll_body" {
			w.WriteHeader(200)
			w.Write([]byte(`{"job":`))
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}
	f.socket = socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/source/binding":
			if stage == "binding" {
				stall(w, r)
				return
			}
			encoded(w, hostproto.BindingResponse{Binding: &hostproto.Binding{BindingID: "bound", Root: f.root, Index: f.index}, APIVersion: hostproto.APIVersion, SchemaHash: hostproto.SchemaHash})
		case "/source/call":
			f.calls.Add(1)
			if stage == "submission" {
				stall(w, r)
				return
			}
			if _, err := e.Scan(r.Context(), model.ScanRequest{Root: f.root}); err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			f.published.Store(true)
			encoded(w, hostproto.CallResponse{Job: &hostproto.Job{ID: "job", BindingID: "bound", Operation: "scan", State: "running"}})
			f.once.Do(func() { close(f.accepted) })
		case "/source/jobs/job":
			f.polls.Add(1)
			stall(w, r)
		case "/source/jobs/job/cancel":
			f.cancels.Add(1)
			stall(w, r)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	return f
}
func (f *timeoutFixture) config() hostclient.Config {
	return hostclient.Config{Socket: f.socket, Token: "test", BindingID: "bound", ExchangeTimeout: 100 * time.Millisecond}
}
func assertUnknown(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("missing failure")
	}
	a := cli.Error(err)
	if a.Code != model.IOFailure || a.Retryable || !strings.Contains(a.Message, "outcome") {
		t.Fatalf("expected nonretryable unknown outcome, got %+v", a)
	}
}
func TestInternalExchangeTimeoutClassification(t *testing.T) {
	for _, stage := range []string{"binding", "submission", "poll", "poll_body", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			f := newTimeoutFixture(t, stage)
			caller, cancel := context.WithCancel(context.Background())
			defer cancel()
			p, err := hostclient.New(caller, f.config())
			if stage == "binding" {
				if err == nil || cli.Error(err).Code != model.HostUnavailable || f.calls.Load() != 0 || caller.Err() != nil {
					t.Fatal(err, f.calls.Load(), caller.Err())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if stage == "cancel" {
				go func() { <-f.accepted; cancel() }()
			}
			_, err = p.Scan(caller, model.ScanRequest{Root: f.root})
			assertUnknown(t, err)
			if stage == "cancel" {
				if f.cancels.Load() != 1 {
					t.Fatal("cancel count", f.cancels.Load())
				}
			} else if caller.Err() != nil || f.cancels.Load() != 0 {
				t.Fatal("internal deadline canceled caller/job", caller.Err(), f.cancels.Load())
			}
			if f.calls.Load() != 1 {
				t.Fatal("submission replayed", f.calls.Load())
			}
			if (stage == "poll" || stage == "poll_body") && (!f.published.Load() || f.polls.Load() != 1) {
				t.Fatal("publication/poll", f.published.Load(), f.polls.Load())
			}
		})
	}
}

func TestShortPollingTimeoutCLIClassification(t *testing.T) {
	f := newTimeoutFixture(t, "poll")
	caller := context.Background()
	var out, stderr bytes.Buffer
	factory := func(ctx context.Context, _ cli.Config) (model.Operations, func() error, error) {
		p, e := hostclient.New(ctx, f.config())
		if e != nil {
			return nil, nil, e
		}
		return p, p.Close, nil
	}
	exit := cli.Run(caller, []string{"scan", "--host=wash"}, strings.NewReader(""), &out, &stderr, factory)
	var result struct {
		Error *model.APIError `json:"error"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &result); err != nil {
		t.Fatal(err, stderr.String())
	}
	if exit != 1 || out.Len() != 0 || result.Error == nil {
		t.Fatal(exit, out.String(), stderr.String())
	}
	assertUnknown(t, result.Error)
	if caller.Err() != nil || f.cancels.Load() != 0 || f.calls.Load() != 1 {
		t.Fatal("unexpected cancellation/replay")
	}
}

// Exercise the actual attached CLI and official MCP subprocesses with the
// production ten-second default as well as the short injected unit cases above.
func TestPollingTimeoutSubprocessAdapters(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codeindex")
	if b, err := exec.Command("go", "build", "-o", binary, "../cmd/codeindex").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	for _, adapter := range []string{"cli", "mcp"} {
		t.Run(adapter, func(t *testing.T) {
			t.Parallel()
			f := newTimeoutFixture(t, "poll")
			env := append(os.Environ(), "WASH_SOURCE_SOCKET="+f.socket, "WASH_SOURCE_TOKEN=test", "WASH_SOURCE_BINDING=bound")
			caller, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var raw []byte
			if adapter == "cli" {
				cmd := exec.CommandContext(caller, binary, "scan", "--host=wash")
				cmd.Env = env
				var err error
				raw, err = cmd.CombinedOutput()
				if err == nil {
					t.Fatal("CLI unexpectedly succeeded")
				}
			} else {
				cmd := exec.Command(binary, "serve", "--mcp", "--host=wash")
				cmd.Env = env
				client := mcp.NewClient(&mcp.Implementation{Name: "deadline-regression", Version: "1"}, nil)
				session, err := client.Connect(caller, &mcp.CommandTransport{Command: cmd}, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				result, err := session.CallTool(caller, &mcp.CallToolParams{Name: "source_scan", Arguments: map[string]any{}})
				if err != nil {
					t.Fatal(err)
				}
				if !result.IsError {
					t.Fatal("MCP unexpectedly succeeded")
				}
				raw = []byte(result.Content[0].(*mcp.TextContent).Text)
			}
			var result struct {
				Error *model.APIError `json:"error"`
			}
			if err := json.Unmarshal(raw, &result); err != nil || result.Error == nil {
				t.Fatal(err, string(raw))
			}
			assertUnknown(t, result.Error)
			if caller.Err() != nil || f.cancels.Load() != 0 || f.calls.Load() != 1 || !f.published.Load() {
				t.Fatal("false cancellation/replay", caller.Err(), f.cancels.Load(), f.calls.Load(), f.published.Load())
			}
		})
	}
}
