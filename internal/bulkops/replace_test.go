package bulkops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRejectOutputContainingSource(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	src := filepath.Join(docs, "docs")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "new"), "new")
	mustWrite(t, filepath.Join(docs, "old"), "old")
	other := filepath.Join(root, "other")
	mustWrite(t, other, "other")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(docs, alias); err != nil {
		t.Fatal(err)
	}
	for _, op := range []Op{OpCopy, OpMove} {
		rejects(t, op, []string{src}, root, "contains source")
		for _, tc := range []struct{ paths, names []string }{
			{[]string{filepath.Join(docs, "old")}, []string{"docs"}},
			{[]string{other, src}, []string{"docs", "new"}},
			{[]string{other, filepath.Join(alias, "docs")}, []string{"docs", "new"}},
			{[]string{src, other}, []string{"other", "new"}},
		} {
			if err := ValidateNamedPaths(op, tc.paths, root, tc.names); err == nil {
				t.Errorf("%s accepted %v as %v", op, tc.paths, tc.names)
			}
		}
	}
}

func runReplace(t *testing.T, op Op, src, dir string, cancelAt int, want Status) {
	t.Helper()
	c := &collector{}
	m := New(WithOnUpdate(func(j Job) {
		c.onUpdate(j)
		// Remove the last child after ReadDir and one successful file
		// copy to force a real mid-walk failure even when running as root.
		if want == StatusFailed && j.Status == StatusRunning && j.Done == 2 {
			if err := os.Remove(filepath.Join(src, "b")); err != nil {
				t.Error(err)
			}
		}
		if cancelAt > 0 && j.Status == StatusRunning && j.Done == cancelAt {
			j.Cancel()
		}
	}), WithOnConflict(func(ConflictInfo) ConflictAction { return ConflictReplace }))
	defer m.Close()
	id := mustEnqueue(t, m, op, []string{src}, dir)
	if st, msg := waitForStatus(t, c, id, 3*time.Second); st != want {
		t.Errorf("got %s (%s), want %s", st, msg, want)
	}
	if want == StatusCancelled && m.Jobs()[0].Done != cancelAt {
		t.Errorf("continued past cancellation: %+v", m.Jobs()[0])
	}
}

func TestReplaceStaleTemp(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	dir := t.TempDir()
	dst := filepath.Join(dir, "file")
	mustWrite(t, src, "new")
	mustWrite(t, dst, "old")
	mustWrite(t, dst+".bulkops.tmp", "stale")
	runReplace(t, OpCopy, src, dir, 0, StatusDone)
	if readAll(t, dst) != "new" || readAll(t, dst+".bulkops.tmp") != "stale" {
		t.Fatal("incorrect replacement")
	}
}

func crossDeviceDir(t *testing.T, root string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/dev/shm", "wash-bulk-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	probe := filepath.Join(root, "probe")
	mustWrite(t, probe, "probe")
	if err := os.Rename(probe, filepath.Join(dir, "probe")); !isCrossDevice(err) {
		t.Skip("need EXDEV", err)
	}
	return dir
}

func TestReplaceTree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		op     Op
		cancel int
		want   Status
	}{
		{"copy failure", OpCopy, 0, StatusFailed},
		{"move failure", OpMove, 0, StatusFailed},
		{"copy cancel", OpCopy, 2, StatusCancelled},
		{"move cancel", OpMove, 2, StatusCancelled},
		{"move cancel last", OpMove, 3, StatusCancelled},
		{"move success", OpMove, 0, StatusDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "tree")
			dir := t.TempDir()
			if tc.op == OpMove {
				dir = crossDeviceDir(t, root)
			}
			dst := filepath.Join(dir, "tree")
			mustMkdir(t, src)
			mustMkdir(t, dst)
			mustWrite(t, filepath.Join(dst, "old"), "old")
			mustWrite(t, filepath.Join(src, "a"), "a")
			mustWrite(t, filepath.Join(src, "b"), "b")
			runReplace(t, tc.op, src, dir, tc.cancel, tc.want)
			if tc.want == StatusDone {
				if _, err := os.Lstat(src); !os.IsNotExist(err) {
					t.Error("source remains")
				}
				if _, err := os.Lstat(filepath.Join(dst, "old")); !os.IsNotExist(err) {
					t.Error("old entry remains")
				}
				assertFile(t, filepath.Join(dst, "a"), "a")
				assertFile(t, filepath.Join(dst, "b"), "b")
			} else {
				assertFile(t, filepath.Join(src, "a"), "a")
				if tc.want == StatusCancelled {
					assertFile(t, filepath.Join(src, "b"), "b")
				}
				assertFile(t, filepath.Join(dst, "old"), "old")
				if _, err := os.Lstat(filepath.Join(dst, "a")); !os.IsNotExist(err) {
					t.Error("partial copy published")
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("leaked staging files: %v %v", entries, err)
			}
		})
	}
}

