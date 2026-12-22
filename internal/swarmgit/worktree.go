package swarmgit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/swarm"
)

func git(dir string, args ...string) (string, error) {
	timeout := IdentityTimeout
	if args[0] == "worktree" || args[0] == "commit" || args[0] == "add" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := Command(ctx, dir, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func Root(dir string) (string, error) {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if top != dir {
		return "", fmt.Errorf("use repository root %s", top)
	}
	return git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

func Resolve(dir, ref string) (string, error) {
	return git(dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

func Target(dir, target string) (string, string, error) {
	if target == "" {
		var err error
		target, err = git(dir, "symbolic-ref", "--short", "HEAD")
		if err != nil {
			return "", "", err
		}
	}
	sha, err := Resolve(dir, "refs/heads/"+target)
	return target, sha, err
}

var repoLocks sync.Map

func lockRepo(common string) func() {
	lock, _ := repoLocks.LoadOrStore(common, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ReleaseUnused drops a failed launch's pristine checkout. Keep the branch
// for retry, and never remove even ignored output left by an adapter.
func ReleaseUnused(repo string, m swarm.Member) error {
	if m.Checkout == nil || m.Predecessor != "" || m.LaunchIdentity != nil {
		return nil
	}
	common, err := Root(repo)
	if err != nil {
		return err
	}
	defer lockRepo(common)()
	actual, err := Root(m.Cwd)
	if err != nil {
		return err
	}
	if actual != common {
		return errors.New("wrong repository")
	}
	id := ReadIdentity(m.Cwd)
	if id.Unavailable != "" || id.Commit != m.Checkout.Base || id.Dirty || id.Untracked {
		return nil
	}
	status, err := git(m.Cwd, "status", "--porcelain", "--ignored")
	if err != nil || status != "" {
		return err
	}
	_, err = git(repo, "worktree", "remove", m.Cwd)
	return err
}

// Ensure never resets a branch or substitutes a different checkout on retry.
func Ensure(repo string, m swarm.Member, create bool) error {
	common, err := Root(repo)
	if err != nil {
		return err
	}
	defer lockRepo(common)()
	t := m.Checkout
	if sha, e := Resolve(repo, t.Base); e != nil || sha != t.Base {
		return fmt.Errorf("recorded base %q missing in code repo", t.Base)
	}
	if _, err := os.Lstat(m.Cwd); errors.Is(err, os.ErrNotExist) && create {
		args := []string{"worktree", "add", "--quiet"}
		if t.Branch == "" {
			args = append(args, "--detach", m.Cwd, t.Base)
		} else if _, e := Resolve(repo, "refs/heads/"+t.Branch); e == nil {
			args = append(args, m.Cwd, t.Branch)
		} else {
			args = append(args, "-b", t.Branch, m.Cwd, t.Base)
		}
		if _, err = git(repo, args...); err != nil {
			return err
		}
	}
	actual, err := Root(m.Cwd)
	if err != nil {
		return err
	}
	if actual != common {
		return errors.New("managed checkout belongs to another repository")
	}
	id := ReadIdentity(m.Cwd)
	if id.Unavailable != "" {
		return errors.New(id.Unavailable)
	}
	if t.Branch == "" {
		if id.Branch != "detached" || id.Commit != t.Base || id.Dirty || id.Untracked {
			return errors.New("review checkout no longer clean at the submitted commit")
		}
	} else if id.Branch != t.Branch {
		return fmt.Errorf("expected branch %s, found %s", t.Branch, id.Branch)
	}
	return os.MkdirAll(filepath.Join(t.Runtime, "fixtures"), 0700)
}

// Finish preserves unmerged branches and their checkouts for handoff and acceptance.
func Finish(repo string, m swarm.Member, force bool) error {
	if m.Checkout == nil || m.Successor != "" || m.State == "ended" {
		return nil
	}
	if _, err := os.Lstat(m.Cwd); errors.Is(err, os.ErrNotExist) && m.LaunchIdentity == nil {
		return nil
	}
	if err := Ensure(repo, m, false); err != nil {
		return err
	}
	id := ReadIdentity(m.Cwd)
	if id.Unavailable != "" {
		return errors.New(id.Unavailable)
	}
	if !id.Dirty && !id.Untracked {
		return nil
	}
	if !force || m.Checkout.Branch == "" {
		return fmt.Errorf("dirty checkout %s: commit first or use force to save a WIP commit", m.Cwd)
	}
	if _, err := git(m.Cwd, "add", "-A"); err != nil {
		return err
	}
	if _, err := git(m.Cwd, "commit", "--no-gpg-sign", "-m", "WIP: preserve "+m.Key+" on forced end"); err != nil {
		return err
	}
	return Finish(repo, m, false)
}

// RemoteBacking checks the observed commit, even on a detached checkout or
// a worker branch published only through the integration branch.
func RemoteBacking(dir, commit string) string {
	ref, err := git(dir, "for-each-ref", "--contains="+commit, "--count=1", "--format=%(refname)", "refs/remotes/")
	if err != nil {
		return ""
	}
	if ref == "" {
		return "local"
	}
	return ref
}

func Distance(dir, target string) (ahead, behind int, err error) {
	out, err := git(dir, "rev-list", "--left-right", "--count", "HEAD...refs/heads/"+target)
	if err == nil {
		_, err = fmt.Sscan(out, &ahead, &behind)
	}
	return
}

func Record(w *swarm.Workspace, m *swarm.Member) swarm.Identity {
	id := ReadIdentity(m.Cwd)
	if m.Checkout == nil || id.Unavailable != "" {
		return id
	}
	id.Base = m.Checkout.Base
	var err error
	_, err = git(w.CodeRepo, "update-ref", "refs/wash/"+w.ID+"/"+id.Commit, id.Commit)
	if err == nil {
		id.Ahead, id.Behind, err = Distance(m.Cwd, w.Target)
	}
	if err != nil {
		id.Unavailable = err.Error()
	}
	return id
}
