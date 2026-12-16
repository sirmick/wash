package pathlink

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	wfs "github.com/sirmick/wash/internal/fs"
)

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		in        string
		path      string
		line, col int
	}{
		{"a/b.go", "a/b.go", 0, 0},
		{"a/b.go:42", "a/b.go", 42, 0},
		{"a/b.go:42:7", "a/b.go", 42, 7},
		{"a/b.go:0", "a/b.go:0", 0, 0},
		{"a/b.go:x", "a/b.go:x", 0, 0},
		{"C:12", "C", 12, 0},
		{":12", ":12", 0, 0},
		{"a.c:146-148", "a.c", 146, 0},
		{"a/b.go#L42", "a/b.go", 42, 0},
		{"a/b.go#L42C7", "a/b.go", 42, 7},
		{"a/b.go#L42-L60", "a/b.go", 42, 0},
		{"a/b.go#L0", "a/b.go#L0", 0, 0},
		{"#L4", "#L4", 0, 0},
	} {
		p, l, col := Split(c.in)
		if p != c.path || l != c.line || col != c.col {
			t.Errorf("Split(%q) = %q %d %d, want %q %d %d", c.in, p, l, col, c.path, c.line, c.col)
		}
	}
}

func TestResolve(t *testing.T) {
	fs := wfs.New("")
	top := t.TempDir()
	base := filepath.Join(top, "proj")
	mk := func(rel string) {
		p := filepath.Join(top, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("proj/main.go")
	mk("proj/src/app.ts")
	mk("outside.txt")
	if err := os.Symlink(filepath.Join(top, "outside.txt"), filepath.Join(base, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "main.go"), filepath.Join(base, "alias.go")); err != nil {
		t.Fatal(err)
	}

	ok := func(tok, path string, line, col int) {
		t.Helper()
		h, found := Resolve(fs, base, tok)
		want := Hit{Token: tok, Path: path, Line: line, Col: col, Dir: strings.HasSuffix(path, "src") || strings.HasSuffix(path, "proj")}
		if !found || h != want {
			t.Errorf("Resolve(%q) = %+v %v, want %+v", tok, h, found, want)
		}
	}
	no := func(tok string) {
		t.Helper()
		if h, found := Resolve(fs, base, tok); found {
			t.Errorf("Resolve(%q) = %+v, want no link", tok, h)
		}
	}
	ok("main.go", filepath.Join(base, "main.go"), 0, 0)
	ok("./src/app.ts:12", filepath.Join(base, "src/app.ts"), 12, 0)
	ok(filepath.Join(base, "src/app.ts")+":3:9", filepath.Join(base, "src/app.ts"), 3, 9)
	ok("alias.go", filepath.Join(base, "alias.go"), 0, 0)
	no("missing.go")
	ok("src", filepath.Join(base, "src"), 0, 0)                                    // a folder, for the file manager
	ok("src/", filepath.Join(base, "src"), 0, 0)                                   // the way agents write a folder
	ok("src/app.ts:4-9", filepath.Join(base, "src/app.ts"), 4, 0)                  // a range opens at its first line
	ok("src/app.ts#L7", filepath.Join(base, "src/app.ts"), 7, 0)                   // a forge anchor
	ok(filepath.Join(top, "outside.txt"), filepath.Join(top, "outside.txt"), 0, 0) // absolute: explicit, anywhere it exists
	ok(base, base, 0, 0)                                                           // the folder itself, absolute
	ok("../outside.txt", filepath.Join(top, "outside.txt"), 0, 0)
	ok("escape.txt", filepath.Join(base, "escape.txt"), 0, 0)
	ok("file://"+filepath.Join(top, "outside.txt")+"#L5", filepath.Join(top, "outside.txt"), 5, 0)
	no("file://remote/etc/hosts")
	for _, tok := range []string{"../outside.txt", "escape.txt", filepath.Join(top, "outside.txt")} {
		if _, ok := Resolve(wfs.New(base), base, tok); ok {
			t.Errorf("escaped filesystem root: %s", tok)
		}
	}
	no(filepath.Join(top, "nowhere.txt")) // absolute but missing
	if _, found := Resolve(fs, "", "main.go"); found {
		t.Error("an empty base resolved a token")
	}
	if _, found := Resolve(fs, "proj", "main.go"); found {
		t.Error("a relative base resolved a token")
	}

	got := Probe(fs, base, []string{"main.go", "nope", "src/app.ts:1"})
	want := []Hit{
		{Token: "main.go", Path: filepath.Join(base, "main.go")},
		{Token: "src/app.ts:1", Path: filepath.Join(base, "src/app.ts"), Line: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Probe = %+v, want %+v", got, want)
	}
}

func TestUseFiles(t *testing.T) {
	dir := t.TempDir()
	if !(Hit{Path: dir, Dir: true}).UseFiles() {
		t.Fatal("folder should open in Files")
	}
	for _, tc := range []struct {
		name, body string
		files      bool
	}{
		{"notes.md", "# hello", false}, {"Makefile", "all:\n", false}, {"empty", "", false},
		{"unicode", strings.Repeat("a", 8191) + "π", false},
		{"data.txt", "a\x00b", true}, {"invalid", "\xff", true}, {"document.PDF", "%PDF-1.7", true},
		{"large.log", strings.Repeat("a", wfs.EditorReadLimit+1), true},
	} {
		path := filepath.Join(dir, tc.name)
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		if got := (Hit{Path: path}).UseFiles(); got != tc.files {
			t.Errorf("%s: UseFiles = %v", tc.name, got)
		}
	}
}

func TestMarkdownHeading(t *testing.T) {
	base := t.TempDir()
	fs := wfs.New(base)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(base, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "~~~\n## First live PSK31\n~~~\n## First live **PSK31**!\n## First live PSK31\n")
	tok := "README.md#first-live-psk31"
	if hits := Probe(fs, base, []string{tok}); len(hits) != 1 || hits[0].Line != 0 || hits[0].Token != tok {
		t.Fatal(hits)
	}
	for token, line := range map[string]int{tok: 4, tok + "-1": 5, tok + "-missing": 0, "README.md#L3": 3} {
		h, ok := Resolve(fs, base, token)
		if !ok || h.Line != line || h.Path != filepath.Join(base, "README.md") {
			t.Fatal(token, h)
		}
	}
	write(tok, "literal")
	if h, ok := Resolve(fs, base, tok); !ok || h.Path != filepath.Join(base, tok) {
		t.Fatal(h)
	}
}

func TestSandboxLinks(t *testing.T) {
	top := t.TempDir()
	root := filepath.Join(top, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	fs := wfs.New(root)
	for _, file := range []string{"notes.txt", "plot 1.PNG", "page.html", "plot%20.png"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, path, artifact string
		line                 int
	}{
		{"plot%201.PNG", "plot 1.PNG", "image", 0},
		{"plot 1.PNG", "plot 1.PNG", "image", 0},
		{"plot%2520.png", "plot%20.png", "image", 0},
		{"page.html", "page.html", "html", 0},
		{"notes.txt#L5", "notes.txt", "", 5},
	} {
		token := "sandbox:" + root + "/" + tc.name
		want := Hit{Token: token, Path: filepath.Join(root, tc.path), Artifact: tc.artifact, Line: tc.line}
		if hit, ok := Resolve(fs, "", token); !ok || hit != want {
			t.Errorf("Resolve(%q) = %+v, want %+v", token, hit, want)
		}
		if got := Probe(fs, root, []string{token}); len(got) != 1 || got[0] != want {
			t.Errorf("Probe(%q) = %+v", token, got)
		}
	}
	if h, ok := Resolve(fs, root, "page.html"); !ok || h.Artifact != "" {
		t.Fatal("ordinary HTML link changed")
	}
	outside := filepath.Join(top, "outside.png")
	if err := os.WriteFile(outside, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"sandbox:page.html", "sandbox://remote" + root + "/page.html", "sandbox://localhost" + root + "/page.html", "sandbox:" + root + "/page.html?query", "sandbox:" + root + "/plot%2.PNG", "sandbox:" + root + "/missing", "sandbox:" + outside, "sandbox:" + root + "/%2e%2e/outside.png"} {
		if h, ok := Resolve(fs, root, tok); ok {
			t.Errorf("unexpected hit %q: %+v", tok, h)
		}
	}
	read := ArtifactPath(fs)
	for _, token := range []string{root + "/page.html", "sandbox:" + root, "sandbox:" + root + "/notes.txt"} {
		if _, err := read(token); err == nil {
			t.Errorf("unexpected file read: %s", token)
		}
	}
	path := root + "/plot 1.PNG"
	token := "sandbox:" + path
	if got, err := read(token); err != nil || got != path {
		t.Fatal(got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := read(token); err == nil {
		t.Fatal("read followed a changed symlink outside the root")
	}
}
