package commander

import (
	"context"
	"github.com/sirmick/wash/pkg/inference"
	"github.com/sirmick/wash/pkg/inference/activity"
	"github.com/sirmick/wash/pkg/wire"
	"os"
	"strings"
	"testing"
)

func TestOrganizationPinsAndPrivacy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	o := newOrganization(nil)
	first := wire.ObserveRosterEntry{InstanceID: "i-1", App: "com.wash.term"}
	second := wire.ObserveRosterEntry{InstanceID: "i-2", App: "com.wash.edit"}
	generated := activity.Brief{Project: "Development", Title: "Build\njob", Goal: "Review results"}
	for _, e := range []wire.ObserveRosterEntry{first, second} {
		if err := o.record(e, "pty-tail", generated, activity.Meta{Provider: "fake"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(o.projects) != 1 || o.publish(State{}).Titles["i-2"] != "Build job" {
		t.Fatalf("automatic %+v", o)
	}
	pin, project := "Keep me", "Website"
	if err := o.apply(edit{Instance: "i-1", Pin: &pin, Project: &project}); err != nil {
		t.Fatal(err)
	}
	if err := o.record(first, "pty-tail", generated, activity.Meta{}); err != nil {
		t.Fatal(err)
	}
	id := o.members["i-1"].Project
	if o.projects[id].Name != "Website" {
		t.Fatal("manual membership was changed by the model")
	}
	st := o.publish(State{Settings: Settings{OriginalTitles: true}})
	if len(st.Titles) != 1 || st.Titles["i-1"] != "Keep me" {
		t.Fatalf("pins: %v", st.Titles)
	}
	yes := true
	if err := o.apply(edit{ID: id, Excluded: &yes}); err != nil {
		t.Fatal(err)
	}
	if !o.excluded("i-1") || o.excluded("i-2") {
		t.Fatal("wrong project excluded")
	}
	file, err := os.Stat(projectPath())
	if err != nil || file.Mode().Perm() != 0600 {
		t.Fatalf("project config: %v %v", file, err)
	}
	next := newOrganization(nil)
	if !next.projects[id].Excluded || len(next.members) > 0 {
		t.Fatalf("reused a transient ID or lost a project: %+v", next)
	}
	o.forget("i-1")
	if _, found := o.members["i-1"]; found {
		t.Fatal("retained dead window")
	}
}

func TestCompactStateAndTail(t *testing.T) {
	e := wire.ObserveRosterEntry{Title: "Editor", App: "com.wash.edit"}
	if got := compact(e, wire.Observation{Source: "pty-tail", Content: "sensitive"}, 1024); got.Content != "" {
		t.Fatal("file metadata included an embedded PTY")
	}
	obs := wire.Observation{Source: wire.ObserveSourceAppState, Content: `{"active":"/proj/index.ts","query":"private","contents":"do not include"}`}
	a := compact(e, obs, 1024)
	if a.Content != "/proj/index.ts" {
		t.Fatalf("app state leaked: %s", a.Content)
	}
	b := compact(wire.ObserveRosterEntry{App: "com.wash.term"}, wire.Observation{Source: "pty-tail", Content: "old🙂new"}, 5)
	if !b.Truncated || b.Content != "new" {
		t.Fatalf("invalid tail %q", b.Content)
	}
}

func TestBudgetIncludesRepairAndManualHonoursPrivacy(t *testing.T) {
	w := newWorld()
	w.answer = func(inference.Request) string { return "invalid" }
	s := newScheduler(w.deps(), Settings{BudgetPerHour: 1, Disabled: []string{"files"}})
	s.manual()
	rep := s.tick(context.Background())
	if len(w.requests) != 1 || rep.requests != 1 || rep.observed != 1 || rep.skipped != "hourly budget spent" {
		t.Fatalf("repair bypassed budget %+v", rep)
	}
	if strings.Contains(w.requests[0].Input[0].Text, "a.go") {
		t.Fatal("disabled window sent")
	}
	w.info.Local = false
	s.manual()
	if rep = s.tick(context.Background()); !strings.Contains(rep.skipped, "hosted") {
		t.Fatalf("manual bypassed remote gate: %+v", rep)
	}
}

func TestTurnsOnlyWakeOnDistinctEvents(t *testing.T) {
	s := newScheduler(newWorld().deps(), on())
	s.turn(10)
	s.turn(10)
	if len(s.wake) != 0 {
		t.Fatal("counted duplicate turn")
	}
	s.turn(11)
	if len(s.wake) != 1 {
		t.Fatal("no wake after two turns")
	}
	<-s.wake
	s.setSettings(Settings{Automatic: true, Disabled: []string{"agent"}})
	<-s.wake
	s.turn(12)
	s.turn(13)
	if len(s.wake) != 0 {
		t.Fatal("disabled category woke scheduler")
	}
}
