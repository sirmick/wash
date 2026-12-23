package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sirmick/wash/codeindex/model"
)

var ctx = context.Background()

func fixture(t *testing.T) (*Engine, string) {
	t.Helper()
	root := t.TempDir()
	e, err := New(Options{Root: root, Index: filepath.Join(t.TempDir(), "index.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e, root
}
func write(t *testing.T, root, path, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}
func scanOK(t *testing.T, e *Engine, r model.ScanRequest) model.ScanResult {
	t.Helper()
	v, err := e.Scan(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func code(t *testing.T, err error, want model.ErrorCode) {
	t.Helper()
	var api *model.APIError
	if !errors.As(err, &api) || api.Code != want {
		t.Fatalf("want %s got %v", want, err)
	}
}
func TestLifecycle(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "main.go", "package main\nfunc main(){ hello() }\nfunc hello() {}\n")
	write(t, root, "go.mod", "module sample\n")
	write(t, root, "empty.txt", "")
	write(t, root, "image.bin", "\x00\x01")
	r := model.ScanRequest{Root: root}
	first := scanOK(t, e, r)
	q := model.Query{Root: root}
	if first.Read != 4 || first.Discovered != 4 {
		t.Fatal(first)
	}
	search, err := e.Search(ctx, model.SearchRequest{Query: q, Text: "hello"})
	if err != nil || len(search.Hits) == 0 {
		t.Fatal(search, err)
	}
	inspect, err := e.Inspect(ctx, model.InspectRequest{Query: q, ID: search.Hits[0].ID})
	if err != nil || inspect.Location == nil {
		t.Fatal(inspect, err)
	}
	overview, err := e.Overview(ctx, model.OverviewRequest{Query: q})
	if err != nil || len(overview.Components) == 0 || len(overview.EntryPoints) == 0 {
		t.Fatal(overview, err)
	}
	related, err := e.Related(ctx, model.RelatedRequest{Query: q, ID: model.FileID("main.go")})
	if err != nil || len(related.Edges) == 0 {
		t.Fatal(related, err)
	}
	second := scanOK(t, e, r)
	if second.Revision != first.Revision || second.Reused != 3 {
		t.Fatal("repeat", second)
	}
	r.Verify = true
	third := scanOK(t, e, r)
	if third.Revision != first.Revision || third.Reused != 3 || third.Read != 4 {
		t.Fatal("verify", third)
	}
	// Failure after complete acquisition/resolution and immediately before real commit.
	write(t, root, "main.go", "package main\nfunc main(){}\n")
	e.beforeCommit = func() error { return errors.New("injected before publication") }
	if _, err = e.Scan(ctx, r); err == nil {
		t.Fatal("expected failure")
	}
	e.beforeCommit = nil
	st, err := e.Status(ctx, model.StatusRequest{Root: root})
	if err != nil || st.Revision != first.Revision {
		t.Fatal(st, err)
	}
	if err = os.Remove(filepath.Join(root, "empty.txt")); err != nil {
		t.Fatal(err)
	}
	changed := scanOK(t, e, r)
	if changed.Deleted != 1 || changed.Revision == first.Revision {
		t.Fatal(changed)
	}
	clean, err := New(Options{Root: root, Index: filepath.Join(t.TempDir(), "clean.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer clean.Close()
	fresh := scanOK(t, clean, r)
	if fresh.Revision != changed.Revision {
		t.Fatal("clean/incremental revisions differ")
	}
	incrementalExport, err := e.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cleanExport, err := clean.Export(ctx)
	if err != nil || string(incrementalExport) != string(cleanExport) {
		t.Fatal("full clean/incremental export mismatch", err)
	}
	before, _ := e.Search(ctx, model.SearchRequest{Query: q, Text: "main"})
	if err = e.GC(ctx); err != nil {
		t.Fatal(err)
	}
	afterExport, err := e.Export(ctx)
	if err != nil || string(afterExport) != string(incrementalExport) {
		t.Fatal("GC changed full export", err)
	}
	after, _ := e.Search(ctx, model.SearchRequest{Query: q, Text: "main"})
	if !reflect.DeepEqual(before, after) {
		t.Fatal("GC changed answers")
	}
	r.LanguageOverrides = map[string]string{"main.go": "unknown"}
	config := scanOK(t, e, r)
	if config.Reused != 0 || config.Revision == changed.Revision {
		t.Fatal("config cache invalidation", config)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = e.Scan(canceled, r)
	code(t, err, model.Canceled)
	_, err = e.Scan(ctx, model.ScanRequest{Root: root, Workers: 5})
	code(t, err, model.InvalidArgument)
}

type host struct {
	calls    int
	state    model.OpenState
	location model.Location
}

func (h *host) Open(_ context.Context, l model.Location) (model.OpenState, error) {
	h.calls++
	h.location = l
	return h.state, nil
}
func TestOpen(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "go.mod", "module sample\n")
	scanOK(t, e, model.ScanRequest{Root: root})
	q := model.Query{Root: root}
	ov, _ := e.Overview(ctx, model.OverviewRequest{Query: q})
	h := &host{state: model.OpenedStale}
	e.host = h
	_, err := e.Open(ctx, model.OpenRequest{Query: q, ID: ov.Components[0].ID})
	code(t, err, model.InvalidArgument)
	if h.calls != 0 {
		t.Fatal(h.calls)
	}
	for _, state := range []model.OpenState{model.Opened, model.OpenedStale, model.MissingTarget} {
		h.state = state
		v, err := e.Open(ctx, model.OpenRequest{Query: q, ID: model.FileID("go.mod")})
		if err != nil || v.State != state || h.location.Path != "go.mod" || h.location.Content == "" {
			t.Fatal(v, err)
		}
	}
	e.host = nil
	_, err = e.Open(ctx, model.OpenRequest{Query: q, ID: model.FileID("go.mod")})
	code(t, err, model.HostUnavailable)
}
func TestPlacement(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	link := filepath.Join(external, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for _, index := range []string{filepath.Join(root, "index.sqlite"), filepath.Join(link, "new", "index.sqlite")} {
		_, err := New(Options{Root: root, Index: index})
		code(t, err, model.InvalidArgument)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("created files before confinement check")
	}
	_, err := New(Options{Root: link, Index: filepath.Join(external, "db")})
	code(t, err, model.InvalidArgument)
}
func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", root}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatal(string(b), err)
	}
	return string(b)
}
func TestHistoryDeletedBlob(t *testing.T) {
	e, root := fixture(t)
	git(t, root, "init", "-q")
	write(t, root, "old.txt", "retained exact bytes\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "first")
	os.Remove(filepath.Join(root, "old.txt"))
	git(t, root, "add", "-u")
	git(t, root, "commit", "-qm", "delete")
	scanOK(t, e, model.ScanRequest{Root: root})
	q := model.Query{Root: root}
	v, err := e.History(ctx, model.HistoryRequest{Query: q, Enrich: true})
	if err != nil || len(v.Commits) != 2 {
		t.Fatal(v, err)
	}
	var sel *model.HistoricalSource
	for _, c := range v.Changes {
		if c.Kind == model.Deleted {
			sel = &model.HistoricalSource{Commit: c.Commit, ParentOrdinal: c.ParentOrdinal, Side: model.BeforeChange, Blob: c.BeforeBlob, Path: c.Path}
		}
	}
	if sel == nil {
		t.Fatal("no deletion")
	}
	got, err := e.Inspect(ctx, model.InspectRequest{Query: q, Historical: sel})
	if err != nil || string(got.Excerpt) != "retained exact bytes\n" {
		t.Fatal(got, err)
	}
	write(t, root, "new.txt", "new\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "advance")
	cached, err := e.History(ctx, model.HistoryRequest{Query: q})
	if err != nil || len(cached.Commits) != 2 {
		t.Fatal(cached, err)
	}
	advanced, err := e.History(ctx, model.HistoryRequest{Query: q, Enrich: true})
	if err != nil || len(advanced.Commits) != 3 {
		t.Fatal(advanced, err)
	}
	scanOK(t, e, model.ScanRequest{Root: root})
	preserved, err := e.History(ctx, model.HistoryRequest{Query: q})
	if err != nil || len(preserved.Commits) != 3 {
		t.Fatal(preserved, err)
	}
}

func TestHistoryControls(t *testing.T) {
	e, root := fixture(t)
	git(t, root, "init", "-q")
	write(t, root, "a.txt", "one")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "first")
	write(t, root, "a.txt", "two")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "second")
	scanOK(t, e, model.ScanRequest{Root: root})
	q := model.Query{Root: root}
	bounded, err := e.History(ctx, model.HistoryRequest{Query: q, Enrich: true, MaxCommits: 1})
	if err != nil || len(bounded.Commits) != 1 || !bounded.CoverageHistory.Bounded || bounded.CoverageHistory.Complete {
		t.Fatal(bounded, err)
	}
	full, err := e.History(ctx, model.HistoryRequest{Query: q, Enrich: true, Mode: model.HistoryReplace})
	if err != nil || len(full.Commits) != 2 || !full.CoverageHistory.Complete {
		t.Fatal(full, err)
	}
	git(t, root, "reset", "--hard", "HEAD~1")
	_, err = e.History(ctx, model.HistoryRequest{Query: q, Enrich: true})
	code(t, err, model.InvalidArgument)
	cached, _ := e.History(ctx, model.HistoryRequest{Query: q})
	if cached.Revision != full.Revision {
		t.Fatal("failed rewrite changed revision")
	}
	replaced, err := e.History(ctx, model.HistoryRequest{Query: q, Enrich: true, Mode: model.HistoryReplace})
	if err != nil || len(replaced.Commits) != 1 {
		t.Fatal(replaced, err)
	}
	for _, r := range []model.HistoryRequest{{Query: q, Mode: model.HistoryReplace}, {Query: q, Enrich: true, MaxCommits: -1}} {
		_, err = e.History(ctx, r)
		code(t, err, model.InvalidArgument)
	}
}
func TestParentAliasAndSnapshotCleanup(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "source")
	os.Mkdir(root, 0755)
	alias := filepath.Join(t.TempDir(), "alias")
	os.Symlink(parent, alias)
	lexical := filepath.Join(alias, "source")
	e, err := New(Options{Root: lexical, Index: filepath.Join(t.TempDir(), "db")})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	write(t, root, "a.txt", "hello")
	v := scanOK(t, e, model.ScanRequest{Root: lexical})
	if v.Root.AbsolutePath != lexical {
		t.Fatal(v.Root)
	}
	for i := 0; i < 20; i++ {
		_, err = e.Inspect(ctx, model.InspectRequest{Query: model.Query{Root: lexical}, ID: "missing"})
		code(t, err, model.NotFound)
	}
}

func TestPrepublicationCancellation(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "a.txt", "before")
	first := scanOK(t, e, model.ScanRequest{Root: root})
	write(t, root, "a.txt", "after")
	c, cancel := context.WithCancel(ctx)
	e.beforeCommit = func() error { cancel(); return nil }
	_, err := e.Scan(c, model.ScanRequest{Root: root})
	code(t, err, model.Canceled)
	e.beforeCommit = nil
	st, err := e.Status(ctx, model.StatusRequest{Root: root})
	if err != nil || st.Revision != first.Revision {
		t.Fatal(st, err)
	}
}

func TestStatReuse(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "a.go", "package a\nfunc A(){}\n")
	time.Sleep(1100 * time.Millisecond)
	first := scanOK(t, e, model.ScanRequest{Root: root})
	second := scanOK(t, e, model.ScanRequest{Root: root})
	if second.Read != 0 || second.Reused != 1 || first.Revision != second.Revision {
		t.Fatal(first, second)
	}
	facts, err := e.Facts(ctx)
	if err != nil || facts[0].File.Language != "go" || facts[0].File.Disposition != model.DispositionIndexed {
		t.Fatal(facts, err)
	}
}

func TestHealthOnScanReuseAndOverview(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "good.go", "package good\nfunc Meaning() {}\n")
	write(t, root, "bad.go", "package bad\nfunc ( }\n")
	write(t, root, "extra.unknownext", "plain text")
	for i := 0; i < 2; i++ {
		scan := scanOK(t, e, model.ScanRequest{Root: root})
		h := scan.Health
		if h == nil || h.Coverage != "partial" || h.Files != 3 || h.Parsed != 2 || h.ParseErrors != 1 || h.Unsupported != 1 || h.Symbols == nil || *h.Symbols < 1 || h.LastScan == "" {
			t.Fatalf("health %+v", h)
		}
		status, err := e.Status(ctx, model.StatusRequest{Root: root})
		if err != nil || !reflect.DeepEqual(status.Health, h) {
			t.Fatal(status.Health, err)
		}
		overview, err := e.Overview(ctx, model.OverviewRequest{Query: model.Query{Root: root}})
		if err != nil || !reflect.DeepEqual(overview.Health, h) {
			t.Fatal(overview.Health, err)
		}
		var sample *model.CoverageIssue
		for _, c := range overview.Coverage {
			if c.Language == "go" {
				sample = c.Example
			}
		}
		if sample == nil || sample.Path != "bad.go" || sample.Message == "" {
			t.Fatal(sample)
		}
		if _, err := e.Inspect(ctx, model.InspectRequest{Query: model.Query{Root: root}, ID: sample.ID}); err != nil {
			t.Fatal(err)
		}
	}
}
