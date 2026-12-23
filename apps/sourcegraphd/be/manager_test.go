package sourcegraphd

import (
	"bufio"
	"encoding/json"
	"fmt"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/wire"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		fixtureWorker()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func fixtureWorker() {
	r := bufio.NewReader(os.Stdin)
	if _, e := p.ReadFrame(r); e != nil {
		return
	}
	mode := os.Getenv("SOURCE_FIXTURE_MODE")
	if mode == "badhello" {
		fmt.Fprintln(os.Stdout, `{"v":9,"type":"hello"}`)
		return
	}
	_ = p.WriteFrame(os.Stdout, p.Hello())
	var mu sync.Mutex
	send := func(f p.Frame) { mu.Lock(); defer mu.Unlock(); _ = p.WriteFrame(os.Stdout, f) }
	for {
		f, e := p.ReadFrame(r)
		if e != nil {
			return
		}
		switch f.Type {
		case "call":
			if mode == "crash" {
				return
			}
			if mode == "malformed" {
				fmt.Fprintln(os.Stdout, `{"v":1,"type":"result","id":"x","result":{},"error":{}}`)
				return
			}
			if mode == "callback" {
				send(p.Frame{V: p.Version, Type: "host_open", ID: f.ID, CallbackID: "cb", Location: &p.Location{Root: json.RawMessage(`{}`), Path: json.RawMessage(`"."`)}})
				continue
			}
			if f.Operation == "scan" {
				continue
			}
			send(p.Frame{V: p.Version, Type: "result", ID: f.ID, Result: json.RawMessage(`{"indexed":false}`)})
		case "cancel":
			send(p.Frame{V: p.Version, Type: "result", ID: f.ID, Error: api("canceled", "before publication")})
		}
	}
}
func setup(t *testing.T) (*Manager, Principal, p.Binding) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	m, e := NewManager(ManagerOptions{StateDir: t.TempDir(), WorkerPath: exe})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(m.Close)
	who := Principal{Sender: wire.Sender{AppID: "com.wash.sourcegraph", InstanceID: "ui-1"}}
	b, _, ae := m.Provision(who, p.ProvisionRequest{Root: t.TempDir()})
	if ae != nil {
		t.Fatal(ae)
	}
	return m, who, *b
}
func terminal(t *testing.T, m *Manager, who Principal, id string) p.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r := m.Job(who, id, false)
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		if r.Job.State != "running" {
			return *r.Job
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job did not terminate")
	return p.Job{}
}
func call(t *testing.T, m *Manager, w Principal, b p.Binding, op, args string) p.Job {
	t.Helper()
	r := m.Call(w, p.CallRequest{BindingID: b.BindingID, Operation: op, Arguments: json.RawMessage(args)})
	if r.Error != nil {
		t.Fatal(r.Error)
	}
	return *r.Job
}
func TestAuthorization(t *testing.T) {
	m, w, b := setup(t)
	for _, args := range []string{`{"root":"/forged"}`, `{"root":null}`, `{"enrich":"yes"}`, `{"enrich":null}`, `{"enrich":true,"enrich":false}`, `{"read_only":false}`, `{"native_context":"fake"}`} {
		r := m.Call(w, p.CallRequest{BindingID: b.BindingID, Operation: "history", Arguments: json.RawMessage(args)})
		if r.Error == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	forged := w
	forged.Sender.InstanceID = "stranger"
	if r := m.Call(forged, p.CallRequest{BindingID: b.BindingID, Operation: "status", Arguments: json.RawMessage(`{}`)}); r.Error == nil {
		t.Fatal("forged binding accepted")
	}
	if _, _, e := m.Provision(w, p.ProvisionRequest{Root: b.Root, ReadOnly: true}); e == nil {
		t.Fatal("UI policy accepted")
	}
	w.Root = t.TempDir()
	if _, _, e := m.Provision(w, p.ProvisionRequest{Root: b.Root}); e == nil {
		t.Fatal("root escape accepted")
	}
}
func TestReadonlyCredentials(t *testing.T) {
	m, _, b := setup(t)
	a := Principal{Sender: wire.Sender{AppID: "com.wash.agentd", InstanceID: "agentd"}}
	rb, creds, e := m.Provision(a, p.ProvisionRequest{Root: b.Root, OwnerSession: "reviewer", ReadOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []struct{ op, args string }{{"scan", "{}"}, {"open", `{"directory":"."}`}, {"history", `{"enrich":true}`}} {
		r := m.Call(a, p.CallRequest{BindingID: rb.BindingID, Operation: q.op, Arguments: json.RawMessage(q.args)})
		if r.Error == nil || r.Error.Code != "unsupported" {
			t.Fatal(r)
		}
	}
	handler := m.HTTPHandler()
	request := func(token string) int {
		r := httptest.NewRequest("GET", "/source/binding", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if request(creds.Token) != 200 {
		t.Fatal("valid token denied")
	}
	m.mu.Lock()
	c := m.tokens[creds.Token]
	c.expires = time.Now().Add(-time.Second)
	m.tokens[creds.Token] = c
	m.mu.Unlock()
	if request(creds.Token) != 401 {
		t.Fatal("expired token accepted")
	}
}
func TestAdmissionCancelRejoin(t *testing.T) {
	m, w, b := setup(t)
	j := call(t, m, w, b, "scan", "{}")
	second := m.Call(w, p.CallRequest{BindingID: b.BindingID, Operation: "scan", Arguments: json.RawMessage(`{}`)})
	if second.Error == nil || second.ActiveJobID != j.ID {
		t.Fatal(second)
	}
	read := call(t, m, w, b, "status", "{}")
	if terminal(t, m, w, read.ID).State != "succeeded" {
		t.Fatal("concurrent read failed")
	}
	m.ForgetInstance(w.Sender.InstanceID)
	w.Sender.InstanceID = "ui-2"
	again, _, e := m.Provision(w, p.ProvisionRequest{Root: b.Root})
	if e != nil || again.BindingID != b.BindingID {
		t.Fatal("rejoin changed binding", e)
	}
	if m.Job(w, j.ID, true).Error != nil {
		t.Fatal("rejoin cancel denied")
	}
	if got := terminal(t, m, w, j.ID); got.State != "canceled" {
		t.Fatal(got)
	}
	other := Principal{Sender: wire.Sender{AppID: "com.wash.sourcegraph", InstanceID: "other"}}
	if m.Job(other, j.ID, true).Error == nil {
		t.Fatal("unrelated caller canceled")
	}
}
func TestWorkerFailures(t *testing.T) {
	for _, mode := range []string{"crash", "badhello", "malformed", "callback"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SOURCE_FIXTURE_MODE", mode)
			m, w, b := setup(t)
			j := call(t, m, w, b, "status", "{}")
			got := terminal(t, m, w, j.ID)
			if got.State != "failed" || got.Error.Code != "io_failure" || !got.OutcomeUnknown || got.Error.Retryable {
				t.Fatal(got)
			}
		})
	}
}
func TestExpiryRestartAndEviction(t *testing.T) {
	m, w, b := setup(t)
	j := call(t, m, w, b, "status", "{}")
	terminal(t, m, w, j.ID)
	m.mu.Lock()
	future := time.Now().Add(11 * time.Minute)
	m.now = func() time.Time { return future }
	m.mu.Unlock()
	m.Sweep()
	if m.Job(w, j.ID, false).Error == nil {
		t.Fatal("read not expired")
	}
	if len(m.workers) != 0 {
		t.Fatal("idle worker retained")
	}
	scan := call(t, m, w, b, "scan", "{}")
	m.Close()
	next, e := NewManager(ManagerOptions{StateDir: m.opts.StateDir})
	if e != nil {
		t.Fatal(e)
	}
	defer next.Close()
	record := next.jobs[scan.ID]
	if record == nil || record.Job.State != "failed" || !record.Job.OutcomeUnknown {
		t.Fatal(record)
	}
	raw, e := os.ReadFile(filepath.Join(m.opts.StateDir, "jobs.json"))
	if e != nil || strings.Contains(string(raw), "arguments") {
		t.Fatal("durable payload leak", e)
	}
}
func TestStrictIndexIdentityAndSymlinks(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	index, e := rootIndex(root, root)
	if e != nil || !strings.HasSuffix(index, "index.sqlite") {
		t.Fatal(index, e)
	}
	alias := filepath.Join(t.TempDir(), "link")
	if e = os.Symlink(root, alias); e != nil {
		t.Fatal(e)
	}
	if _, e = rootIndex(alias, ""); e == nil {
		t.Fatal("symlink root accepted")
	}
}
