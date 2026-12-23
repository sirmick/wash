package worker_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
)

type opener struct{}

func (opener) Open(context.Context, model.Location) (model.OpenState, error) {
	return model.Opened, nil
}

type child struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	r      *bufio.Reader
	stderr bytes.Buffer
	cancel context.CancelFunc
}

func start(t *testing.T, binary, root, index string, ro bool, handshake bool) *child {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	c := &child{cancel: cancel}
	args := []string{"serve", "--worker", "--root", root, "--index", index, "--read-only=" + map[bool]string{true: "true", false: "false"}[ro]}
	c.cmd = exec.CommandContext(ctx, binary, args...)
	var err error
	c.in, err = c.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	c.r = bufio.NewReader(out)
	c.cmd.Stderr = &c.stderr
	if err = c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.in.Close(); cancel(); _ = c.cmd.Wait() })
	if f := c.read(t); f.ValidateHello() != nil {
		t.Fatal(f)
	}
	if handshake {
		c.send(t, hostproto.Hello())
	}
	return c
}
func (c *child) send(t *testing.T, f hostproto.Frame) {
	t.Helper()
	if err := hostproto.WriteFrame(c.in, f); err != nil {
		t.Fatal(err)
	}
}
func (c *child) read(t *testing.T) hostproto.Frame {
	t.Helper()
	f, err := hostproto.ReadFrame(c.r)
	if err != nil {
		t.Fatal(err, c.stderr.String())
	}
	return f
}
func (c *child) call(t *testing.T, id, op, raw string) hostproto.Frame {
	t.Helper()
	c.send(t, hostproto.Frame{V: 1, Type: "call", ID: id, Operation: op, Arguments: json.RawMessage(raw)})
	f := c.read(t)
	progress := 0
	for f.Type == "progress" {
		if f.ID != id || op != "scan" {
			t.Fatal("misrouted progress", f)
		}
		var p model.Progress
		if err := json.Unmarshal(f.Result, &p); err != nil || p.Phase == "" {
			t.Fatal("invalid progress", f)
		}
		progress++
		f = c.read(t)
	}
	if op == "scan" && f.Error == nil && progress == 0 {
		t.Fatal("scan omitted progress")
	}
	if f.Type == "host_open" {
		if f.ID != id {
			t.Fatal(f)
		}
		c.send(t, hostproto.Frame{V: 1, Type: "host_result", CallbackID: f.CallbackID, State: "opened"})
		f = c.read(t)
	}
	if f.Type != "result" || f.ID != id {
		t.Fatal(f)
	}
	return f
}
func TestWorkerSubprocess(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codeindex")
	build := exec.Command("go", "build", "-o", binary, "../cmd/codeindex")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	root := t.TempDir()
	index := filepath.Join(t.TempDir(), "index.sqlite")
	if err := os.WriteFile(filepath.Join(root, "raw\xff.txt"), []byte("needle <λ>\n"), 0600); err != nil {
		t.Fatal(err)
	}
	local, err := engine.New(engine.Options{Root: root, Index: index, Host: opener{}})
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if _, err = local.Scan(context.Background(), model.ScanRequest{Root: root}); err != nil {
		t.Fatal(err)
	}
	t.Run("parity", func(t *testing.T) {
		c := start(t, binary, root, index, false, true)
		cases := []struct{ op, raw string }{{"scan", `{"verify":true}`}, {"status", `{}`}, {"overview", `{}`}, {"search", `{"text":"needle"}`}, {"inspect", `{"id":"` + string(model.FileID("raw\xff.txt")) + `"}`}, {"related", `{"id":"` + string(model.FileID("raw\xff.txt")) + `"}`}, {"history", `{}`}, {"open", `{"directory":"."}`}, {"open", `{"directory":{"base64":"cmF3/w=="}}`}, {"open", `{"id":"` + string(model.FileID("raw\xff.txt")) + `"}`}, {"search", `{"revision":"stale","text":"needle"}`}, {"open", `{"directory":".","id":"x"}`}}
		for _, tc := range cases {
			want, e := cli.Execute(context.Background(), local, root, tc.op, []byte(tc.raw), false)
			// Reuse the operation ID after receiving its previous reply.
			got := c.call(t, tc.op, tc.op, tc.raw)
			if e != nil {
				if got.Error == nil || got.Error.Code != string(cli.Error(e).Code) || got.Error.CurrentRevision != string(cli.Error(e).CurrentRevision) {
					t.Fatalf("%s: %v %+v", tc.op, e, got)
				}
				continue
			}
			if got.Error != nil {
				t.Fatal(got.Error)
			}
			// Two independent scans may publish in different seconds.
			// Compare the worker's timestamp with the snapshot it committed.
			if scan, ok := want.(model.ScanResult); ok {
				status, err := local.Status(context.Background(), model.StatusRequest{Root: root})
				if err != nil || status.Health == nil || scan.Health == nil {
					t.Fatalf("missing scan health: %v", err)
				}
				scan.Health.LastScan = time.Unix(0, status.LastScanNS).UTC().Format(time.RFC3339)
			}
			w, _ := json.Marshal(want)
			var a, b any
			json.Unmarshal(w, &a)
			json.Unmarshal(got.Result, &b)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("%s local %s worker %s", tc.op, w, got.Result)
			}
		}
	})
	t.Run("admission_cancel_eof", func(t *testing.T) {
		c := start(t, binary, root, index, false, true)
		for _, id := range []string{"one", "two"} {
			c.send(t, hostproto.Frame{V: 1, Type: "call", ID: id, Operation: "open", Arguments: json.RawMessage(`{"directory":"."}`)})
		}
		first, second := c.read(t), c.read(t)
		if first.Type != "host_open" || second.Type != "host_open" {
			t.Fatal(first, second)
		}
		if f := c.call(t, "three", "status", `{}`); f.Error == nil || f.Error.Code != "busy" {
			t.Fatal(f)
		}
		c.send(t, hostproto.Frame{V: 1, Type: "cancel", ID: first.ID})
		if f := c.read(t); f.Error == nil || f.Error.Code != "canceled" || f.ID != first.ID {
			t.Fatal(f)
		}
		c.send(t, hostproto.Frame{V: 1, Type: "host_result", CallbackID: second.CallbackID, State: "opened"})
		if f := c.read(t); f.Error != nil || f.ID != second.ID {
			t.Fatal(f)
		}
		c.send(t, hostproto.Frame{V: 1, Type: "call", ID: "pending", Operation: "open", Arguments: json.RawMessage(`{"directory":"."}`)})
		if f := c.read(t); f.Type != "host_open" {
			t.Fatal(f)
		}
		c.in.Close()
		if err := c.cmd.Wait(); err != nil {
			t.Fatal(err, c.stderr.String())
		}
	})
	t.Run("readonly", func(t *testing.T) {
		c := start(t, binary, root, index, true, true)
		for _, tc := range []struct{ op, raw string }{{"scan", `{}`}, {"open", `{"directory":"."}`}, {"history", `{"enrich":true}`}} {
			f := c.call(t, tc.op, tc.op, tc.raw)
			if f.Error == nil || f.Error.Code != "unsupported" {
				t.Fatal(f)
			}
		}
	})
	for _, kind := range []string{"unsolicited", "malformed", "oversized", "mismatch"} {
		t.Run(kind, func(t *testing.T) {
			c := start(t, binary, root, index, false, kind != "mismatch")
			switch kind {
			case "unsolicited":
				c.send(t, hostproto.Frame{V: 1, Type: "host_result", CallbackID: "not-pending", State: "opened"})
			case "malformed":
				io.WriteString(c.in, "{broken}\n")
			case "oversized":
				io.WriteString(c.in, strings.Repeat("x", hostproto.MaxFrameBytes+2)+"\n")
			case "mismatch":
				f := hostproto.Hello()
				f.SchemaHash = "wrong"
				c.send(t, f)
			}
			if err := c.cmd.Wait(); err == nil {
				t.Fatal("invalid protocol exited successfully")
			}
		})
	}
}
