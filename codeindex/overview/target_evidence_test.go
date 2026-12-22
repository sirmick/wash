package overview

import (
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
	"reflect"
	"sort"
	"testing"
)

func TestSharedRustTargetEvidence(t *testing.T) {
	root := facts(t, "Cargo.toml", "[[bin]]\nname=\"one\"\npath=\"inner/src/main.rs\"\n[[bin]]\nname=\"two\"\npath=\"inner/src/main.rs\"\n")
	inner := facts(t, "inner/Cargo.toml", "[package]\nname=\"inner\"\n[[bin]]\nname=\"explicit\"\npath=\"src/main.rs\"\n")
	src := facts(t, "inner/src/main.rs", "fn main() {}\n")
	files := []model.FileFacts{root, inner, src}
	o := Build(files)
	if len(o.EntryPoints) != 1 {
		t.Fatalf("entries: %+v", o.EntryPoints)
	}
	want := []model.ID{root.File.ID, inner.File.ID, src.File.ID, src.Definitions[0].ID}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if !reflect.DeepEqual(o.EntryPoints[0].Provenance.Evidence, want) {
		t.Fatalf("evidence=%v want all unique witnesses %v", o.EntryPoints[0].Provenance.Evidence, want)
	}
	a, _ := json.Marshal(o)
	for _, order := range [][]model.FileFacts{{inner, root, src}, {src, inner, root}, {root, src, inner}} {
		b, _ := json.Marshal(Build(order))
		if string(a) != string(b) {
			t.Fatal("shared target output depends on manifest arrival order")
		}
	}
}
