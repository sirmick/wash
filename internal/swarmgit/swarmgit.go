// Package swarmgit is how the swarm core reads git in a checkout an agent
// controls: safely (none of the repository's own config runs), without
// taking locks the member's own git needs, and never failing the report it
// serves. It belongs to the swarm core (docs/AGENTS_DESIGN.md, D19): it
// imports nothing from the desktop, so the core can leave Wash intact.
package swarmgit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sirmick/wash/internal/swarm"
)

// Command runs git in dir the way the swarm must in a checkout an agent
// controls. The repository's own config is the agent's to write, and some
// of it runs programs: core.fsmonitor is executed by status, so it is
// switched off, and hooks are pointed nowhere. --no-optional-locks keeps
// status from refreshing the index, which takes index.lock and could make
// the member's own git commit fail while Wash looks.
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	base := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", dir}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

// IdentityTimeout bounds reading a reporting member's checkout. A status
// of a large tree takes a while; this runs once per report.
var IdentityTimeout = 5 * time.Second

// ReadIdentity reads dir's checkout for a result or handoff: commit, tree,
// branch, and whether anything is uncommitted or untracked. It never fails
// a report; whatever stops it is recorded as Unavailable.
func ReadIdentity(dir string) swarm.Identity {
	id := swarm.Identity{Dir: dir, ReadAt: time.Now().UnixMilli()}
	if dir == "" {
		id.Unavailable = "no working directory"
		return id
	}
	ctx, cancel := context.WithTimeout(context.Background(), IdentityTimeout)
	defer cancel()
	out, err := Command(ctx, dir, "rev-parse", "HEAD", "HEAD^{tree}", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		id.Unavailable = "not a git checkout, or it has no commit"
		if ctx.Err() != nil {
			id.Unavailable = "git took longer than " + IdentityTimeout.String()
		}
		return id
	}
	lines := strings.Fields(string(out))
	if len(lines) != 3 {
		id.Unavailable = "unexpected rev-parse output"
		return id
	}
	id.Commit, id.Tree, id.Branch = lines[0], lines[1], lines[2]
	if id.Branch == "HEAD" {
		id.Branch = "detached"
	}
	st, err := Command(ctx, dir, "status", "--porcelain", "--untracked-files=normal").Output()
	if err != nil {
		id.Unavailable = "git status failed"
		if ctx.Err() != nil {
			id.Unavailable = "git status took longer than " + IdentityTimeout.String()
		}
		return id
	}
	for _, line := range strings.Split(string(st), "\n") {
		switch {
		case strings.HasPrefix(line, "??"):
			id.Untracked = true
		case strings.TrimSpace(line) != "":
			id.Dirty = true
		}
	}
	return id
}

// maxCommits bounds one recorded range: a range longer than this is
// recorded up to here, and says so.
const maxCommits = 500

// Commits lists the commits in dir reachable from to and not from from,
// oldest first, each with its stable patch id, so attribution survives a
// rebase (the same change keeps its patch id under a new hash). An empty
// from, or from equal to to, is no range. truncated says the range was
// longer than maxCommits.
func Commits(dir, from, to string) (out []swarm.CommitRef, truncated bool, err error) {
	if from == "" || to == "" || from == to {
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), IdentityTimeout)
	defer cancel()
	spec := from + ".." + to
	list, err := Command(ctx, dir, "log", "--reverse", "--format=%H%x00%s", "--max-count", fmt.Sprint(maxCommits+1), spec).Output()
	if err != nil {
		return nil, false, err
	}
	index := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		sha, subject, ok := strings.Cut(line, "\x00")
		if !ok {
			continue
		}
		if len(out) == maxCommits {
			truncated = true
			break
		}
		index[sha] = len(out)
		out = append(out, swarm.CommitRef{SHA: sha, Subject: subject})
	}
	// Patch ids for the whole range in one pass: log -p piped to patch-id.
	logp := Command(ctx, dir, "log", "-p", "--format=commit %H", spec)
	pid := Command(ctx, dir, "patch-id", "--stable")
	pipe, err := logp.StdoutPipe()
	if err != nil {
		return out, truncated, nil
	}
	pid.Stdin = pipe
	var ids strings.Builder
	pid.Stdout = &ids
	if logp.Start() == nil && pid.Start() == nil {
		_ = logp.Wait()
		_ = pid.Wait()
	}
	for _, line := range strings.Split(ids.String(), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 {
			if i, ok := index[f[1]]; ok {
				out[i].PatchID = f[0]
			}
		}
	}
	return out, truncated, nil
}
