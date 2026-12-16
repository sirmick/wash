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

func TestPlacesInheritance(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	o := newOrganization(nil)
	link := func(app, id, group string) {
		t.Helper()
		if ok, _ := o.link(wire.Sender{AppID: "com.wash." + app, InstanceID: id}, group); !ok {
			t.Fatal("missing link", id)
		}
	}
	record := func(app, id, name string) {
		t.Helper()
		if err := o.record(wire.ObserveRosterEntry{App: "com.wash." + app, InstanceID: id}, "agent", activity.Brief{Project: name}, activity.Meta{}); err != nil {
			t.Fatal(err)
		}
	}
	record("ai", "agent", "Main")
	link("ai", "agent", "group1")
	link("fm", "files", "group1") // No observation.
	link("edit", "editor", "group1")
	record("edit", "editor", "Misleading folder name")
	link("term", "terminal", "group1")
	if len(o.projects) != 1 {
		t.Fatalf("redundant projects: %+v", o.projects)
	}
	parent := o.members["agent"].Project
	for _, id := range []string{"files", "editor", "terminal"} {
		if o.members[id].Project != parent {
			t.Fatalf("%s not grouped", id)
		}
	}
	split := "Separate"
	if err := o.apply(edit{Instance: "editor", Project: &split}); err != nil {
		t.Fatal(err)
	}
	move := "New home"
	if err := o.apply(edit{Instance: "agent", Project: &move}); err != nil {
		t.Fatal(err)
	}
	if o.projects[o.members["editor"].Project].Name != split || o.projects[o.members["files"].Project].Name != move {
		t.Fatal("manual override or inherited membership lost")
	}
	yes := true
	if err := o.apply(edit{ID: o.members["agent"].Project, Excluded: &yes}); err != nil {
		t.Fatal(err)
	}
	o.forget("terminal")
	link("term", "replacement", "group1")
	if !o.excluded("replacement") || o.excluded("editor") {
		t.Fatal("wrong privacy policy")
	}
	link("ai", "other", "group2")
	link("fm", "otherfiles", "group2")
	record("fm", "otherfiles", "Provisional")
	record("ai", "other", "Second")
	if o.projects[o.members["otherfiles"].Project].Name != "Second" {
		t.Fatal("late agent did not win")
	}
	link("edit", "otheredit", "group2")
	o.forget("other")
	link("term", "later", "group2")
	if o.projects[o.members["later"].Project].Name != "Second" {
		t.Fatal("remaining peers lost their project")
	}
	if ok, _ := o.link(wire.Sender{AppID: "com.wash.test", InstanceID: "unknown"}, "group1"); ok {
		t.Fatal("accepted unrelated app")
	}
}

func TestFilesBriefProjectsOnlyExportedDirectory(t *testing.T) {
	e := wire.ObserveRosterEntry{App: "com.wash.fm"}
	first := wire.Observation{Source: wire.ObserveSourceExport, Content: `{"directory":"/src/wash","selection":["private"],"listing":"hidden"}`}
	got := compact(e, first, 1024)
	if got.Content != "/src/wash" || got.ContentType != "text/plain" || got.Revision == "" {
		t.Fatalf("unexpected directory observation: %+v", got)
	}
	first.Content = `{"directory":"/src/wash","selection":[]}`
	if compact(e, first, 1024).Revision != got.Revision {
		t.Fatal("selection changed revision")
	}
	for _, bad := range []wire.Observation{
		{Source: wire.ObserveSourceAppState, Content: `{"path":"selected.txt"}`},
		{Source: wire.ObserveSourceExport, Content: `{"path":"selected.txt"}`},
		{Source: wire.ObserveSourceExport, Content: first.Content, Truncated: true},
		{Source: wire.ObserveSourcePtyTail, Content: "private"},
	} {
		if x := compact(e, bad, 1024); x.Source != wire.ObserveSourceNone || x.Content != "" {
			t.Fatalf("unexpected fallback: %+v", x)
		}
	}
}
