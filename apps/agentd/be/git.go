// Git context for roster rows (docs/AGENT_TERM.md §7): "claude · wash ·
// main" tells you which agent is in which checkout, which is the question
// a roster answers that a tab chip can't.
//
// The lookup lives HERE, in the service, and never in the agent's hooks:
// a hook runs inside someone's turn and must stay under 100ms, while this
// can be slow, cached, and best-effort. It shells git rather than reading
// .git by hand because worktrees, submodules and detached HEADs are git's
// problem, not ours.
package agentd

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/agentproto"
)

// gitTimeout bounds one lookup. A repo on a stalled network mount must
// not wedge the sweep or the goroutine pool.
const gitTimeout = 2 * time.Second

type gitInfo struct {
	branch string
	dirty  bool
	at     time.Time
}

var (
	gitMu    sync.Mutex
	gitCache = map[string]gitInfo{}
	// gitInFlight collapses concurrent lookups for the same directory —
	// several tabs in one repo report at once.
	gitInFlight = map[string]bool{}
	// gitGeneration makes invalidation reliable when a lookup is already
	// running. The stale lookup discards its answer and starts a fresh one.
	gitGeneration = map[string]uint64{}
)

// resolveGit fills a directory's branch/dirty state and pushes the result
// into any rows using it. Runs on its own goroutine; returns immediately
// if the cache is warm or another lookup for this directory is in flight.
func resolveGit(cwd string) {
	gitMu.Lock()
	if info, ok := gitCache[cwd]; ok && time.Since(info.at) < gitCacheTTL {
		gitMu.Unlock()
		applyGit(cwd, info)
		return
	}
	if gitInFlight[cwd] {
		gitMu.Unlock()
		return
	}
	gitInFlight[cwd] = true
	generation := gitGeneration[cwd]
	gitMu.Unlock()

	info := lookupGit(cwd)

	gitMu.Lock()
	if generation != gitGeneration[cwd] {
		delete(gitInFlight, cwd)
		gitMu.Unlock()
		go resolveGit(cwd)
		return
	}
	gitCache[cwd] = info
	delete(gitInFlight, cwd)
	// Bound the cache: directories come and go with terminals, and this
	// process is long-lived.
	if len(gitCache) > 256 {
		for k, v := range gitCache {
			if time.Since(v.at) > gitCacheTTL {
				delete(gitCache, k)
				if !gitInFlight[k] {
					delete(gitGeneration, k)
				}
			}
		}
	}
	gitMu.Unlock()
	applyGit(cwd, info)
}

// refreshGitAfterTool bypasses the time cache after a tool that may have
// changed the checkout. Generation tracking handles the rare case where the
// tool finishes while an older lookup is already in flight.
func refreshGitAfterTool(cwd string) {
	if cwd == "" {
		return
	}
	gitMu.Lock()
	gitGeneration[cwd]++
	delete(gitCache, cwd)
	gitMu.Unlock()
	go resolveGit(cwd)
}

// gitCommand runs git in dir the way Wash must in a checkout an agent
// controls. The repository's own config is the agent's to write, and some
// of it runs programs: core.fsmonitor is executed by status, so it is
// switched off, and hooks are pointed nowhere. --no-optional-locks keeps
// status from refreshing the index, which takes index.lock and could make
// the member's own git commit fail while this sweep runs.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	base := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", dir}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

// lookupGit runs the two git commands. Anything unexpected — not a repo,
// no git installed, a timeout — yields the zero value, which renders as
// "no branch shown" rather than an error in the sidebar.
func lookupGit(cwd string) gitInfo {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	out, err := gitCommand(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return gitInfo{at: time.Now()}
	}
	branch := strings.TrimSpace(string(out))
	if branch == "HEAD" {
		// Detached: show the short sha instead of a useless "HEAD".
		if sha, err := gitCommand(ctx, cwd, "rev-parse", "--short", "HEAD").Output(); err == nil {
			branch = strings.TrimSpace(string(sha))
		}
	}
	info := gitInfo{branch: branch, at: time.Now()}
	// --porcelain is emptiness-as-cleanliness; we only need the bit, so
	// cap the read implicitly by asking for the summary form.
	if st, err := gitCommand(ctx, cwd, "status", "--porcelain", "--untracked-files=no").Output(); err == nil {
		info.dirty = len(strings.TrimSpace(string(st))) > 0
	}
	return info
}

// applyGit writes a resolved lookup into every row in that directory and
// republishes. A no-op when nothing changed, so a cache hit doesn't churn
// the roster.
func applyGit(cwd string, info gitInfo) {
	if svc == nil {
		return
	}
	now := time.Now()
	mutateStateIf(func(s *agentproto.State) bool {
		changed := false
		for _, r := range rows {
			if r.Cwd != cwd {
				continue
			}
			if r.Branch != info.branch || r.Dirty != info.dirty {
				r.Branch, r.Dirty = info.branch, info.dirty
				changed = true
			}
		}
		if !changed {
			return false
		}
		s.Rows = publish(now)
		return true
	})
}
