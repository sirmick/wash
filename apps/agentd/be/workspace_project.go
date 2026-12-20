package agentd

import (
	"bytes"
	"fmt"
	"log"
	"maps"
	"time"

	"github.com/sirmick/wash/internal/agentproto"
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
		if err == nil && !maps.EqualFunc(files, last.files, bytes.Equal) {
			err = swarmgit.Commit(w.Root, files, swarmgit.Event(&w, last.files, files))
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
