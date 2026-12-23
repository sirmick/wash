package sourcegraphd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// This test deliberately requires an independently built real codeindex binary.
// Its skip is a dependency gap, never a substitute for integration evidence.
func TestRealWorkerScanQueryCancelReopen(t *testing.T) {
	worker := os.Getenv("CODEINDEX_TEST_WORKER")
	if worker == "" {
		t.Skip("set CODEINDEX_TEST_WORKER to the independently built real worker")
	}
	if !filepath.IsAbs(worker) {
		t.Fatal("worker must be absolute")
	}
	m, who, b := setup(t)
	m.opts.WorkerPath = worker
	if e := os.WriteFile(filepath.Join(b.Root, "meaning.go"), []byte("package meaning\n\n// Meaning returns the answer.\nfunc Meaning() int { return 42 }\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"init"}, {"add", "meaning.go"}, {"-c", "user.name=Source fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "fixture"}} {
		cmd := exec.Command("git", append([]string{"-C", b.Root}, args...)...)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("git fixture: %v %s", e, out)
		}
	}
	// Standalone engine defaults must use the exact service-selected versioned cache path.
	standalone, e := exec.Command(worker, "status", "--root", b.Root).Output()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(b.Index); e != nil {
		t.Fatalf("engine default index differs from service %s: %v", b.Index, e)
	}
	status := terminal(t, m, who, call(t, m, who, b, "status", "{}").ID)
	if status.State != "succeeded" {
		t.Fatal(status)
	}
	var engineStatus, serviceStatus map[string]json.RawMessage
	if json.Unmarshal(standalone, &engineStatus) != nil || json.Unmarshal(status.Result, &serviceStatus) != nil {
		t.Fatal("invalid status JSON")
	}
	if !bytes.Equal(engineStatus["root"], serviceStatus["root"]) {
		t.Fatalf("M1 root identity differs: engine=%s service=%s", engineStatus["root"], serviceStatus["root"])
	}
	scan := terminal(t, m, who, call(t, m, who, b, "scan", `{"verify":true}`).ID)
	if scan.State != "succeeded" {
		t.Fatal(scan)
	}
	var published map[string]json.RawMessage
	if e := json.Unmarshal(scan.Result, &published); e != nil {
		t.Fatal(e)
	}
	search := terminal(t, m, who, call(t, m, who, b, "search", `{"text":"Meaning"}`).ID)
	if search.State != "succeeded" {
		t.Fatal(search)
	}
	var result struct {
		Hits []json.RawMessage `json:"hits"`
	}
	if e := json.Unmarshal(search.Result, &result); e != nil || len(result.Hits) == 0 {
		t.Fatalf("search must contain evidence: %s (%v)", search.Result, e)
	}
	var hit struct {
		ID string `json:"id"`
	}
	if e := json.Unmarshal(result.Hits[0], &hit); e != nil || hit.ID == "" {
		t.Fatal("search hit missing identity", e)
	}
	for _, op := range []string{"inspect", "related"} {
		args, _ := json.Marshal(map[string]string{"id": hit.ID})
		j := terminal(t, m, who, call(t, m, who, b, op, string(args)).ID)
		if j.State != "succeeded" {
			t.Fatalf("%s: %+v", op, j)
		}
	}
	history := terminal(t, m, who, call(t, m, who, b, "history", `{"enrich":true}`).ID)
	if history.State != "succeeded" {
		t.Fatal(history)
	}
	overview := terminal(t, m, who, call(t, m, who, b, "overview", "{}").ID)
	if overview.State != "succeeded" {
		t.Fatal(overview)
	}
	m.opts.NativeOpen = func(_ context.Context, _ *sdk.Bus, binding p.Binding, location p.Location) (string, *p.APIError) {
		if binding.Root != b.Root {
			return "", api("invalid_argument", "wrong root")
		}
		return "opened", nil
	}
	opened := terminal(t, m, who, call(t, m, who, b, "open", `{"directory":"."}`).ID)
	if opened.State != "succeeded" {
		t.Fatal(opened)
	}
	refresh := call(t, m, who, b, "scan", `{"verify":true}`)
	m.Job(who, refresh.ID, true)
	finished := terminal(t, m, who, refresh.ID)
	if finished.State != "canceled" && finished.State != "succeeded" {
		t.Fatal(finished)
	}
	stateDir := m.opts.StateDir
	m.Close()
	next, e := NewManager(ManagerOptions{StateDir: stateDir, WorkerPath: worker})
	if e != nil {
		t.Fatal(e)
	}
	defer next.Close()
	again, _, ae := next.Provision(who, p.ProvisionRequest{Root: b.Root})
	if ae != nil {
		t.Fatal(ae)
	}
	if record := next.Job(who, scan.ID, false); record.Error != nil || record.Job.State != "succeeded" || !record.Job.ResultUnavailable {
		t.Fatal(record)
	}
	after := terminal(t, next, who, call(t, next, who, *again, "search", `{"text":"Meaning"}`).ID)
	if after.State != "succeeded" {
		t.Fatal("published index not usable after cancellation/reopen", after)
	}
}

