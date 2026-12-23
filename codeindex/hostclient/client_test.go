package hostclient_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

type host struct{}

func (host) Open(context.Context, model.Location) (model.OpenState, error) { return model.Opened, nil }
func socketServer(t *testing.T, h http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "source-http-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "source.sock")
	l, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	s := &http.Server{Handler: h}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return path
}
func encoded(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func errCode(t *testing.T, e error, want model.ErrorCode) {
	t.Helper()
	if cli.Error(e).Code != want {
		t.Fatalf("want %s got %v", want, e)
	}
}
func TestRealEngineAttachedCLIAndMCP(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(t.TempDir(), "db")
	os.WriteFile(filepath.Join(root, "raw\xff.txt"), []byte("needle <λ>\n"), 0600)
	e, err := engine.New(engine.Options{Root: root, Index: index, Host: host{}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err = e.Scan(context.Background(), model.ScanRequest{Root: root}); err != nil {
		t.Fatal(err)
	}
	var revoked atomic.Bool
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("Authorization")
		if revoked.Load() || (token != "Bearer ordinary" && token != "Bearer reviewer") {
			w.WriteHeader(401)
			return
		}
		ro := token == "Bearer reviewer"
		if r.URL.Path == "/source/binding" {
			if r.URL.Query().Get("binding_id") != "bound" {
				w.WriteHeader(401)
				return
			}
			encoded(w, hostproto.BindingResponse{Binding: &hostproto.Binding{BindingID: "bound", Root: root, Index: index, HostID: "host", ReadOnly: ro}, APIVersion: hostproto.APIVersion, SchemaHash: hostproto.SchemaHash})
			return
		}
		if r.URL.Path != "/source/call" {
			w.WriteHeader(404)
			return
		}
		var call hostproto.CallRequest
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if call.BindingID != "bound" {
			w.WriteHeader(401)
			return
		}
		value, err := cli.Execute(r.Context(), e, root, call.Operation, call.Arguments, ro)
		j := &hostproto.Job{ID: "job", BindingID: "bound", Operation: call.Operation, State: "succeeded"}
		if err != nil {
			a := cli.Error(err)
			j.State = "failed"
			j.Error = &hostproto.APIError{Code: string(a.Code), Message: a.Message, Retryable: a.Retryable, CurrentRevision: string(a.CurrentRevision)}
		} else {
			j.Result, _ = json.Marshal(value)
		}
		encoded(w, hostproto.CallResponse{Job: j})
	}))
	binary := filepath.Join(t.TempDir(), "codeindex")
	if b, err := exec.Command("go", "build", "-o", binary, "../cmd/codeindex").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	env := append(os.Environ(), "WASH_SOURCE_SOCKET="+socket, "WASH_SOURCE_TOKEN=ordinary", "WASH_SOURCE_BINDING=bound")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.Command(binary, "serve", "--mcp", "--host", "wash")
	cmd.Env = env
	cmd.Dir = t.TempDir()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "proxy-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 8 {
		t.Fatal(list, err)
	}
	cases := []struct{ op, raw string }{{"scan", `{"verify":true}`}, {"status", `{}`}, {"overview", `{}`}, {"search", `{"text":"needle"}`}, {"inspect", `{"id":"` + string(model.FileID("raw\xff.txt")) + `"}`}, {"related", `{"id":"` + string(model.FileID("raw\xff.txt")) + `"}`}, {"history", `{}`}, {"open", `{"directory":"."}`}, {"search", `{"text":"needle","revision":"old"}`}}
	for _, tc := range cases {
		want, localErr := cli.Execute(ctx, e, root, tc.op, []byte(tc.raw), false)
		if localErr != nil {
			want = map[string]any{"error": cli.Error(localErr)}
		}
		wantJSON, _ := json.Marshal(want)
		command := exec.CommandContext(ctx, binary, tc.op, "--host=wash", "--request", tc.raw)
		command.Env = env
		command.Dir = t.TempDir()
		got, cliErr := command.CombinedOutput()
		if (cliErr != nil) != (localErr != nil) {
			t.Fatalf("%s %s %v", tc.op, got, cliErr)
		}
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "source_" + tc.op, Arguments: json.RawMessage(tc.raw)})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range [][]byte{got, []byte(result.Content[0].(*mcp.TextContent).Text)} {
			var a, z any
			if json.Unmarshal(wantJSON, &a) != nil || json.Unmarshal(b, &z) != nil || !reflect.DeepEqual(a, z) {
				t.Fatalf("%s want %s got %s", tc.op, wantJSON, b)
			}
		}
	}
	for _, change := range []string{"root", "index", "binding", "token", "missing"} {
		c := hostclient.Config{Socket: socket, Token: "ordinary", BindingID: "bound"}
		switch change {
		case "root":
			c.Root = "/other"
		case "index":
			c.Index = "/other"
		case "binding":
			c.BindingID = "other"
		case "token":
			c.Token = "bad"
		case "missing":
			c.Socket = ""
		}
		if _, err := hostclient.New(ctx, c); err == nil {
			t.Fatal("accepted", change)
		}
	}
	reviewer, err := hostclient.New(ctx, hostclient.Config{Socket: socket, Token: "reviewer", BindingID: "bound"})
	if err != nil {
		t.Fatal(err)
	}
	defer reviewer.Close()
	_, err = reviewer.Scan(ctx, model.ScanRequest{Root: root})
	errCode(t, err, model.UnsupportedOperation)
	_, err = reviewer.History(ctx, model.HistoryRequest{Query: model.Query{Root: root}, Enrich: true})
	errCode(t, err, model.UnsupportedOperation)
	_, err = reviewer.Status(ctx, model.StatusRequest{Root: "/other"})
	errCode(t, err, model.InvalidArgument)
	revoked.Store(true)
	_, err = reviewer.Status(ctx, model.StatusRequest{Root: root})
	errCode(t, err, model.HostUnavailable)
	command := exec.CommandContext(ctx, binary, "status", "--host", "wash")
	command.Env = env
	if b, err := command.CombinedOutput(); err == nil || !strings.Contains(string(b), "host_unavailable") {
		t.Fatal(string(b), err)
	}
}

