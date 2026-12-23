package sourcegraphd

import (
	"context"
	"encoding/json"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
	"os"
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
	status := terminal(t, m, who, call(t, m, who, b, "status", "{}").ID)
	if status.State != "succeeded" {
		t.Fatal(status)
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
