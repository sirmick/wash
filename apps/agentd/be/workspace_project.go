package agentd

import (
	"bytes"
	"fmt"
	"log"
	"maps"
	"time"

	"github.com/sirmick/wash/internal/agentproto"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/internal/swarmgit"
	"github.com/sirmick/wash/pkg/wire"
)

type projectSave struct {
	files   swarmgit.Files
	ended   bool
	failure string
}

// Git may be slow. Keep it off the dispatch loop and coalesce changes
// without postponing a busy team's save indefinitely.
func (ws *workspaceService) projectLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ws.done:
			ws.saveProjects()
			return
		case <-tick.C:
			ws.saveProjects()
		}
	}
}

func (ws *workspaceService) saveProjects() {
	ws.projectMu.Lock()
	defer ws.projectMu.Unlock()
	if ws.saved == nil {
		ws.saved = make(map[string]projectSave)
	}
	for _, w := range ws.store.Shared().Workspaces {
		if w.CodeRepo == "" || w.CodeRepo == w.Root || w.Archive != "" {
			continue
		}
		last := ws.saved[w.ID]
		if last.ended {
			continue
		}
		plan, err := encodePlanFile(&w)
		var files swarmgit.Files
		if err == nil {
			files, err = swarmgit.ProjectFiles(&w, plan)
		}
		changed := err == nil && !maps.EqualFunc(files, last.files, bytes.Equal)
		if changed {
			err = swarmgit.Commit(w.Root, files, swarmgit.Event(&w, last.files, files))
		}
		if changed || err != nil || last.failure != "" {
			ws.mu.Lock()
			if ws.projectStatus == nil {
				ws.projectStatus = make(map[string]agentproto.QADocumentStatus)
			}
			status := ws.projectStatus[w.ID]
			status.Path = w.Root
			if err != nil {
				status.State, status.Error = "error", err.Error()
			} else {
				status.State, status.Error, status.Updated = "saved", "", time.Now().UnixMilli()
			}
			ws.projectStatus[w.ID] = status
			ws.mu.Unlock()
		}
		if err != nil {
			if last.failure == err.Error() {
				continue
			}
			last.failure = err.Error()
			ws.saved[w.ID] = last
			log.Printf("agentd: workspace %s save: %v", w.ID, err)
			if ws.conn != nil {
				desktop(ws.conn, agentproto.Notify{Title: w.Name + " · Git save failed", Body: fmt.Sprintf("%v. Retrying from local state.", err), Level: wire.NotifyLevelError})
			}
			continue
		}
		ws.saved[w.ID] = projectSave{files: files, ended: w.State == "ended"}
	}
}

// One read per managed member per interval, shared by every open window.
// Keep slow checkouts off both dispatch and project saves. Reading a frame
// must never create audit refs or restamp a submitted result.
func (ws *workspaceService) worktreeLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ws.done:
			return
		case <-tick.C:
			ws.refreshWorktrees()
		}
	}
}

func (ws *workspaceService) refreshWorktrees() {
	// The last frame for each open window already holds an immutable
	// snapshot. Copy the pointers, releasing publishMu before calling Git.
	visible := make(map[string]*swarm.Workspace)
	ws.publishMu.Lock()
	for _, frame := range ws.unchanged {
		if w := frame.workspace; w != nil && w.CodeRepo != "" && w.State != "ended" {
			visible[w.ID] = w
		}
	}
	ws.publishMu.Unlock()
	views := make(map[string]map[string]agentproto.WorktreeStatus)
	for _, w := range visible {
		rows := make(map[string]agentproto.WorktreeStatus)
		for _, m := range w.Members {
			if m.Checkout == nil || m.State == "ended" || m.Session == "" {
				continue
			}
			rows[m.ID] = worktreeStatus(w, &m)
		}
		views[w.ID] = rows
	}
	ws.mu.Lock()
	ws.worktrees = views
	ws.mu.Unlock()
}

func worktreeStatus(w *swarm.Workspace, m *swarm.Member) agentproto.WorktreeStatus {
	id := swarmgit.ReadIdentity(m.Cwd)
	s := agentproto.WorktreeStatus{Branch: id.Branch, Commit: id.Commit, Dirty: id.Dirty, Untracked: id.Untracked, Error: id.Unavailable}
	if s.Error == "" {
		var err error
		s.Ahead, s.Behind, err = swarmgit.Distance(m.Cwd, w.Target)
		s.Backing = swarmgit.RemoteBacking(m.Cwd, id.Commit)
		if err != nil {
			s.Error = err.Error()
		}
	}
	return s
}
