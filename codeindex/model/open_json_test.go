package model

import (
	"encoding/json"
	"testing"
)

func TestOpenDirectoryJSON(t *testing.T) {
	for _, p := range []Path{".", "src/sub", Path("raw\xff")} {
		req := OpenRequest{Query: Query{Root: "/checkout", Revision: "revision"}, Directory: &p}
		b, e := json.Marshal(req)
		if e != nil {
			t.Fatal(e)
		}
		var got OpenRequest
		if e = json.Unmarshal(b, &got); e != nil {
			t.Fatal(e)
		}
		if got.Directory == nil || *got.Directory != p || got.Query != req.Query {
			t.Fatalf("roundtrip: %s", b)
		}
		loc := Location{Path: p, Kind: Directory}
		b, e = json.Marshal(loc)
		if e != nil {
			t.Fatal(e)
		}
		var out Location
		if e = json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		if out.Path != p || out.Kind != Directory {
			t.Fatalf("location roundtrip: %s", b)
		}
	}
}
func TestOpenDirectoryRejects(t *testing.T) {
	for _, s := range []string{`{}`, `{"id":"x","directory":"."}`, `{"directory":""}`, `{"directory":"/tmp"}`, `{"directory":".."}`, `{"directory":"./x"}`, `{"directory":"x/."}`, `{"directory":"x//y"}`, `{"directory":null}`, `{"directory":".","directory":"src"}`, `{"directory":".","extra":true}`, `{"directory":{"base64":"Lg==","base64":"Lg=="}}`} {
		var r OpenRequest
		if e := json.Unmarshal([]byte(s), &r); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{`{"path":"."}`, `{"path":".","kind":"regular"}`, `{"path":"x","kind":"symlink"}`} {
		var l Location
		if e := json.Unmarshal([]byte(s), &l); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	var p Path
	if e := json.Unmarshal([]byte(`"."`), &p); e == nil {
		t.Fatal("ordinary dot Path accepted")
	}
	if _, e := json.Marshal(Path(".")); e == nil {
		t.Fatal("ordinary dot Path marshaled")
	}
}
