package download

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/unixsock"
	"github.com/sirmick/wash/pkg/sdk"
)

// One private ingress per app instance. The URL never takes a filesystem
// path. Each random suffix grants one GET of just the validated selection.
type attachmentServer struct {
	base    string
	pending sync.Map // URL path -> *downloadSession
	finish  func(*downloadSession, error)
}

func publishAttachments(c *sdk.Conn) *attachmentServer {
	ln, sock, cleanup, err := unixsock.Listen("wash-download-")
	if err != nil {
		log.Printf("download: using raw channel: %v", err)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	base, err := c.PublishIngress(ctx, "unix", sock)
	if err != nil {
		cleanup()
		log.Printf("download: using raw channel: %v", err)
		return nil
	}
	a := &attachmentServer{base: base, finish: func(s *downloadSession, err error) {
		finishDownload(c, nil, s, err)
	}}
	srv := &http.Server{Handler: a}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("download: attachment server stopped: %v", err)
		}
	}()
	// The router drops ingress on instance teardown. Close synchronously
	// on exit since a goroutine waiting on c.Done can lose the exit race.
	sdk.OnTerminate(func() {
		_ = srv.Close()
		cleanup()
	})
	return a
}

func (a *attachmentServer) offer(s *downloadSession) string {
	key := rand.Text()
	path := "/" + key
	a.pending.Store(path, s)
	// Only the start is time-limited. A slow GET can run indefinitely.
	time.AfterFunc(time.Minute, func() { a.pending.Delete(path) })
	return a.base + key
}

func (a *attachmentServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A HEAD probe lets the browser fall back when this shell has no
	// HTTP route to the router (e.g. the in-browser VM).
	if r.Method == http.MethodHead {
		if _, ok := a.pending.Load(r.URL.Path); ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	v, ok := a.pending.LoadAndDelete(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s := v.(*downloadSession)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": s.filename}))
	if err := writeAttachment(w, s); err != nil {
		a.finish(s, err)
		// A clean end to a chunked ZIP response would save a corrupt archive.
		panic(http.ErrAbortHandler)
	}
	a.finish(s, nil)
}

func writeAttachment(w http.ResponseWriter, s *downloadSession) error {
	if s.zip {
		return streamZip(w, s.paths)
	}
	f, err := os.Open(s.paths[0])
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() && info.Size() > 0 {
		// Give the browser progress and catch truncation during transfer.
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		_, err = io.CopyN(w, f, info.Size())
	} else {
		// Virtual files can report size zero but still have content.
		_, err = io.Copy(w, f)
	}
	return err
}
