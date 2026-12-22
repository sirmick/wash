package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sirmick/wash/codeindex/model"
)

func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", root}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=t@example.com")
	out, e := c.CombinedOutput()
	if e != nil {
		t.Fatalf("git %v: %v %s", args, e, out)
	}
	return strings.TrimSpace(string(out))
}
func repo(t *testing.T) string { t.Helper(); d := t.TempDir(); git(t, d, "init", "-q"); return d }
func write(t *testing.T, d, path, s string) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(d, path), []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
}
func commit(t *testing.T, d string) string {
	git(t, d, "add", "-A")
	git(t, d, "commit", "-qm", "fixture")
	return git(t, d, "rev-parse", "HEAD")
}
func collect(t *testing.T, r model.HistoryCollectRequest) model.HistoryBatch {
	t.Helper()
	b, e := New().Collect(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func code(t *testing.T, e error, want model.ErrorCode) {
	t.Helper()
	var a *model.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error %v, want %s", e, want)
	}
}
func TestCollectRawDeleteDeltaAndRewrite(t *testing.T) {
	d := repo(t)
	path := "odd\n\xff.go"
	source := "zero\none\ntwo\nthree\n"
	write(t, d, path, source)
	first := commit(t, d)
	ref := model.RefName("refs/heads/raw-\xff")
	git(t, d, "update-ref", string(ref), first)
	r := model.HistoryCollectRequest{Root: d, Mode: model.HistoryReplace, Refs: []model.RefName{ref}}
	b := collect(t, r)
	if !b.Coverage.Complete || len(b.Commits) != 1 || len(b.Changes) != 1 || b.Changes[0].Path != model.Path(path) || b.Changes[0].ParentOrdinal != -1 {
		t.Fatalf("root batch %+v", b)
	}
	blob := b.Changes[0].AfterBlob
	os.Remove(filepath.Join(d, path))
	second := commit(t, d)
	git(t, d, "update-ref", string(ref), second)
	r.Mode = model.HistoryMerge
	r.BaseRefs = b.Coverage.Refs
	b = collect(t, r)
	if len(b.Commits) != 1 || b.Commits[0].ObjectID != second || !reflect.DeepEqual(b.Commits[0].Parents, []string{first}) || b.Changes[0].Kind != model.Deleted || b.Changes[0].BeforeBlob != blob || b.Coverage.Complete {
		t.Fatalf("delta %+v", b)
	}
	got, e := New().ReadBlob(context.Background(), model.BlobRequest{Root: d, ObjectID: blob, StartByte: 6, MaxBytes: 5})
	if e != nil || string(got.Bytes) != source[6:11] || got.Content != model.HashContent([]byte(source)) {
		t.Fatalf("deleted source %+v %v", got, e)
	}
	// Rewrites do not invent ancestry evidence: replacement includes the full new scope.
	git(t, d, "update-ref", string(ref), first)
	r.BaseRefs = b.Coverage.Refs
	_, e = New().Collect(context.Background(), r)
	code(t, e, model.InvalidArgument)
	r.Mode = model.HistoryReplace
	b = collect(t, r)
	if len(b.Commits) != 1 || b.Commits[0].ObjectID != first || !b.Coverage.Complete {
		t.Fatal(b)
	}
	r.Refs = []model.RefName{"refs/heads/bad\nref"}
	_, e = New().Collect(context.Background(), r)
	code(t, e, model.InvalidArgument)
}
func TestMergeBoundsShallowCancel(t *testing.T) {
	d := repo(t)
	write(t, d, "base", "base")
	base := commit(t, d)
	git(t, d, "checkout", "-qb", "side")
	write(t, d, "side", "side")
	side := commit(t, d)
	git(t, d, "checkout", "--detach", base)
	write(t, d, "main", "main")
	main := commit(t, d)
	git(t, d, "merge", "--no-ff", "-m", "merge", "side")
	tip := git(t, d, "rev-parse", "HEAD")
	r := model.HistoryCollectRequest{Root: d, Mode: model.HistoryReplace}
	b := collect(t, r)
	if len(b.Commits) != 4 || !reflect.DeepEqual(b.Commits[0].Parents, []string{main, side}) {
		t.Fatalf("merge %+v", b.Commits)
	}
	parents := map[int]bool{}
	for _, c := range b.Changes {
		if c.Commit == tip {
			parents[c.ParentOrdinal] = true
		}
	}
	if !parents[0] || !parents[1] {
		t.Fatal(parents)
	}
	r.MaxCommits = 1
	b = collect(t, r)
	if len(b.Commits) != 1 || !b.TraversalComplete || !b.Coverage.Bounded || b.Coverage.Complete {
		t.Fatal(b)
	}
	shallow := filepath.Join(t.TempDir(), "shallow")
	git(t, d, "clone", "-q", "--depth=1", "file://"+d, shallow)
	r.Root = shallow
	r.MaxCommits = 0
	b = collect(t, r)
	if !b.Coverage.Shallow || b.Coverage.Complete || len(b.Coverage.MissingObjects) == 0 {
		t.Fatal(b)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b, e := New().Collect(ctx, r)
	code(t, e, model.Canceled)
	if b.TraversalComplete || len(b.Commits) > 0 {
		t.Fatal("publishable cancellation")
	}
}
func TestBlobContextAndValidation(t *testing.T) {
	d := repo(t)
	s := "aa\nβb\r\ncccc\nlast"
	write(t, d, "file", s)
	id := commit(t, d)
	blob := git(t, d, "rev-parse", "HEAD:file")
	for _, tc := range []struct {
		start        int64
		max, context int
		lo, hi       int64
		trunc        bool
	}{{4, 100, 0, 4, int64(len(s)), false}, {4, 100, 1, 0, 13, false}, {4, 6, 1, 3, 9, true}, {int64(len(s)), 3, 1, int64(len(s)), int64(len(s)), false}, {0, 2, 0, 0, 2, true}} {
		got, e := New().ReadBlob(context.Background(), model.BlobRequest{Root: d, ObjectID: blob, StartByte: tc.start, MaxBytes: tc.max, ContextLines: tc.context})
		if e != nil {
			t.Fatal(e)
		}
		wantRange, _ := model.RangeFor([]byte(s), tc.lo, tc.hi)
		if string(got.Bytes) != s[tc.lo:tc.hi] || got.Range != wantRange || got.Truncated != tc.trunc {
			t.Errorf("case %+v got %+v want range %+v bytes %q", tc, got, wantRange, s[tc.lo:tc.hi])
		}
	}
	for _, tc := range []struct {
		id     string
		offset int64
		code   model.ErrorCode
	}{{id, 0, model.InvalidArgument}, {strings.Repeat("0", 40), 0, model.NotFound}, {blob, 999, model.InvalidArgument}} {
		_, e := New().ReadBlob(context.Background(), model.BlobRequest{Root: d, ObjectID: tc.id, StartByte: tc.offset})
		code(t, e, tc.code)
	}
}
func TestRawCommit(t *testing.T) {
	raw := []byte("tree " + strings.Repeat("a", 40) + "\nauthor A\xff <e\xfe> 123 +0100\ncommitter B <b> 456 -0200\n\nmessage\xff\n\x00tail")
	c, e := parseCommit(strings.Repeat("b", 40), raw)
	if e != nil || !bytes.Equal(c.Author.Name, []byte("A\xff")) || !bytes.Equal(c.Message, []byte("message\xff\n\x00tail")) {
		t.Fatalf("%+v %v", c, e)
	}
}
func TestPinnedWindows(t *testing.T) {
	root := os.Getenv("HISTORY_CORPUS_ROOT")
	if root == "" {
		t.Skip("set HISTORY_CORPUS_ROOT for pinned local corpus")
	}
	data, e := os.ReadFile("../../design/code-index/qa/cases.seed.jsonl")
	if e != nil {
		t.Fatal(e)
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		var c struct {
			Project       string
			HistoryWindow *struct {
				Before, After string
				ChangedPaths  []string `json:"changed_paths"`
			} `json:"history_window"`
		}
		if json.Unmarshal(line, &c) != nil || c.HistoryWindow == nil {
			continue
		}
		t.Run(c.Project, func(t *testing.T) {
			source := filepath.Join(root, c.Project)
			d := filepath.Join(t.TempDir(), "objects")
			git(t, source, "clone", "--shared", "--bare", "-q", source, d)
			git(t, d, "update-ref", "refs/heads/pinned", c.HistoryWindow.After)
			b := collect(t, model.HistoryCollectRequest{Root: d, Refs: []model.RefName{"refs/heads/pinned"}, Mode: model.HistoryMerge, BaseRefs: []model.RefTarget{{Name: "refs/heads/pinned", ObjectID: c.HistoryWindow.Before}}})
			if len(b.Commits) != 1 || b.Commits[0].ObjectID != c.HistoryWindow.After || !reflect.DeepEqual(b.Commits[0].Parents, []string{c.HistoryWindow.Before}) {
				t.Fatal(b.Commits)
			}
			paths := []string{}
			for _, ch := range b.Changes {
				paths = append(paths, string(ch.Path))
				if ch.AfterBlob != "" {
					got, e := New().ReadBlob(context.Background(), model.BlobRequest{Root: d, ObjectID: ch.AfterBlob, MaxBytes: 1 << 20})
					if e != nil {
						t.Fatal(e)
					}
					cmd := exec.Command("git", "-C", d, "cat-file", "blob", ch.AfterBlob)
					want, e := cmd.Output()
					if e != nil || !bytes.Equal(got.Bytes, want) {
						t.Fatalf("blob differs %s", ch.Path)
					}
				}
			}
			if !reflect.DeepEqual(paths, c.HistoryWindow.ChangedPaths) {
				t.Fatalf("paths %q want %q", paths, c.HistoryWindow.ChangedPaths)
			}
			t.Logf("verified commit %s, ordered parent %s, %d exact paths and blobs", c.HistoryWindow.After, c.HistoryWindow.Before, len(paths))
		})
	}
}

func TestResourceAndInFlightCancel(t *testing.T) {
	d := repo(t)
	write(t, d, "f", "x")
	commit(t, d)
	tree := git(t, d, "rev-parse", "HEAD^{tree}")
	raw := []byte("tree " + tree + "\nauthor T <t> 0 +0000\ncommitter T <t> 0 +0000\n\n" + strings.Repeat("x", 17<<20))
	c := exec.Command("git", "-C", d, "hash-object", "-t", "commit", "-w", "--stdin")
	c.Stdin = bytes.NewReader(raw)
	out, e := c.Output()
	if e != nil {
		t.Fatal(e)
	}
	git(t, d, "update-ref", "HEAD", strings.TrimSpace(string(out)))
	b, e := New().Collect(context.Background(), model.HistoryCollectRequest{Root: d, Mode: model.HistoryReplace})
	code(t, e, model.ResourceExhausted)
	if b.TraversalComplete || len(b.Commits) != 0 {
		t.Fatal("partial resource batch")
	}
	bin := t.TempDir()
	if e = os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	b, e = New().Collect(ctx, model.HistoryCollectRequest{Root: d, Mode: model.HistoryReplace})
	code(t, e, model.Canceled)
	if b.TraversalComplete {
		t.Fatal("partial canceled batch")
	}
}
