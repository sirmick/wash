package agentd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/swarm"
)

func TestWashResetOverridesProviderCommand(t *testing.T) {
	if got := publicCommands(nil); len(got) != 1 || got[0].Name != "reset" {
		t.Fatal(got)
	}
	got := publicCommands([]acp.AvailableCommand{{Name: "reset", Description: "provider command"}, {Name: "review"}})
	if len(got) != 2 || got[0].Name != "reset" || got[0].Description == "provider command" || got[1].Name != "review" {
		t.Fatal(got)
	}
}

func TestResetBusyDoesNotSendCommand(t *testing.T) {
	_, h, a := scheduledAdapter(t)
	h.submitPrompt(turn{text: "report"})
	p := a.next(t)
	h.requestReset()
	a.end(p, "end_turn")
	waitIdle(t, h)
	a.none(t, 10*time.Millisecond)
	if lookupHosted(h.key) != h {
		t.Fatal("busy session retired")
	}
}

func TestResetRefusesActiveTeam(t *testing.T) {
	s, h, _ := scheduledAdapter(t)
	store, err := swarm.Open(filepath.Join(t.TempDir(), "team.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Setup(h.sessionID, h.agent, h.cwd, "Team", ""); err != nil {
		t.Fatal(err)
	}
	original := workspaces
	workspaces = &workspaceService{store: store}
	defer func() { workspaces = original }()
	var settings restartSettings
	settings.capture(h)
	if _, err := s.resetSession(settings, h.sessionID, "", h, nil); err == nil {
		t.Fatal("reset should not close a team")
	}
	if store.SharedView(h.sessionID) == nil || lookupHosted(h.key) != h {
		t.Fatal("lost active team")
	}
}

func TestManualResetPreservesScheduledTask(t *testing.T) {
	s := testSchedules(t)
	h := &hosted{sessionID: "old", agent: "codex"}
	v := addSchedule(t, s, h, "continue")
	paused, err := s.edit("pause", v, h, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.moveSchedule("old", "new", ""); err != nil {
		t.Fatal(err)
	}
	paused.SessionID = "new"
	if len(s.views("old")) != 0 || s.views("new")[0] != paused {
		t.Fatal(s.views(""))
	}
	if _, err := s.edit("remove", paused, nil, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.moveSchedule("new", "another", v.ID); err == nil {
		t.Fatal("removed task revived")
	}
}
