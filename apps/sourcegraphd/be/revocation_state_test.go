package sourcegraphd

import (
	"errors"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/wire"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func eventRecipient(t *testing.T, events <-chan string) string {
	t.Helper()
	select {
	case id := <-events:
		return id
	case <-time.After(3 * time.Second):
		t.Fatal("missing terminal event")
		return ""
	}
}
func TestRevokedSubscriptionNeedsExplicitResubscribe(t *testing.T) {
	t.Setenv("SOURCE_FIXTURE_MODE", "complete")
	m, w, b := setup(t)
	events := make(chan string, 8)
	m.opts.Event = func(instance string, _ p.Job) { events <- instance }
	other := w
	other.Sender.InstanceID = "other-window"
	if _, _, e := m.Provision(other, p.ProvisionRequest{Root: b.Root}); e != nil {
		t.Fatal(e)
	}
	for _, who := range []Principal{w, other} {
		if e := m.Subscribe(who, b.BindingID, true); e != nil {
			t.Fatal(e)
		}
	}
	first := call(t, m, w, b, "scan", "{}")
	if e := m.Revoke(w, b.BindingID); e != nil {
		t.Fatal(e)
	}
	if m.Job(w, first.ID, false).Error == nil || m.Job(w, first.ID, true).Error == nil || m.Subscribe(w, b.BindingID, true) == nil {
		t.Fatal("revoked grant still authorizes access")
	}
	if j := terminal(t, m, other, first.ID); j.State != "succeeded" {
		t.Fatal("revoke canceled job", j)
	}
	if got := eventRecipient(t, events); got != other.Sender.InstanceID {
		t.Fatal("revoked subscriber received terminal data", got)
	}
	if _, _, e := m.Provision(w, p.ProvisionRequest{Root: b.Root}); e != nil {
		t.Fatal(e)
	}
	second := call(t, m, w, b, "scan", "{}")
	terminal(t, m, w, second.ID)
	if got := eventRecipient(t, events); got != other.Sender.InstanceID {
		t.Fatal("reprovision restored subscription", got)
	}
	if e := m.Subscribe(w, b.BindingID, true); e != nil {
		t.Fatal(e)
	}
	third := call(t, m, w, b, "scan", "{}")
	terminal(t, m, w, third.ID)
	seen := map[string]bool{}
	seen[eventRecipient(t, events)] = true
	seen[eventRecipient(t, events)] = true
	if !seen[w.Sender.InstanceID] || !seen[other.Sender.InstanceID] {
		t.Fatal("resubscribe did not restore intended push", seen)
	}
	m.ForgetInstance(w.Sender.InstanceID)
	fourth := call(t, m, other, b, "scan", "{}")
	terminal(t, m, other, fourth.ID)
	if got := eventRecipient(t, events); got != other.Sender.InstanceID {
		t.Fatal("forgotten instance received data", got)
	}
	select {
	case got := <-events:
		t.Fatal("unexpected queued delivery", got)
	default:
	}
}
func TestRevokedHostedCredentialCannotGetOrCancel(t *testing.T) {
	m, _, b := setup(t)
	who := Principal{Sender: wire.Sender{AppID: "com.wash.agentd", InstanceID: "agentd"}}
	binding, creds, e := m.Provision(who, p.ProvisionRequest{Root: b.Root, OwnerSession: "hosted"})
	if e != nil {
		t.Fatal(e)
	}
	j := call(t, m, who, *binding, "scan", "{}")
	if e = m.Subscribe(who, binding.BindingID, true); e != nil {
		t.Fatal(e)
	}
	if e = m.Revoke(who, binding.BindingID); e != nil {
		t.Fatal(e)
	}
	if m.Job(who, j.ID, false).Error == nil || m.Job(who, j.ID, true).Error == nil {
		t.Fatal("revoked hosted grant retained job access")
	}
	for _, op := range []struct{ method, path string }{{"GET", "/source/binding"}, {"GET", "/source/jobs/" + j.ID}, {"POST", "/source/jobs/" + j.ID + "/cancel"}} {
		req := httptest.NewRequest(op.method, op.path, nil)
		req.Header.Set("Authorization", "Bearer "+creds.Token)
		out := httptest.NewRecorder()
		m.HTTPHandler().ServeHTTP(out, req)
		if out.Code != http.StatusUnauthorized {
			t.Fatal("revoked token accepted", out.Code)
		}
	}
}
func TestEventAuthorizationBoundaryDoesNotHoldManagerLock(t *testing.T) {
	t.Setenv("SOURCE_FIXTURE_MODE", "complete")
	m, w, b := setup(t)
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	m.opts.Event = func(_ string, _ p.Job) { close(started); <-release }
	if e := m.Subscribe(w, b.BindingID, true); e != nil {
		t.Fatal(e)
	}
	j := call(t, m, w, b, "scan", "{}")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("event did not start")
	}
	revoked := make(chan *p.APIError, 1)
	go func() { revoked <- m.Revoke(w, b.BindingID) }()
	select {
	case e := <-revoked:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("event I/O held global manager lock")
	}
	if m.Job(w, j.ID, false).Error == nil {
		t.Fatal("revoked access accepted during inflight send")
	}
	// This one send was authorized before Revoke and may finish after it. A
	// stale subscription injected below must not authorize a subsequent send.
	m.mu.Lock()
	m.subscribers[w.Sender.InstanceID] = map[string]bool{b.BindingID: true}
	m.mu.Unlock()
	m.deliverEvent(w.Sender.InstanceID, j)
}
func TestStateTemporarySymlinkAndRegularPermissions(t *testing.T) {
	state := t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "unrelated")
	if e := os.WriteFile(sentinel, []byte("must survive"), 0600); e != nil {
		t.Fatal(e)
	}
	oldtmp := filepath.Join(state, "jobs.json.tmp")
	if e := os.Symlink(sentinel, oldtmp); e != nil {
		t.Fatal(e)
	}
	m, e := NewManager(ManagerOptions{StateDir: state})
	if e != nil {
		t.Fatal(e)
	}
	m.Close()
	raw, e := os.ReadFile(sentinel)
	if e != nil || string(raw) != "must survive" {
		t.Fatal("sentinel changed", string(raw), e)
	}
	if target, e := os.Readlink(oldtmp); e != nil || target != sentinel {
		t.Fatal("unrelated legacy link changed", target, e)
	}
	info, e := os.Lstat(filepath.Join(state, "jobs.json"))
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe state leaf", info, e)
	}
	if temps, _ := filepath.Glob(filepath.Join(state, ".jobs-*.tmp")); len(temps) != 0 {
		t.Fatal("temp leaked", temps)
	}
	again, e := NewManager(ManagerOptions{StateDir: state})
	if e != nil {
		t.Fatal(e)
	}
	again.Close()
}
func TestRejectUnsafeStateArtifacts(t *testing.T) {
	for _, leaf := range []string{"jobs.json", "service.lock"} {
		for _, kind := range []string{"symlink", "dangling", "directory", "fifo"} {
			t.Run(leaf+"/"+kind, func(t *testing.T) {
				state := t.TempDir()
				path := filepath.Join(state, leaf)
				sentinel := filepath.Join(t.TempDir(), "sentinel")
				if e := os.WriteFile(sentinel, []byte("[]"), 0600); e != nil {
					t.Fatal(e)
				}
				var e error
				switch kind {
				case "symlink":
					e = os.Symlink(sentinel, path)
				case "dangling":
					e = os.Symlink(sentinel+"missing", path)
				case "directory":
					e = os.Mkdir(path, 0700)
				case "fifo":
					e = syscall.Mkfifo(path, 0600)
				}
				if e != nil {
					t.Fatal(e)
				}
				m, e := NewManager(ManagerOptions{StateDir: state})
				if e == nil {
					m.Close()
					t.Fatal("unsafe state artifact accepted")
				}
				raw, e := os.ReadFile(sentinel)
				if e != nil || string(raw) != "[]" {
					t.Fatal("sentinel changed", e)
				}
			})
		}
	}
}
func TestAtomicStateFailurePreservesOldFileAndCleansTemp(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, "jobs.json")
	old := []byte("[]\n")
	if e := os.WriteFile(path, old, 0600); e != nil {
		t.Fatal(e)
	}
	e := replaceState(state, []byte("null"), func(temp, target string) error {
		if target != path || !strings.HasPrefix(filepath.Base(temp), ".jobs-") {
			t.Fatal("unexpected paths")
		}
		info, e := os.Lstat(temp)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal("unsafe temporary file", e)
		}
		return os.ErrPermission
	})
	if !errors.Is(e, os.ErrPermission) {
		t.Fatal(e)
	}
	got, e := os.ReadFile(path)
	if e != nil || string(got) != string(old) {
		t.Fatal("old state changed on prepublication failure", e)
	}
	if temps, _ := filepath.Glob(filepath.Join(state, ".jobs-*.tmp")); len(temps) != 0 {
		t.Fatal("temp leaked", temps)
	}
	if e = replaceState(state, []byte("null"), os.Rename); e != nil {
		t.Fatal(e)
	}
	got, e = os.ReadFile(path)
	if e != nil || string(got) != "null" {
		t.Fatal("valid atomic replacement failed", e)
	}
}
