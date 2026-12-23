package sourcegraphd

import (
	"strings"
	"testing"
	"time"
)

func TestWorkerProgressIsNonterminalAndCancelable(t *testing.T) {
	t.Setenv("SOURCE_FIXTURE_MODE", "progress")
	m, who, binding := setup(t)
	j := call(t, m, who, binding, "scan", "{}")
	deadline := time.Now().Add(3 * time.Second)
	for {
		r := m.Job(who, j.ID, false)
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		if len(r.Job.Progress) > 0 {
			if r.Job.State != "running" || r.Job.Sequence < 2 || !strings.Contains(string(r.Job.Progress), "Indexing source files") {
				t.Fatal(r.Job)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress received")
		}
		time.Sleep(time.Millisecond)
	}
	if r := m.Job(who, j.ID, true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if r := terminal(t, m, who, j.ID); r.State != "canceled" {
		t.Fatal(r)
	}
}
