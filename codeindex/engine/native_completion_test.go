package engine

import (
	"context"
	"testing"

	"github.com/sirmick/wash/codeindex/model"
)

type recordHost struct{ locations []model.Location }

func (h *recordHost) Open(_ context.Context, l model.Location) (model.OpenState, error) {
	h.locations = append(h.locations, l)
	return model.Opened, nil
}
func TestDirectoryAndTextMetadata(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "extensionless", "searchable bytes")
	write(t, root, "binary", "\x00\xff")
	st := scanOK(t, e, model.ScanRequest{Root: root})
	h := &recordHost{}
	e.host = h
	for _, p := range []model.Path{".", "sub", "raw\xff"} {
		v, err := e.Open(ctx, model.OpenRequest{Query: model.Query{Root: root, Revision: st.Revision}, Directory: &p})
		if err != nil || v.Location.Path != p || v.Location.Kind != model.Directory || v.Location.Content != "" || v.Location.Range != nil || v.Location.IndexedText {
			t.Fatal(v, err)
		}
	}
	for _, p := range []model.Path{"extensionless", "binary"} {
		v, err := e.Open(ctx, model.OpenRequest{Query: model.Query{Root: root}, ID: model.FileID(p)})
		if err != nil || v.Location.Kind != model.Regular || v.Location.IndexedText != (p == "extensionless") {
			t.Fatal(v, err)
		}
	}
	p := model.Path(".")
	_, err := e.Open(ctx, model.OpenRequest{Query: model.Query{Root: root, Revision: "obsolete"}, Directory: &p})
	code(t, err, model.StaleRevision)
	e.host = nil
	_, err = e.Open(ctx, model.OpenRequest{Query: model.Query{Root: root}, Directory: &p})
	code(t, err, model.HostUnavailable)
}
func TestScanPostpublicationCancellation(t *testing.T) {
	e, root := fixture(t)
	write(t, root, "a.txt", "before")
	old := scanOK(t, e, model.ScanRequest{Root: root})
	write(t, root, "a.txt", "after changed")
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	e.afterCommit = cancel
	got, err := e.Scan(c, model.ScanRequest{Root: root, Verify: true})
	if err != nil || got.Revision == old.Revision || got.Read != 1 || got.Discovered != 1 {
		t.Fatal(got, err)
	}
	e.afterCommit = nil
	status, err := e.Status(ctx, model.StatusRequest{Root: root})
	if err != nil || status.Revision != got.Revision {
		t.Fatal(status, got, err)
	}
}
func TestHistoryPublicationCancellation(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{false: "before", true: "after"}[after], func(t *testing.T) {
			e, root := fixture(t)
			git(t, root, "init", "-q")
			write(t, root, "a.txt", "history text")
			git(t, root, "add", ".")
			git(t, root, "commit", "-qm", "first")
			old := scanOK(t, e, model.ScanRequest{Root: root})
			c, cancel := context.WithCancel(ctx)
			defer cancel()
			if after {
				e.afterHistoryCommit = cancel
			} else {
				e.beforeHistoryCommit = func() error { cancel(); return nil }
			}
			got, err := e.History(c, model.HistoryRequest{Query: model.Query{Root: root}, Enrich: true})
			status, se := e.Status(ctx, model.StatusRequest{Root: root})
			if se != nil {
				t.Fatal(se)
			}
			if after {
				if err != nil || got.Revision == old.Revision || got.Revision != status.Revision || len(got.Commits) != 1 {
					t.Fatal(got, status, err)
				}
			} else {
				if err == nil || status.Revision != old.Revision {
					t.Fatal(got, status, err)
				}
			}
		})
	}
}
