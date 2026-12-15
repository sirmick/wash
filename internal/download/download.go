// Package download streams confined files and ZIP archives from fm and edit.
// download_begin validates the selection and returns a download ID and name.
// The reply includes a one-use HTTP attachment URL when supported.
// Otherwise download_channel announces a raw channel followed by download_done.
package download

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sirmick/wash/internal/bulkops"
	wfs "github.com/sirmick/wash/internal/fs"
	"github.com/sirmick/wash/pkg/sdk"
)

var downloadSeq atomic.Uint64

type downloadBeginReq struct {
	Paths []string `json:"paths"`
	HTTP  bool     `json:"http"`
}

type downloadBeginResp struct {
	ID         string `json:"id"`
	URL        string `json:"url,omitempty"`
	DownloadID string `json:"download_id"`
	Filename   string `json:"filename"`
}

// downloadSession describes one validated selection.
type downloadSession struct {
	id       string
	paths    []string // confined absolute source paths
	zip      bool     // stream a zip archive vs a lone file
	filename string   // what the browser saves it as
}

// Register wires download_begin on b. Every path is confined to fsys, the
// app's own sandbox.
func Register(b *sdk.Bus, fsys *wfs.FS) {
	// PublishIngress waits for the SDK read loop, so initialize lazily on
	// the writer goroutine, never inside the bus handler.
	ingress := sync.OnceValue(func() *attachmentServer {
		return publishAttachments(b.Conn())
	})
	sdk.HandleVoid(b, "download_begin", func(c *sdk.Conn, id string, req downloadBeginReq) error {
		go func() {
			s, err := prepareDownload(fsys, req.Paths)
			if err != nil {
				b.EmitOrLog("download_begin_err", map[string]any{"id": id, "code": err.Code, "msg": err.Msg})
				return
			}
			s.id = "dl-" + c.InstanceID() + "-" + strconv.FormatUint(downloadSeq.Add(1), 10)
			reply := downloadBeginResp{ID: id, DownloadID: s.id, Filename: s.filename}
			if req.HTTP {
				if srv := ingress(); srv != nil {
					reply.URL = srv.offer(s)
				}
			}
			b.EmitOrLog("download_begin_ok", reply)
			if reply.URL == "" {
				runDownloadWriter(c, b, s)
			}
		}()
		return nil
	})
}

func fsErr(err error) *sdk.Err {
	return &sdk.Err{Code: wfs.ErrCode(err), Msg: err.Error()}
}

func prepareDownload(fsys *wfs.FS, paths []string) (*downloadSession, *sdk.Err) {
	if len(paths) == 0 {
		return nil, &sdk.Err{Code: sdk.ErrBadRequest, Msg: "no paths"}
	}
	s := &downloadSession{zip: len(paths) > 1, filename: "wash-download.zip"}
	for _, p := range paths {
		a, err := fsys.Confine(p)
		if err != nil {
			return nil, fsErr(err)
		}
		fi, err := os.Lstat(a)
		if err != nil {
			return nil, fsErr(err)
		}
		s.paths = append(s.paths, a)
		if len(paths) == 1 {
			s.filename = filepath.Base(a)
			if fi.IsDir() {
				s.zip = true
				s.filename += ".zip"
			}
		}
	}
	return s, nil
}

// runDownloadWriter opens the raw channel, announces it, streams the
// payload, then reports the terminal status (which doubles as the FE's
// finalize trigger).
func runDownloadWriter(c *sdk.Conn, b *sdk.Bus, s *downloadSession) {
	// File channel: bulk + creditless (lossless). A download yields to
	// interactive traffic but is never frame-dropped (docs/QOS.md).
	ch, err := c.OpenChannelFile(context.Background(), c.WindowID())
	if err != nil {
		finishDownload(c, b, s, fmt.Errorf("channel open: %w", err))
		return
	}
	defer ch.Close()
	b.EmitOrLog("download_channel", map[string]any{"download_id": s.id, "channel_id": uint64(ch.ID())})

	bw := bufio.NewWriterSize(ch, 64*1024)
	var werr error
	if s.zip {
		werr = streamZip(bw, s.paths)
	} else {
		werr = streamFile(bw, s.paths[0])
	}
	if werr == nil {
		werr = bw.Flush()
	}
	finishDownload(c, b, s, werr)
}

// Both transports toast completion. Only raw channels need a bus finalize signal.
func finishDownload(c *sdk.Conn, b *sdk.Bus, s *downloadSession, err error) {
	status, msg := "done", ""
	if err != nil {
		status, msg = "failed", err.Error()
	}
	log.Printf("%s download id=%s status=%s file=%q zip=%v err=%q", "wash-"+strings.TrimPrefix(c.Manifest().ID, "com.wash."), s.id, status, s.filename, s.zip, msg)
	// EmitBulk, NOT Emit: download_done is the FE's finalize trigger and
	// MUST arrive after the last file byte. The file channel streams at
	// ClassBulk, but a plain Emit goes ClassInteractive — and the router's
	// strict-priority scheduler drains Interactive ahead of Bulk, so an
	// Interactive download_done overtakes file bytes still queued in the
	// Bulk lane and the FE saves an empty/truncated blob (a real e2e flake:
	// fm-download "exact bytes" returned ""). Sent at Bulk it rides the same
	// FIFO lane behind the bytes, so ordering holds.
	if b != nil {
		b.EmitBulkOrLog("download_done", map[string]any{"download_id": s.id, "status": status, "error": msg})
	}
	if err != nil {
		c.Fail("Download failed: "+s.filename, err)
	} else {
		c.Info("Download ready", s.filename)
	}
}

// streamFile copies a single regular file's bytes to w.
func streamFile(w io.Writer, abs string) error {
	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

// streamZip writes a zip of every path to w. Directories are walked
// recursively; each top-level selection keeps its own base name as the
// archive prefix (so dl of dir "proj" yields proj/… inside the zip).
//
// The writer itself is bulkops.WriteArchive — the same one fm's
// "Compress" verb uses — so a downloaded zip and a zip made on the host
// have identical contents. That is what fixed this function's two
// long-standing holes: symlinks were dropped (a top-level one silently
// produced an EMPTY zip, since it is neither a dir nor a regular file),
// and empty directories vanished because only file entries were written.
func streamZip(w io.Writer, paths []string) error {
	return bulkops.WriteArchive(w, "download.zip", paths, nil)
}
