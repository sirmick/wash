package agentd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/internal/workspacemcp"
)

func TestBlueAvailabilityAndLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	path := filepath.Join(home, "models_cache.json")
	if models := blueModels(); len(models) != 0 {
		t.Fatal(models)
	}
	if err := os.WriteFile(path, []byte(`{"models":[
 {"slug":"sol","available_access_programs":{"cyber":["standard","daybreak_blue"],"daybreak_availability":"available"}},
 {"slug":"astra","available_access_programs":{"cyber":["standard"],"daybreak_availability":"unavailable_for_model"}},
 {"slug":"pending","available_access_programs":{"cyber":["daybreak_blue"],"daybreak_availability":"enrollment_required"}},
 {"slug":"red","available_access_programs":{"cyber":["daybreak_red"],"daybreak_availability":"available"}}
 ]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if models := blueModels(); !reflect.DeepEqual(models, []string{"sol"}) {
		t.Fatal(models)
	}
	req := agentproto.AgentStart{Catalog: "openai", Model: "sol", LaunchOptions: map[string]string{"access_program": "daybreak_blue"}}
	_, l, err := startProfile(agentpolicy.Policy{}, req)
	if err != nil || l.selection == nil || l.selection.Model != "sol" {
		t.Fatalf("%+v %v", l, err)
	}
	if validateOptions(nil, "", "sol", req.LaunchOptions) == nil || validateOptions(codexDriver{}.Options(), "custom", "sol", req.LaunchOptions) == nil {
		t.Fatal("accepted unrelated connection")
	}
	req.Model = "astra"
	if _, _, err = startProfile(agentpolicy.Policy{}, req); err == nil {
		t.Fatal("accepted unsupported model")
	}
	req.LaunchOptions = nil
	if _, l, err = startProfile(agentpolicy.Policy{}, req); err != nil || l.selection != nil {
		t.Fatalf("ordinary launch: %+v %v", l, err)
	}
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if blueModels() != nil {
		t.Fatal("stale availability survived malformed cache")
	}
}

func TestBlueLaunchConfig(t *testing.T) {
	t.Setenv("CODEX_CONFIG", `{"keep":42,"model":"astra"}`)
	driver := codexDriver{}
	sel := &agentproto.LaunchSelection{Model: "sol", Values: map[string]string{"access_program": "daybreak_blue"}}
	env, err := driver.Prepare(nil, agentpolicy.Policy{Launch: &agentpolicy.LaunchPrefs{CodexContextLength: 64000}}, sel)
	if err != nil || len(env) != 1 || env[0] != `CODEX_CONFIG={"daybreak":true,"keep":42,"model":"sol","model_context_window":64000}` {
		t.Fatalf("%v %v", env, err)
	}
	if normal, err := driver.Prepare(nil, agentpolicy.Policy{}, nil); err != nil || normal != nil {
		t.Fatal("leaked into standard launch")
	}
	opts := []acp.ConfigOption{{Category: "model", CurrentValue: "sol"}}
	if driver.Verify(*sel, opts) != nil || driver.Verify(*sel, nil) == nil || driver.Verify(agentproto.LaunchSelection{Model: "astra"}, opts) == nil {
		t.Fatal("Blue model verification")
	}
}

func TestBlueResume(t *testing.T) {
	withStateDir(t)
	w := swarm.Workspace{Lead: "leader", Catalog: "openai"}
	member := swarm.Member{ID: "worker", LaunchSettings: &swarm.AgentProfile{Provider: "codex", LaunchOptions: map[string]string{"access_program": "daybreak_blue"}, Model: "sol"}}
	if l := memberLaunch(w, member); !l.member || l.selection == nil || l.selection.Model != "sol" {
		t.Fatalf("member: %+v", l)
	}
	h := hosted{agent: "codex", catalog: "openai-pro", model: "coding", selection: &agentproto.LaunchSelection{Model: "sol", Values: member.LaunchSettings.LaunchOptions}}
	bindTranscript("acp:blue", "sess-blue", h.record(), t.TempDir(), time.Now())
	waitForTranscriptWrites()
	meta, ok := readSessionMeta(transcriptPath("sess-blue"))
	if !ok || meta.Selection == nil || meta.Selection.Model != "sol" || meta.Selection.Values["access_program"] != "daybreak_blue" || meta.LaunchModel != "coding" {
		t.Fatalf("resume metadata: %+v", meta)
	}
}

func TestBlueWorkspaceSelectionIsPerMember(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("CODEX_HOME", root)
	withPolicy(t, agentpolicy.Policy{})
	if err := os.WriteFile(filepath.Join(root, "models_cache.json"), []byte(`{"models":[{"slug":"sol","available_access_programs":{"cyber":["daybreak_blue"],"daybreak_availability":"available"}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := swarm.Open(filepath.Join(root, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	ws := &workspaceService{store: s}
	sel := &agentproto.LaunchSelection{Model: "sol", Values: map[string]string{"access_program": "daybreak_blue"}}
	h := &hosted{sessionID: "lead", agent: "codex", catalog: "openai", model: "sol", selection: sel, cwd: root}
	_, err = ws.call(context.Background(), h, workspacemcp.Call{Name: "workspace_configure", Arguments: json.RawMessage(`{
 "workspace":{"name":"Test"},
 "members":{
   "opted":{"name":"Opted","model":"sol","instructions":"Wait","lifetime":"resident","launch_options":{"access_program":"daybreak_blue"}},
   "ordinary":{"name":"Ordinary","model":"sol","instructions":"Wait","lifetime":"resident"}
 }}`)})
	if err != nil {
		t.Fatal(err)
	}
	w := s.View("lead")
	for _, id := range []string{w.Lead, "opted", "ordinary"} {
		m := swarm.GetMember(w, id)
		if m == nil {
			t.Fatalf("missing %s", id)
		}
		got := memberLaunch(*w, *m).selection
		if id == "ordinary" && got != nil || id != "ordinary" && !reflect.DeepEqual(got, sel) {
			t.Fatalf("%s launch: %+v", id, got)
		}
	}
}

func TestDaybreakOffClearsTranscriptSelection(t *testing.T) {
	withStateDir(t)
	h := hosted{agent: "codex", sessionID: "blue-off", cwd: t.TempDir(), selection: &agentproto.LaunchSelection{Model: "sol", Values: blueValues()}}
	bindTranscript("acp:before-blue-off", h.sessionID, h.record(), h.cwd, t0)
	appendPrompt("acp:before-blue-off", "keep this", t0)
	defer releaseTranscript("acp:before-blue-off")
	defer releaseTranscript("acp:after-blue-off")
	record := launchRecord{Agent: "codex", replaceSelection: true}
	if err := reconcileResume("acp:after-blue-off", h.sessionID, record, h.cwd, t0); err != nil {
		t.Fatal(err)
	}
	meta, ok := readSessionMeta(transcriptPath(h.sessionID))
	if !ok || meta.Selection != nil {
		t.Fatalf("stale launch selection: %+v", meta)
	}
	if events := snapshot("acp:after-blue-off"); len(events) != 1 || events[0].Text != "keep this" {
		t.Fatalf("lost original prompt: %+v", events)
	}
}