func TestCancelAfterRename(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	mustWrite(t, src, "data")
	runReplace(t, OpMove, src, t.TempDir(), 1, StatusDone)
}

func TestMoveReplaceRollback(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	dir := t.TempDir()
	dst := filepath.Join(dir, "tree")
	mustMkdir(t, src)
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(dst, "old"), "old")
	c := &collector{}
	m := New(WithOnUpdate(c.onUpdate), WithOnConflict(func(ConflictInfo) ConflictAction {
		// Force the install rename to fail after the destination was saved.
		if err := os.Remove(src); err != nil {
			t.Error(err)
		}
		return ConflictReplace
	}))
	defer m.Close()
	id := mustEnqueue(t, m, OpMove, []string{src}, dir)
	if st, msg := waitForStatus(t, c, id, 3*time.Second); st != StatusFailed {
		t.Fatalf("%s %s", st, msg)
	}
	assertFile(t, filepath.Join(dst, "old"), "old")
}

func TestCancelCrossDeviceMoveWithoutConflict(t *testing.T) {
	root := t.TempDir()
	dir := crossDeviceDir(t, root)
	src := filepath.Join(root, "tree")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "a"), "a")
	mustWrite(t, filepath.Join(src, "b"), "b")
	runReplace(t, OpMove, src, dir, 2, StatusCancelled)
	assertFile(t, filepath.Join(src, "a"), "a")
	assertFile(t, filepath.Join(src, "b"), "b")
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("partial destination: %v %v", entries, err)
	}
}

// The destination can change while a job waits behind a different job.
// Recheck the resolved pair before acting on the original plan.
func TestRecheckQueuedDestination(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "docs", "docs")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "keep"), "data")
	alias := filepath.Join(root, "dest")
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	c := &collector{}
	changed := false
	m := New(WithOnUpdate(func(j Job) {
		c.onUpdate(j)
		if j.Status == StatusRunning && !changed {
			changed = true
			if err := os.Remove(alias); err != nil {
				t.Error(err)
				return
			}
			if err := os.Symlink(root, alias); err != nil {
				t.Error(err)
			}
		}
	}), WithOnConflict(func(ConflictInfo) ConflictAction { return ConflictReplace }))
	defer m.Close()
	id := mustEnqueue(t, m, OpMove, []string{src}, alias)
	if st, msg := waitForStatus(t, c, id, 3*time.Second); st != StatusFailed || !strings.Contains(msg, "contains source") {
		t.Fatalf("status %s: %s", st, msg)
	}
	assertFile(t, filepath.Join(src, "keep"), "data")
}

func TestRejectUncleanSourceThroughAlias(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	mustMkdir(t, filepath.Join(docs, "sub"))
	mustWrite(t, filepath.Join(docs, "docs"), "keep")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Join(docs, "sub"), alias); err != nil {
		t.Fatal(err)
	}
	rejects(t, OpCopy, []string{alias + "/../docs"}, root, "parent component")
}

func TestReplaceRechecksAfterPrompt(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "docs", "docs")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "keep"), "source")
	safe := t.TempDir()
	mustMkdir(t, filepath.Join(safe, "docs"))
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(safe, alias); err != nil {
		t.Fatal(err)
	}
	c := &collector{}
	m := New(WithOnUpdate(c.onUpdate), WithOnConflict(func(ConflictInfo) ConflictAction {
		if err := os.Remove(alias); err != nil {
			t.Error(err)
			return ConflictCancel
		}
		if err := os.Symlink(root, alias); err != nil {
			t.Error(err)
			return ConflictCancel
		}
		return ConflictReplace
	}))
	defer m.Close()
	id := mustEnqueue(t, m, OpCopy, []string{src}, alias)
	if st, msg := waitForStatus(t, c, id, 3*time.Second); st != StatusFailed {
		t.Fatalf("expected refusal, got %s %s", st, msg)
	}
	assertFile(t, filepath.Join(src, "keep"), "source")
}

func TestMoveReplaceHardLinks(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	dir := t.TempDir()
	dst := filepath.Join(dir, "file")
	mustWrite(t, src, "data")
	if err := os.Link(src, dst); err != nil {
		t.Fatal(err)
	}
	runReplace(t, OpMove, src, dir, 0, StatusFailed)
	assertFile(t, src, "data")
	assertFile(t, dst, "data")
}
