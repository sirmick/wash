package swarmgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repo(t *testing.T) (string, func(...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	return dir, git
}

func commit(t *testing.T, dir string, git func(...string) string, file, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", file)
	git("commit", "-q", "-m", "change "+file)
	return git("rev-parse", "HEAD")
}

// A range lists the member's commits oldest first, with patch ids that
// stay the same when the commits are rebased under new hashes.
func TestCommitsKeepTheirPatchIDAcrossARebase(t *testing.T) {
	dir, git := repo(t)
	base := commit(t, dir, git, "a", "1")
	git("checkout", "-q", "-b", "wp")
	c1 := commit(t, dir, git, "b", "x")
	c2 := commit(t, dir, git, "c", "y")
	got, truncated, err := Commits(dir, base, c2)
	if err != nil || truncated || len(got) != 2 || got[0].SHA != c1 || got[1].SHA != c2 || got[0].Subject != "change b" || got[0].PatchID == "" || got[1].PatchID == "" {
		t.Fatalf("range = %+v truncated %t err %v", got, truncated, err)
	}
	git("checkout", "-q", "main")
	commit(t, dir, git, "d", "z")
	git("checkout", "-q", "wp")
	git("rebase", "-q", "main")
	head := git("rev-parse", "HEAD")
	after, _, err := Commits(dir, git("rev-parse", "main"), head)
	if err != nil || len(after) != 2 || after[0].SHA == c1 || after[0].PatchID != got[0].PatchID || after[1].PatchID != got[1].PatchID {
		t.Fatalf("after the rebase = %+v (before %+v) err %v", after, got, err)
	}
	if none, _, _ := Commits(dir, head, head); none != nil {
		t.Fatalf("a range from a commit to itself = %+v", none)
	}
}

func TestReadIdentity(t *testing.T) {
	dir, git := repo(t)
	head := commit(t, dir, git, "a", "1")
	id := ReadIdentity(dir)
	if id.Commit != head || id.Branch != "main" || id.Tree == "" || id.Dirty || id.Untracked || id.Unavailable != "" {
		t.Fatalf("identity = %+v", id)
	}
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if id := ReadIdentity(dir); !id.Dirty {
		t.Fatalf("a changed tracked file is not dirty: %+v", id)
	}
	if id := ReadIdentity(t.TempDir()); id.Unavailable == "" {
		t.Fatal("a directory that is no checkout gave an identity")
	}
}

func TestRemoteBacking(t *testing.T) {
	dir, git := repo(t)
	base := commit(t, dir, git, "a", "1")
	git("checkout", "-qb", "worker")
	head := commit(t, dir, git, "a", "2")
	git("update-ref", "refs/remotes/origin/main", base)
	if got := RemoteBacking(dir, head); got != "local" {
		t.Fatalf("new worker commit: %q", got)
	}
	next := commit(t, dir, git, "a", "3")
	git("update-ref", "refs/remotes/origin/integration", next)
	if got := RemoteBacking(dir, head); got != "refs/remotes/origin/integration" {
		t.Fatalf("published via integration: %q", got)
	}
	if got := RemoteBacking(dir, "missing"); got != "" {
		t.Fatalf("invalid commit should give unknown, got %q", got)
	}
}
