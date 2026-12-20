package agentd

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/internal/swarmgit"
	"github.com/sirmick/wash/internal/workspacemcp"
)

func TestManagedWorkspace(t *testing.T) {
	withStateDir(t)
	reset()
	withState(t, 1)
	t.Setenv("WASH_SCHEDULE_HELPER", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Wash Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "wash@example.org")
	t.Setenv("GIT_COMMITTER_NAME", "Wash Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "wash@example.org")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bin, err := os.Executable()
	check(err)
	wrapper := filepath.Join(t.TempDir(), "fake")
	check(os.WriteFile(wrapper, []byte(`#!/bin/sh
if [ "$WASH_MEMBER" = retry ] && [ ! -f "$TMPDIR/tried" ]; then
    touch "$TMPDIR/tried"
    exit 1
fi
echo "$WASH_MEMBER $PWD $WASH_WORKTREE_CODE $WASH_PORT_BASE" > "$TMPDIR/env"
exec "`+bin+`" -test.run='^TestScheduleACPHelper$'
`), 0755))
	withPolicy(t, agentpolicy.Policy{Agents: map[string]agentpolicy.AgentConfig{"claude": {Command: wrapper}}})
	git := func(dir string, args ...string) string {
		t.Helper()
		b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatalf("git %v: %s: %v", args, b, e)
		}
		return strings.TrimSpace(string(b))
	}
	root, code := t.TempDir(), t.TempDir()
	for _, dir := range []string{root, code} {
		git(dir, "init", "-qb", "main")
		git(dir, "commit", "--allow-empty", "-qm", "baseline")
	}
	base := git(code, "rev-parse", "HEAD")
	state := filepath.Join(t.TempDir(), "store")
	store, e := swarm.Open(state)
	check(e)
	ws := &workspaceService{store: store}
	h := &hosted{sessionID: "lead", agent: "claude", catalog: "anthropic", cwd: root, extraRoots: []string{code}}
	call := func(who *hosted, name string, args any) any {
		t.Helper()
		result, e := ws.call(context.Background(), who, workspacemcp.Call{Name: name, Arguments: mustJSON(args)})
		if e != nil {
			t.Fatalf("%s %v: %v", name, args, e)
		}
		return result
	}
	setup := map[string]any{"workspace": map[string]string{"name": "test"}, "code_repo": code}
	call(h, "workspace_configure", setup)
	call(h, "plan_set", map[string]any{"nodes": map[string]any{"build": map[string]string{"title": "Build"}}})
	member := func(key string) *swarm.Member { return swarm.GetMember(ws.store.View("lead"), key) }
	launch := func(key string, spec map[string]string) *swarm.Member {
		t.Helper()
		spec["name"], spec["instructions"], spec["node"], spec["lifetime"] = key, "Do the job", "build", "resident"
		args := map[string]any{"members": map[string]any{key: spec}, "preview": true}
		before := git(code, "worktree", "list")
		call(h, "workspace_configure", args)
		if before != git(code, "worktree", "list") {
			t.Fatal("preview created worktree")
		}
		delete(args, "preview")
		outcome := call(h, "workspace_configure", args)
		m := member(key)
		if m == nil || m.State != "available" {
			t.Fatalf("launch %+v: %v", m, outcome)
		}
		t.Cleanup(hostedBySession(m.Session).retire)
		return m
	}
	call(h, "message_send", map[string]any{"recipient": "orchestrator", "type": "question", "body": "What should we test?", "qa": map[string]string{"id": "q", "node": "build", "action": "open", "title": "Scope"}})
	impl := launch("worker", map[string]string{"task": "build it"})
	if impl.Checkout.Base != base || impl.Cwd == root || impl.Cwd == code {
		t.Fatalf("bad checkout: %+v", impl)
	}
	env, e := os.ReadFile(filepath.Join(impl.Checkout.Runtime, "env"))
	check(e)
	if !strings.Contains(string(env), "worker "+impl.Cwd+" "+impl.Cwd+" 12000") {
		t.Fatalf("env: %s", env)
	}
	check(os.WriteFile(filepath.Join(impl.Cwd, "change"), []byte("keep"), 0644))
	ws.unchanged = map[string]publishedFrom{"window": {workspace: store.SharedView("lead")}}
	ws.refreshWorktrees()
	wid := store.View("lead").ID
	if live := ws.worktrees[wid][impl.ID]; !live.Untracked || live.Branch != impl.Checkout.Branch {
		t.Fatalf("live tree: %+v", live)
	}
	call(hostedBySession(impl.Session), "member_update", map[string]string{"handoff": "keep building"})
	end := map[string]any{"action": "end", "member_ids": []string{"worker"}}
	call(h, "member_control", end)
	if member("worker").State == "ended" {
		t.Fatal("lost dirty tree")
	}
	end["force"] = true
	call(h, "member_control", end)
	sha := git(impl.Cwd, "rev-parse", "HEAD")
	if sha == base || git(impl.Cwd, "show", "HEAD:change") != "keep" {
		t.Fatal("no WIP commit")
	}
	ws.saveProjects()
	checkpoint := git(root, "rev-parse", "HEAD")
	check(os.Mkdir(filepath.Join(root, "instructions"), 0755))
	check(os.WriteFile(filepath.Join(root, "instructions/workspace.toml"), []byte("[roles.implementer]\ninstructions = 'New owner guidance'\n"), 0644))
	next := launch("next", map[string]string{"handoff_from": "worker"})
	a := ws.store.View("lead").Assignments[0]
	if !strings.HasPrefix(next.Instructions, "New owner guidance") || next.Cwd != impl.Cwd || a.Member != next.ID || !a.Open() {
		t.Fatalf("failed transfer %+v", a)
	}
	call(hostedBySession(next.Session), "member_update", map[string]any{"assignment_results": []map[string]string{{"action": "complete", "id": a.ID, "body": "built"}}})
	git(next.Cwd, "commit", "--allow-empty", "-qm", "later")
	review := launch("review", map[string]string{"role": "reviewer", "review_of": "next"})
	if review.Checkout.Port == next.Checkout.Port || git(review.Cwd, "rev-parse", "HEAD") != sha || git(review.Cwd, "branch", "--show-current") != "" {
		t.Fatal("review was not pinned")
	}
	git(code, "commit", "--allow-empty", "-qm", "advance target")
	ws.unchanged["window"] = publishedFrom{workspace: store.SharedView("lead")}
	ws.refreshWorktrees()
	live := ws.worktrees[wid][review.ID]
	if live.Ahead != 1 || live.Behind != 1 || live.Branch != "detached" || live.Commit != sha {
		t.Fatalf("live review: %+v", live)
	}
	if _, ok := ws.worktrees[wid][impl.ID]; ok {
		t.Fatal("ended member still being sampled")
	}
	delete(ws.unchanged, "window")
	ws.refreshWorktrees()
	if len(ws.worktrees) != 0 {
		t.Fatal("still polling a closed workspace")
	}
	call(h, "workspace_configure", map[string]any{"members": map[string]any{"retry": map[string]string{"name": "retry", "instructions": "retry", "lifetime": "resident", "base": base}}})
	failed := member("retry")
	if failed.State != "failed" || failed.Checkout.Base != base {
		t.Fatalf("bad failed launch: %+v", failed)
	}
	if _, err := os.Stat(failed.Cwd); !os.IsNotExist(err) {
		t.Fatal("unused checkout survived failure", err)
	}
	call(h, "member_control", map[string]any{"member_ids": []string{"retry"}, "action": "resume"})
	retry := member("retry")
	if retry.State != "available" || retry.Cwd != failed.Cwd || retry.LaunchIdentity.Commit != base {
		t.Fatalf("bad retry: %+v", retry)
	}
	defer hostedBySession(retry.Session).retire()
	check(os.WriteFile(filepath.Join(root, "owner"), []byte("draft"), 0644))
	git(root, "add", "owner")
	index := func() []byte { b, e := os.ReadFile(filepath.Join(root, ".git", "index")); check(e); return b }
	before := index()
	lock := filepath.Join(root, ".git/refs/heads/main.lock")
	check(os.WriteFile(lock, nil, 0600))
	ws.saveProjects()
	if git(root, "rev-parse", "HEAD") != checkpoint {
		t.Fatal("advanced a locked branch")
	}
	if st := ws.projectStatus[wid]; st.State != "error" || st.Error == "" {
		t.Fatalf("missing save error: %+v", st)
	}
	check(os.Remove(lock))
	ws.saveProjects()
	if st := ws.projectStatus[wid]; st.State != "saved" || st.Error != "" || st.Updated == 0 {
		t.Fatalf("missing recovery: %+v", st)
	}
	if !bytes.Equal(before, index()) || git(root, "ls-tree", "HEAD", "owner") != "" {
		t.Fatal("owner index touched")
	}
	head := git(root, "rev-parse", "HEAD")
	if git(root, "show", "HEAD:state/assignments/"+a.ID+".toml") == "" {
		t.Fatal("missing assignment")
	}
	call(hostedBySession(next.Session), "member_update", map[string]string{"status": "nothing new"})
	ws.saveProjects()
	if git(root, "rev-parse", "HEAD") != head {
		t.Fatal("status generated commit", git(root, "diff", head, "HEAD"))
	}
	// The private index leaves the owner's index at its earlier base.
	// A path-limited owner commit must preserve Wash's new state.
	git(root, "commit", "-qm", "owner: instructions", "--only", "--", "owner")
	if git(root, "rev-parse", "HEAD:state") != git(root, "rev-parse", head+":state") {
		t.Fatal("owner commit replaced project state")
	}
	reopened, e := swarm.Open(state)
	check(e)
	m := swarm.GetMember(reopened.View("lead"), "next")
	if m.State != "paused" {
		t.Fatal("restart resumed work")
	}
	check(swarmgit.Ensure(code, *m, false))
	if ws.checkResumeTree(impl.Session, impl.Cwd) == nil {
		t.Fatal("predecessor can still use successor tree")
	}
	git(retry.Cwd, "switch", "--detach")
	if ws.checkResumeTree(retry.Session, retry.Cwd) == nil {
		t.Fatal("resumed a different checkout")
	}
	clone := t.TempDir()
	git(root, "clone", "-q", root, clone)
	fresh, e := swarm.Open(filepath.Join(t.TempDir(), "fresh"))
	check(e)
	ws = &workspaceService{store: fresh}
	h.cwd = clone
	call(h, "workspace_configure", setup)
	w := fresh.View("lead")
	if len(w.Assignments) != 1 || w.Assignments[0].Identity.Commit != sha || w.Pinned != base || len(w.QA) != 1 || len(w.Plan) != 1 || member("worker").HandoffText == "" || member("next").Session != "" {
		t.Fatalf("incomplete clone: %+v", w)
	}

	// Restore the earlier checkpoint with one assignment still outstanding.
	earlier := t.TempDir()
	git(root, "clone", "-q", root, earlier)
	git(earlier, "checkout", "-qb", "recover", checkpoint)
	fresh, e = swarm.Open(filepath.Join(t.TempDir(), "earlier"))
	check(e)
	ws = &workspaceService{store: fresh}
	h.cwd = earlier
	call(h, "workspace_configure", setup)
	recovered := launch("recovered", map[string]string{"handoff_from": "worker"})
	got := fresh.View("lead").Assignments[0]
	if got.ID != a.ID || !got.Open() || got.Member != recovered.ID || recovered.LaunchIdentity.Commit != sha {
		t.Fatalf("wrong restored work: %+v %+v", got, recovered)
	}
}
