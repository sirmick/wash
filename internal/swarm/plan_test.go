package swarm

import (
	"path/filepath"
	"strings"
	"testing"
)

func planStore(t *testing.T) (*Store, string) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.Setup("lead", "claude", t.TempDir(), "Plan", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate("lead", true, func(w *Workspace, m *Member) error {
		w.Members = append(w.Members,
			Member{ID: "arch", Name: "Architect", Role: "architect", Session: "arch-s", State: "available", Lifetime: "resident"},
			Member{ID: "impl", Name: "Implementer", Role: "implementer", Node: "A", Session: "impl-s", State: "available", Lifetime: "resident", Creator: m.ID},
			Member{ID: "red", Name: "Red team", Role: "reviewer", Node: "A", Session: "red-s", State: "available", Lifetime: "resident", Creator: m.ID})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, w.Lead
}

func str(s string) *string { return &s }

func setPlan(s *Store, session string, patches map[string]*NodePatch) error {
	return s.Mutate(session, false, func(w *Workspace, m *Member) error { return ApplyPlan(w, m, patches) })
}

// The shakedown's plan: three milestones, the middle one expanded into A, B
// and C, where C needs A and B.
func seed(t *testing.T, s *Store) {
	t.Helper()
	needs := func(ids ...string) *[]string { return &ids }
	err := setPlan(s, "lead", map[string]*NodePatch{
		"M1": {Title: str("Plan"), Template: str("milestone"), State: str("active")},
		"M2": {Title: str("Build"), Template: str("milestone"), Needs: needs("M1")},
		"M3": {Title: str("Ship"), Template: str("milestone"), Needs: needs("M2")},
		"A":  {Title: str("alpha.txt"), Parent: str("M2")},
		"B":  {Title: str("beta.txt"), Parent: str("M2")},
		"C":  {Title: str("gamma.txt"), Parent: str("M2"), Needs: needs("A", "B")},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlanValidationRefusesBrokenGraphs(t *testing.T) {
	s, _ := planStore(t)
	seed(t, s)
	before := s.Snapshot()
	for name, patch := range map[string]map[string]*NodePatch{
		"cycle":          {"A": {Needs: &[]string{"C"}}},
		"missing parent": {"D": {Title: str("d"), Parent: str("nope")}},
		"unknown need":   {"D": {Title: str("d"), Needs: &[]string{"nope"}}},
		"need ancestor":  {"A": {Needs: &[]string{"M2"}}},
		"parent cycle":   {"M2": {Parent: str("A")}},
		"bad state":      {"A": {State: str("Not Done")}},
		"bad template":   {"A": {Template: str("epic")}},
		"long body":      {"A": {Body: str(strings.Repeat("x", ReportLimit+1))}},
		"two lines":      {"A": {Title: str("a\nb")}},
		"needed node":    {"A": nil},
		"parent node":    {"M2": nil},
		"stale revision": {"A": {Title: str("x"), Expected: new(int64)}},
	} {
		if err := setPlan(s, "lead", patch); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	after := s.Snapshot()
	if len(after.Workspaces[0].Plan) != len(before.Workspaces[0].Plan) {
		t.Fatal("a refused change altered the plan")
	}
}

// Work starts only on a node whose needs are done, or with the reason
// recorded; it moves the node active, a result reported, and only the
// orchestrator sets done, with nothing open.
func TestWorkIsOnTheNodeAndNeedsGateTheStart(t *testing.T) {
	s, _ := planStore(t)
	seed(t, s)
	if _, err := s.Assign("lead", "impl", "C", "", "Write gamma", "", ""); err == nil || !strings.Contains(err.Error(), "needs") || !strings.Contains(err.Error(), "override") {
		t.Fatalf("C started before A and B: %v", err)
	}
	// M2's own need (M1) gates A too.
	if _, err := s.Assign("lead", "impl", "", "", "Write alpha", "", ""); err == nil || !strings.Contains(err.Error(), "M1") {
		t.Fatalf("A started inside an unstarted milestone: %v", err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"M1": {State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	a, err := s.Assign("lead", "impl", "", "", "Write alpha", "", "")
	if err != nil {
		t.Fatal(err)
	}
	w := s.View("lead")
	if a.Node != "A" || PlanNode(w, "A").State != "active" {
		t.Fatalf("assignment %+v, node %+v", a, PlanNode(w, "A"))
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"A": {State: str("done")}}); err == nil {
		t.Fatal("done with work open")
	}
	if err := s.Complete("impl-s", a.ID, "Wrote alpha.txt", false); err != nil {
		t.Fatal(err)
	}
	if got := PlanNode(s.View("lead"), "A").State; got != "reported" {
		t.Fatalf("A is %s after its result, want reported", got)
	}
	// The override is recorded on the node, with who and why.
	if _, err := s.Assign("lead", "red", "C", "fixture needs C early", "Review gamma", "", ""); err != nil {
		t.Fatal(err)
	}
	if o := PlanNode(s.View("lead"), "C").Overrides; len(o) != 1 || !strings.Contains(o[0], "fixture needs C early") || !strings.Contains(o[0], "Orchestrator") {
		t.Fatalf("override not recorded: %v", o)
	}
	// The decision covers C's later assignments: the implementer behind the
	// reviewer gives no second reason, and none is recorded (WASH-R21).
	if _, err := s.Assign("lead", "impl", "C", "", "Fix gamma", "", ""); err != nil {
		t.Fatalf("a second assignment on an overridden node: %v", err)
	}
	if o := PlanNode(s.View("lead"), "C").Overrides; len(o) != 1 {
		t.Fatalf("the covered start recorded an override: %v", o)
	}
}

func TestArchitectPlansOnlyWhatHasNotStarted(t *testing.T) {
	s, _ := planStore(t)
	seed(t, s)
	if err := setPlan(s, "arch-s", map[string]*NodePatch{"D": {Title: str("delta.txt"), Parent: str("M3")}, "B": {Body: str("see docs/beta.md")}}); err != nil {
		t.Fatalf("Architect could not plan unstarted nodes: %v", err)
	}
	if err := setPlan(s, "arch-s", map[string]*NodePatch{"M1": {Body: str("x")}}); err == nil {
		t.Fatal("Architect changed an active node")
	}
	if err := setPlan(s, "arch-s", map[string]*NodePatch{"B": {State: str("active")}}); err == nil {
		t.Fatal("Architect moved a node's state")
	}
	if err := setPlan(s, "impl-s", map[string]*NodePatch{"B": {Body: str("x")}}); err == nil {
		t.Fatal("an implementer edited the plan")
	}
}

func TestAcceptWritesTrailersAndNudgesTheNextMilestone(t *testing.T) {
	s, lead := planStore(t)
	seed(t, s)
	if err := setPlan(s, "lead", map[string]*NodePatch{"M1": {State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Assign("lead", "impl", "", "", "Write alpha", "", "")
	_ = s.Complete("impl-s", a.ID, "Wrote alpha.txt", false)
	r, _ := s.Assign("lead", "red", "", "", "Review alpha", "", "")
	_ = s.Complete("red-s", r.ID, "OK: alpha.txt says alpha\nno findings", false)
	if err := s.Mutate("lead", false, func(w *Workspace, m *Member) error {
		_, err := UpdateQA(w, m, QAUpdate{ID: "A-case", Action: "open", Node: "A", Title: "Case", Assignee: "impl", Body: "Lower case?"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var got Accepted
	if err := s.Mutate("lead", false, func(w *Workspace, m *Member) error {
		var err error
		got, err = Accept(w, m, "A", []Gate{{Command: "grep -q alpha words/alpha.txt", ExitCode: 0}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := "Plan-Node: A\nQA: A-case\nGates: grep -q alpha words/alpha.txt 0\nReviewed-by: Red team: OK: alpha.txt says alpha"
	if got.Trailers != want {
		t.Fatalf("trailers:\n%s\nwant:\n%s", got.Trailers, want)
	}
	if PlanNode(s.View("lead"), "A").State != "done" {
		t.Fatal("accept did not set done")
	}
	// B and C done: M2 is complete, and the orchestrator hears about it once.
	if err := setPlan(s, "lead", map[string]*NodePatch{"B": {State: str("done")}, "C": {State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"C": {Body: str("again")}}); err != nil {
		t.Fatal(err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"M2": {State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	complete, sketch := 0, 0
	for _, msg := range s.View("lead").Messages {
		if msg.Sender == "wash" && msg.Recipient == lead {
			if strings.Contains(msg.Body, "Every node in milestone M2") {
				complete++
			}
			if strings.Contains(msg.Body, "M3 (Ship) is next, still a sketch") {
				sketch++
			}
		}
	}
	if complete != 1 || sketch != 1 {
		t.Fatalf("nudges: complete %d, sketch %d", complete, sketch)
	}
}

func TestReplacePlanRefusedWhileWorkIsOpen(t *testing.T) {
	s, _ := planStore(t)
	seed(t, s)
	_ = setPlan(s, "lead", map[string]*NodePatch{"M1": {State: str("done")}})
	if _, err := s.Assign("lead", "impl", "", "", "Write alpha", "", ""); err != nil {
		t.Fatal(err)
	}
	err := s.Mutate("lead", false, func(w *Workspace, m *Member) error {
		return ReplacePlan(w, m, []Node{{ID: "X", Title: "x"}})
	})
	if err == nil || !strings.Contains(err.Error(), "open") {
		t.Fatalf("plan replaced under open work: %v", err)
	}
}

// The same reason to start early is one override on the node, however many
// members start on it; and a reviewer whose read-only restriction the
// adapter did not enforce says so in the Reviewed-by trailer it earns.
func TestOverridesRecordOnceAndUnenforcedReviewsSaySo(t *testing.T) {
	s, _ := planStore(t)
	seed(t, s)
	if err := setPlan(s, "lead", map[string]*NodePatch{"M1": {State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate("lead", true, func(w *Workspace, _ *Member) error {
		red := GetMember(w, "red")
		red.LaunchSettings = &AgentProfile{Provider: "claude", Capability: "reviewer"}
		red.Applied = &Applied{Enforcement: "unverified"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"impl", "red"} {
		if _, err := s.Assign("lead", member, "C", "the owner wants gamma drafted alongside", "Start gamma", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if o := PlanNode(s.View("lead"), "C").Overrides; len(o) != 1 {
		t.Fatalf("one decision, %d overrides: %v", len(o), o)
	}
	r, err := s.Assign("lead", "red", "A", "", "Review alpha", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// The queued review runs after the override one; resolve that first.
	for _, a := range s.View("lead").Assignments {
		if a.Member == "red" && a.Node == "C" {
			_ = s.Complete("red-s", a.ID, "Gamma looked at.", false)
		}
	}
	if err := s.Complete("red-s", r.ID, "OK, no findings", false); err != nil {
		t.Fatal(err)
	}
	var got Accepted
	if err := s.Mutate("lead", false, func(w *Workspace, m *Member) error {
		var err error
		got, err = Accept(w, m, "A", nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Trailers, "Reviewed-by: Red team: OK, no findings [enforcement unverified]") {
		t.Fatalf("trailers:\n%s", got.Trailers)
	}
}

// An id used again for new work used to rewrite a finished node in place
// (switch-fw P6-14). A new title on reported or done work is refused unless
// the caller says it means that node; state-only and same-title edits pass.
func TestNewTitleOnFinishedNodeIsRefusedAsAReusedID(t *testing.T) {
	s, _ := planStore(t)
	if err := setPlan(s, "lead", map[string]*NodePatch{"P14": {Title: str("Old work"), State: str("done")}}); err != nil {
		t.Fatal(err)
	}
	err := setPlan(s, "lead", map[string]*NodePatch{"P14": {Title: str("New work")}})
	if err == nil || !strings.Contains(err.Error(), "new id") {
		t.Fatalf("reused id over done work = %v, want a refusal naming a new id", err)
	}
	if n := PlanNode(s.View("lead"), "P14"); n.Title != "Old work" {
		t.Fatalf("title changed anyway: %q", n.Title)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"P14": {Title: str("Old work"), Body: str("note")}}); err != nil {
		t.Fatalf("same title refused: %v", err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"P14": {Title: str("Renamed"), Update: true}}); err != nil {
		t.Fatalf("update:true refused: %v", err)
	}
	rev := PlanNode(s.View("lead"), "P14").Revision
	if err := setPlan(s, "lead", map[string]*NodePatch{"P14": {Title: str("Again"), Expected: &rev}}); err != nil {
		t.Fatalf("expected_revision refused: %v", err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"T1": {Title: str("Todo")}}); err != nil {
		t.Fatal(err)
	}
	if err := setPlan(s, "lead", map[string]*NodePatch{"T1": {Title: str("Todo, renamed")}}); err != nil {
		t.Fatalf("retitle of unstarted node refused: %v", err)
	}
}

// A reviewer's renewed verdict replaces the one it renews at acceptance,
// with the checkout it reviewed; a result's first line is the fallback
// (Redoubt WASH-R23: the trailer kept a round-4 BLOCK after an OK by message).
func TestAcceptCitesTheNewestStatedVerdict(t *testing.T) {
	s, lead := planStore(t)
	seed(t, s)
	a, err := s.Assign("lead", "red", "A", "test", "Review A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Complete("red-s", a.ID, "BLOCK: off-by-one in the loop\nDetails…", false); err != nil {
		t.Fatal(err)
	}
	accept := func() string {
		var out Accepted
		if err := s.Mutate("lead", true, func(w *Workspace, m *Member) error {
			var e error
			out, e = Accept(w, m, "A", nil)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return out.Trailers
	}
	if tr := accept(); !strings.Contains(tr, "Reviewed-by: Red team: BLOCK: off-by-one") {
		t.Fatalf("fallback trailer = %q", tr)
	}
	if err := s.Mutate("red-s", false, func(w *Workspace, m *Member) error {
		return SetVerdict(w, m, "A", "OK, fixed in round 5", &Identity{Commit: "0123456789abcdef", Branch: "wp-a"})
	}); err != nil {
		t.Fatal(err)
	}
	if tr := accept(); !strings.Contains(tr, "Reviewed-by: Red team: OK, fixed in round 5 (reviewed wp-a at 0123456789ab, clean)") || strings.Contains(tr, "BLOCK") {
		t.Fatalf("renewed trailer = %q", tr)
	}
	if err := s.Mutate("impl-s", false, func(w *Workspace, m *Member) error { return SetVerdict(w, m, "A", "OK", nil) }); err == nil {
		t.Fatal("an implementer gave a verdict")
	}
	_ = lead
}

// An owner decision that names the nodes it blocks holds those nodes, not
// its asker: they cannot start or be accepted until it is answered, and the
// asker's mail still flows (Redoubt WASH-R27). The orchestrator is never
// held by its own question.
func TestDecisionBlocksTheNodesItNames(t *testing.T) {
	s, lead := planStore(t)
	seed(t, s)
	ask := func(session string, blocks []string) string {
		t.Helper()
		id := ""
		if err := s.Mutate(session, false, func(w *Workspace, m *Member) error {
			msg, err := AddMessage(w, m.ID, "human", "decision_request", "Which codec?", "", "", "")
			if err == nil {
				msg.Blocks, id = blocks, msg.ID
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	d := ask("impl-s", []string{"C"})
	if unmet := Unmet(s.View("lead"), "C"); !strings.Contains(strings.Join(unmet, ";"), "the owner's decision "+d) {
		t.Fatalf("unmet C = %v", unmet)
	}
	if _, err := s.Send("lead", "impl", "instruction", "carry on with A", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if batch, _ := s.Next("impl-s"); len(batch) == 0 {
		t.Fatal("the asker was held although its question names the nodes it blocks")
	}
	if err := s.Mutate("lead", true, func(w *Workspace, m *Member) error { _, e := Accept(w, m, "C", nil); return e }); err == nil || !strings.Contains(err.Error(), d) {
		t.Fatalf("accept of a blocked node = %v", err)
	}

	ask("lead", nil)
	if _, err := s.Send("impl-s", lead, "question", "which board first?", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if batch, _ := s.Next("lead"); len(batch) == 0 {
		t.Fatal("the orchestrator was held by its own question")
	}
}
