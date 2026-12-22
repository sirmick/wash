package model

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestReadableWireRoundTrip(t *testing.T) {
	cases := []struct{ raw, wire string }{
		{"src/main.go", `"src/main.go"`},
		{"src/猫.go", `"src/猫.go"`},
		{"a\nb", `"a\nb"`},
		{"YWJj", `"YWJj"`},
		{"\xff", `{"base64":"/w=="}`},
		{"raw/\xff\n", `{"base64":"cmF3L/8K"}`},
	}
	for _, tc := range cases {
		t.Run(tc.wire, func(t *testing.T) {
			for _, value := range []any{Path(tc.raw), Text(tc.raw)} {
				got, err := json.Marshal(value)
				if err != nil || string(got) != tc.wire {
					t.Fatalf("%T: %s %v", value, got, err)
				}
			}
			var path Path
			var text Text
			if err := json.Unmarshal([]byte(tc.wire), &path); err != nil || string(path) != tc.raw {
				t.Fatalf("path: %q %v", path, err)
			}
			if err := json.Unmarshal([]byte(tc.wire), &text); err != nil || string(text) != tc.raw {
				t.Fatalf("text: %q %v", text, err)
			}
		})
	}
	for _, value := range []Text{nil, {}, Text("")} {
		b, err := json.Marshal(value)
		if err != nil || string(b) != `""` {
			t.Fatalf("empty: %s %v", b, err)
		}
	}
}
func TestTextWireRejectsMalformed(t *testing.T) {
	for _, wire := range []string{`null`, `{}`, `[]`, `12`, `{"base64":null}`, `{"base64":"!"}`, `{"base64":"/w==","extra":1}`, `{"base64":"/w==\n"}`, "\"\xff\""} {
		original := Text("unchanged")
		if err := json.Unmarshal([]byte(wire), &original); err == nil {
			t.Fatalf("accepted %s", wire)
		}
		if string(original) != "unchanged" {
			t.Fatal("mutated on failure")
		}
	}
}
func TestRetrievalTextIsReadable(t *testing.T) {
	values := []any{
		InspectResult{Location: &Location{Path: "main.go"}, Excerpt: Text("func main()")},
		SearchHit{Excerpt: Text("func main()")},
		Commit{Message: Text("func main()"), Author: GitPerson{Name: Text("猫"), Email: Text("a@example.org")}},
	}
	for _, value := range values {
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte(`"func main()"`)) {
			t.Fatalf("%T: unreadable %s", value, b)
		}
	}
}