func TestCancellationAndDisconnect(t *testing.T) {
	for _, outcome := range []string{"succeeded", "canceled", "disconnect", "unknown", "wrong_binding"} {
		t.Run(outcome, func(t *testing.T) {
			var cancels atomic.Int32
			var callOnce sync.Once
			submitted := make(chan struct{})
			running := &hostproto.Job{ID: "job", BindingID: "bound", Operation: "status", State: "running"}
			socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/source/binding":
					encoded(w, hostproto.BindingResponse{Binding: &hostproto.Binding{BindingID: "bound", Root: "/root", Index: "/index"}, APIVersion: hostproto.APIVersion, SchemaHash: hostproto.SchemaHash})
				case "/source/call":
					encoded(w, hostproto.CallResponse{Job: running})
					callOnce.Do(func() { close(submitted) })
				case "/source/jobs/job/cancel":
					cancels.Add(1)
					j := *running
					j.State = outcome
					if outcome == "succeeded" {
						j.Result = json.RawMessage(`{"indexed":true,"revision":"committed"}`)
					} else {
						j.State = "canceled"
						j.Error = &hostproto.APIError{Code: "canceled", Message: "canceled before commit"}
					}
					encoded(w, hostproto.JobResponse{Job: &j})
				case "/source/jobs/job":
					if outcome == "disconnect" {
						conn, _, _ := w.(http.Hijacker).Hijack()
						conn.Close()
						return
					}
					j := *running
					if outcome == "wrong_binding" {
						j.BindingID = "other"
					}
					if outcome == "unknown" {
						j.State = "failed"
						j.OutcomeUnknown = true
						j.Error = &hostproto.APIError{Code: "io_failure", Message: "outcome unknown"}
					}
					encoded(w, hostproto.JobResponse{Job: &j})
				default:
					t.Error("unexpected URL", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			p, err := hostclient.New(context.Background(), hostclient.Config{Socket: socket, Token: "token", BindingID: "bound"})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if outcome == "succeeded" || outcome == "canceled" {
				go func() { <-submitted; cancel() }()
			}
			result, err := p.Status(ctx, model.StatusRequest{Root: "/root"})
			switch outcome {
			case "succeeded":
				if err != nil || result.Revision != "committed" || cancels.Load() != 1 {
					t.Fatal(result, err, cancels.Load())
				}
			case "canceled":
				errCode(t, err, model.Canceled)
				if cancels.Load() != 1 {
					t.Fatal(cancels.Load())
				}
			default:
				if err == nil || cancels.Load() != 0 {
					t.Fatal(result, err, cancels.Load())
				}
			}
		})
	}
}

func TestAttachedCLIInterruptObservesCommit(t *testing.T) {
	accepted := make(chan struct{})
	var once sync.Once
	var cancels atomic.Int32
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/source/binding":
			encoded(w, hostproto.BindingResponse{Binding: &hostproto.Binding{BindingID: "bound", Root: "/root", Index: "/index"}, APIVersion: hostproto.APIVersion, SchemaHash: hostproto.SchemaHash})
		case "/source/call":
			encoded(w, hostproto.CallResponse{Job: &hostproto.Job{ID: "job", BindingID: "bound", Operation: "status", State: "running"}})
			once.Do(func() { close(accepted) })
		case "/source/jobs/job":
			encoded(w, hostproto.JobResponse{Job: &hostproto.Job{ID: "job", BindingID: "bound", Operation: "status", State: "running"}})
		case "/source/jobs/job/cancel":
			cancels.Add(1)
			encoded(w, hostproto.JobResponse{Job: &hostproto.Job{ID: "job", BindingID: "bound", Operation: "status", State: "succeeded", Result: json.RawMessage(`{"indexed":true,"revision":"committed"}`)}})
		default:
			w.WriteHeader(404)
		}
	}))
	binary := filepath.Join(t.TempDir(), "codeindex")
	if out, err := exec.Command("go", "build", "-o", binary, "../cmd/codeindex").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "status", "--host=wash")
	cmd.Env = append(os.Environ(), "WASH_SOURCE_SOCKET="+socket, "WASH_SOURCE_TOKEN=test", "WASH_SOURCE_BINDING=bound")
	var output strings.Builder
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err, output.String())
	}
	if cancels.Load() != 1 || !strings.Contains(output.String(), `"revision":"committed"`) {
		t.Fatal(cancels.Load(), output.String())
	}
}
