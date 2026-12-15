package download

import (
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	wfs "github.com/sirmick/wash/internal/fs"
)

func TestAttachmentSingleUse(t *testing.T) {
	root := t.TempDir()
	name := "résumé #1.txt"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	fsys := wfs.New(root)
	if _, err := prepareDownload(fsys, []string{path, filepath.Dir(root)}); err == nil || err.Code != "outside_root" {
		t.Fatalf("outside path: %v", err)
	}
	s, err := prepareDownload(fsys, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	var finished int
	a := &attachmentServer{base: "/", finish: func(got *downloadSession, failure error) {
		finished++
		if got != s || failure != nil {
			t.Fatalf("unexpected completion: %v %v", got, failure)
		}
	}}
	targetURL := a.offer(s)
	request := func(method, target string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest(method, target, nil))
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d", method, target, w.Code, status)
		}
		return w
	}
	request("GET", (&url.URL{Path: path}).EscapedPath(), 404)
	request("GET", targetURL+"/other", 404)
	request("POST", targetURL, 404)
	request("HEAD", targetURL, 204)
	w := request("GET", targetURL, 200)
	if w.Body.String() != "hello" || w.Header().Get("Content-Length") != "5" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response: %v %q", w.Header(), w.Body)
	}
	kind, params, parseErr := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if parseErr != nil || kind != "attachment" || params["filename"] != name {
		t.Fatalf("disposition: %v %v %v", kind, params, parseErr)
	}
	request("GET", targetURL, 404)
	request("HEAD", targetURL, 404)
	if finished != 1 {
		t.Fatalf("completed %d times", finished)
	}
}

func TestAttachmentAbortFailedZip(t *testing.T) {
	// A source disappeared after selection. Returning normally would
	// tell the browser the chunked response was complete.
	s := &downloadSession{zip: true, filename: "gone.zip", paths: []string{filepath.Join(t.TempDir(), "gone")}}
	var failure error
	a := &attachmentServer{base: "/", finish: func(_ *downloadSession, err error) { failure = err }}
	defer func() {
		if p := recover(); p != http.ErrAbortHandler || failure == nil {
			t.Fatalf("panic = %v, failure = %v", p, failure)
		}
	}()
	a.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", a.offer(s), nil))
}
