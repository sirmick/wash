package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestPathRoundTrip(t *testing.T) {
	for _, p := range []Path{"a/hello.go", "a\nb", Path("raw/\xff%\\name")} {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var got Path
		if err = json.Unmarshal(b, &got); err != nil || got != p {
			t.Fatalf("%q: %q %v", p, got, err)
		}
	}
	for _, p := range []Path{"", "/abs", "a/../b", "./a", "a//b", "a/", "a\x00b"} {
		if p.Validate() == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	var p Path
	if json.Unmarshal([]byte(`{"base64":"/w=="}`), &p) != nil || p != Path("\xff") {
		t.Fatal("lost non-UTF8 byte")
	}
}
func TestRanges(t *testing.T) {
	src := []byte("α\r\n猫x\n")
	r, err := RangeFor(src, 4, 8)
	if err != nil {
		t.Fatal(err)
	}
	if r.Start != (Position{4, 1, 0}) || r.End != (Position{8, 1, 4}) {
		t.Fatalf("%+v", r)
	}
	eof, err := RangeFor(src, 9, 9)
	if err != nil || eof.Start != (Position{9, 2, 0}) {
		t.Fatalf("%+v %v", eof, err)
	}
	for _, pair := range [][2]int64{{-1, 0}, {4, 3}, {0, 10}} {
		if _, err := RangeFor(src, pair[0], pair[1]); err == nil {
			t.Fatal("accepted invalid offsets")
		}
	}
	if err = r.Validate(int64(len(src))); err != nil {
		t.Fatal(err)
	}
	if (Range{Start: Position{0, 0, 2}, End: Position{1, 0, 1}}).Validate(1) == nil {
		t.Fatal("accepted reversed columns")
	}
}
func TestIDs(t *testing.T) {
	h := HashContent([]byte("abc"))
	if h != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal(h)
	}
	if FactID("x", "ab", "c") == FactID("x", "a", "bc") {
		t.Fatal("ambiguous framing")
	}
	if FactID("x", "a") == FactID("y", "a") {
		t.Fatal("domain collision")
	}
	r, _ := RangeFor([]byte("func x"), 0, 6)
	a := DefinitionID("a.go", h, "extract-v1", "x", "function", r)
	if a != DefinitionID("a.go", h, "extract-v1", "x", "function", r) {
		t.Fatal("unstable")
	}
	if a == DefinitionID("b.go", h, "extract-v1", "x", "function", r) {
		t.Fatal("path identity collapsed")
	}
	if a == DefinitionID("a.go", h, "extract-v2", "x", "function", r) {
		t.Fatal("version ignored")
	}
}
func TestCanonicalManifest(t *testing.T) {
	a := Manifest{Files: []ManifestFile{{Path: "z.go", Content: "z"}, {Path: Path("\xff.go"), Content: "raw"}, {Path: "a.go", Content: "a"}}, Refs: []RefTarget{{"refs/heads/z", "2"}, {"HEAD", "1"}}}
	b := a
	b.Files = []ManifestFile{a.Files[2], a.Files[0], a.Files[1]}
	b.Refs = []RefTarget{a.Refs[1], a.Refs[0]}
	x, err := CanonicalManifest(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := CanonicalManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(x, y) {
		t.Fatalf("order-dependent:\n%s\n%s", x, y)
	}
	if a.Files[0].Path != "z.go" || a.Refs[0].Name != "refs/heads/z" {
		t.Fatal("mutated caller")
	}
	b.Files = append(b.Files, b.Files[0])
	if _, err = CanonicalManifest(b); err == nil {
		t.Fatal("duplicate path accepted")
	}
	b = a
	b.Refs = []RefTarget{{"HEAD", "1"}, {"HEAD", "2"}}
	if _, err = CanonicalManifest(b); err == nil {
		t.Fatal("duplicate ref accepted")
	}
	x, _ = CanonicalManifest(Manifest{})
	y, _ = CanonicalManifest(Manifest{Files: []ManifestFile{}, Refs: []RefTarget{}})
	if !bytes.Equal(x, y) {
		t.Fatal("nil/empty mismatch")
	}
}
func TestPagination(t *testing.T) {
	for _, p := range []PageRequest{{Limit: -1}, {Limit: 501}, {Cursor: "continuation"}} {
		var e *APIError
		if !errors.As(ValidatePage(Query{}, p), &e) || e.Code != InvalidArgument {
			t.Fatalf("accepted %+v", p)
		}
	}
	if err := ValidatePage(Query{Revision: "r1"}, PageRequest{Limit: 500, Cursor: "c"}); err != nil {
		t.Fatal(err)
	}
}

func TestEdgeEvidenceCanonicalization(t *testing.T) {
	a := Provenance{Method: "lexical", Version: "1", Evidence: []ID{"b", "a", "a"}}
	b := Provenance{Method: "lexical", Version: "1", Evidence: []ID{"a", "b"}}
	if EdgeID("r", "d", "", Calls, Confirmed, a) != EdgeID("r", "d", "", Calls, Confirmed, b) {
		t.Fatal("evidence order affected identity")
	}
	if a.Evidence[0] != "b" {
		t.Fatal("mutated provenance")
	}
	if EdgeID("r", "d", "", Calls, Confirmed, a) == EdgeID("r", "d", "", Calls, Candidate, a) {
		t.Fatal("certainty missing from identity")
	}
}