// relayRealWorker is a test-only transport fault injector. The engine remains
// real; the relay drops a request before dispatch or drops an observed committed
// result before the service sees it. It never simulates an engine result.
func relayRealWorker() {
	cmd := exec.Command(os.Getenv("CODEINDEX_TEST_WORKER"), os.Args[1:]...)
	input, e := cmd.StdinPipe()
	if e != nil {
		return
	}
	output, e := cmd.StdoutPipe()
	if e != nil {
		return
	}
	cmd.Stderr = os.Stderr
	if cmd.Start() != nil {
		return
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	go func() {
		r := bufio.NewReader(os.Stdin)
		for {
			f, e := p.ReadFrame(r)
			if e != nil {
				return
			}
			if f.Type == "call" && os.Getenv("SOURCE_FIXTURE_MODE") == "real-before-call" {
				_ = cmd.Process.Kill()
				return
			}
			if p.WriteFrame(input, f) != nil {
				return
			}
		}
	}()
	r := bufio.NewReader(output)
	for {
		f, e := p.ReadFrame(r)
		if e != nil {
			return
		}
		if f.Type == "result" && os.Getenv("SOURCE_FIXTURE_MODE") == "real-drop-result" {
			raw, _ := json.Marshal(f)
			_ = os.WriteFile(os.Getenv("SOURCE_REAL_RECEIPT"), raw, 0600)
			return
		}
		if p.WriteFrame(os.Stdout, f) != nil {
			return
		}
	}
}
func TestRealWorkerLostResponsePreservesPublication(t *testing.T) {
	worker := os.Getenv("CODEINDEX_TEST_WORKER")
	if worker == "" {
		t.Skip("real worker binary required")
	}
	for _, mode := range []string{"real-before-call", "real-drop-result"} {
		t.Run(mode, func(t *testing.T) {
			m, who, b := setup(t)
			t.Setenv("SOURCE_FIXTURE_MODE", mode)
			receipt := filepath.Join(t.TempDir(), "received-result.json")
			t.Setenv("SOURCE_REAL_RECEIPT", receipt)
			source := filepath.Join(b.Root, "answer.go")
			if e := os.WriteFile(source, []byte("package answer\nfunc Before() int {return 1}\n"), 0600); e != nil {
				t.Fatal(e)
			}
			baseline, e := exec.Command(worker, "scan", "--root", b.Root, "--verify").Output()
			if e != nil {
				t.Fatal(e)
			}
			revision := func(raw []byte) string {
				var v struct {
					Revision string `json:"revision"`
				}
				if e := json.Unmarshal(raw, &v); e != nil {
					t.Fatal(e)
				}
				return v.Revision
			}
			old := revision(baseline)
			if old == "" {
				t.Fatal("baseline revision absent")
			}
			if e = os.WriteFile(source, []byte("package answer\nfunc After() int {return 2}\n"), 0600); e != nil {
				t.Fatal(e)
			}
			job := terminal(t, m, who, call(t, m, who, b, "scan", `{"verify":true}`).ID)
			if job.State != "failed" || job.Error == nil || job.Error.Code != "io_failure" || job.Error.Retryable || !job.OutcomeUnknown {
				t.Fatal(job)
			}
			current, e := exec.Command(worker, "status", "--root", b.Root).Output()
			if e != nil {
				t.Fatal(e)
			}
			if mode == "real-before-call" {
				if revision(current) != old {
					t.Fatal("undispatched scan changed published revision")
				}
			} else {
				raw, e := os.ReadFile(receipt)
				if e != nil {
					t.Fatal(e)
				}
				var observed p.Frame
				if json.Unmarshal(raw, &observed) != nil || observed.Error != nil {
					t.Fatalf("real worker did not report commit: %s", raw)
				}
				if revision(current) == old || revision(observed.Result) != revision(current) {
					t.Fatalf("lost success did not preserve actual publication: status=%s receipt=%s", current, raw)
				}
			}
		})
	}
}
