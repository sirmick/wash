package model

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRefNamesLosslessAndDistinct(t *testing.T) {
	for _, raw := range []RefName{"HEAD", "refs/heads/main", "refs/heads/猫", "refs/heads/YWJj", RefName("refs/heads/\xff")} {
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var got RefName
		if err = json.Unmarshal(b, &got); err != nil || got != raw {
			t.Fatalf("%q %s %v", raw, b, err)
		}
		request := HistoryRequest{Ref: raw}
		b, err = json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		var decoded HistoryRequest
		if err = json.Unmarshal(b, &decoded); err != nil || decoded.Ref != raw {
			t.Fatalf("request: %s %v", b, err)
		}
	}
	a, _ := CanonicalManifest(Manifest{Refs: []RefTarget{{RefName("refs/heads/\xff"), "1"}}})
	b, _ := CanonicalManifest(Manifest{Refs: []RefTarget{{RefName("refs/heads/\xfe"), "1"}}})
	if bytes.Equal(a, b) {
		t.Fatal("distinct invalid UTF-8 refs collapsed")
	}
	for _, bad := range []RefName{"", "main", "refs/heads/a\nb", "refs/heads/a b", "refs//x", "refs/.x", "refs/x.lock", "refs/x..y", "refs/x@{y", "refs/x.", "refs/x\\y"} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
func TestHistoricalInspectDeletedFile(t *testing.T) {
	blob := strings.Repeat("a", 40)
	change := Change{Commit: strings.Repeat("b", 40), ParentOrdinal: 0, Path: "gone/猫.go", Kind: Deleted, BeforeBlob: blob}
	request := InspectRequest{Query: Query{Root: "/checkout", Revision: "r1"}, Historical: &HistoricalSource{Commit: change.Commit, ParentOrdinal: change.ParentOrdinal, Side: BeforeChange, Blob: change.BeforeBlob, Path: change.Path, StartByte: 3}, MaxBytes: 128, ContextLines: 2}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var got InspectRequest
	if err = json.Unmarshal(wire, &got); err != nil || got.Historical.Blob != blob || got.Historical.Path != change.Path || got.MaxBytes != 128 {
		t.Fatalf("%s %v", wire, err)
	}
	if err = (BlobRequest{Root: "/checkout", ObjectID: blob, StartByte: 3, MaxBytes: 128, ContextLines: 2}).Validate(); err != nil {
		t.Fatal(err)
	}
	result := InspectResult{Location: &Location{Path: change.Path, GitObject: blob}, Historical: request.Historical, Excerpt: Text("old bytes")}
	resultWire, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded InspectResult
	if err = json.Unmarshal(resultWire, &decoded); err != nil || decoded.Historical.Commit != change.Commit || decoded.Historical.Side != BeforeChange || decoded.Historical.ParentOrdinal != 0 {
		t.Fatalf("lost citation provenance: %s %v", resultWire, err)
	}
	request.Historical.Side = "unknown"
	if request.Validate() == nil {
		t.Fatal("allowed missing provenance")
	}
	request.Historical.Side = BeforeChange
	request.ID = "current-symbol"
	if request.Validate() == nil {
		t.Fatal("allowed current and historical selectors")
	}
	request.ID = ""
	request.Historical.Blob = "HEAD:gone/file"
	if request.Validate() == nil {
		t.Fatal("allowed moving blob expression")
	}
	request.Historical.Blob = blob
	request.ContextLines = 1001
	if request.Validate() == nil {
		t.Fatal("unbounded context")
	}
	request.ContextLines = 0
	request.MaxBytes = 1<<20 + 1
	if request.Validate() == nil {
		t.Fatal("unbounded excerpt")
	}
	if (InspectRequest{}).Validate() == nil {
		t.Fatal("empty selection")
	}
}
func TestHistoryBatchRoundTripPreservesParentOrder(t *testing.T) {
	batch := HistoryBatch{Mode: HistoryReplace, TraversalComplete: true, Coverage: HistoryCoverage{Refs: []RefTarget{{"HEAD", "merge"}}, Shallow: true, MissingObjects: []string{"missing"}}, Commits: []Commit{{ObjectID: "merge", Parents: []string{"z-parent", "a-parent"}, Message: Text("merge branches")}}, Changes: []Change{{Commit: "merge", ParentOrdinal: 1, Path: "deleted.go", Kind: Deleted, BeforeBlob: "blob"}}}
	wire, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	var got HistoryBatch
	if err = json.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	if !got.TraversalComplete || got.Coverage.Complete || got.Commits[0].Parents[0] != "z-parent" || got.Changes[0].ParentOrdinal != 1 || got.Mode != HistoryReplace {
		t.Fatalf("lost history semantics: %s", wire)
	}
}

func TestIncrementalHistoryWireKeepsBaseAndNewTips(t *testing.T) {
	oldTip, newTip := strings.Repeat("a", 40), strings.Repeat("b", 40)
	batch := HistoryBatch{Mode: HistoryMerge, BaseRefs: []RefTarget{{"HEAD", oldTip}}, Policy: "reachable-v1", TraversalComplete: true, Coverage: HistoryCoverage{Refs: []RefTarget{{"HEAD", newTip}}, Bounded: true, Complete: false}, Commits: []Commit{{ObjectID: newTip, Parents: []string{oldTip}}}}
	b, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	var got HistoryBatch
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.BaseRefs[0].ObjectID != oldTip || got.Coverage.Refs[0].ObjectID != newTip || got.Commits[0].Parents[0] != oldTip || got.Coverage.Complete || !got.Coverage.Bounded || !got.TraversalComplete || got.Policy != "reachable-v1" {
		t.Fatalf("lost delta/coverage distinction: %s", b)
	}
}
