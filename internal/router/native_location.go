package router

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sirmick/wash/pkg/wire"
)

type nativeAck struct {
	Token string `json:"token"`
	Code  string `json:"code"`
	Msg   string `json:"msg"`
}
type nativeWait struct {
	target *AppInstance
	ch     chan nativeAck
}
type nativeRoutes struct {
	// spawn is overridden only by transport tests; production uses spawnAndRun.
	spawn        func(context.Context, *Entry) (*AppInstance, error)
	timeout      time.Duration
	mu           sync.Mutex
	busy         bool
	caller       *AppInstance
	request      string
	cancel       context.CancelFunc
	seq          atomic.Uint64
	pending      map[string]nativeWait
	destinations map[string]*AppInstance
}

func (r *Router) nativeReply(to *AppInstance, id, reqID string, result wire.OpenLocationResult, code, msg string) error {
	out := map[string]any{"kind": "open.location_ok", "id": id, "req_id": reqID, "state": result.State, "instance_id": result.InstanceID, "limitation": result.Limitation}
	if code != "" {
		out["kind"] = "open.location_err"
		out["code"] = code
		out["msg"] = msg
	}
	return to.WriteEvt(wire.NewEvtAppMsgFrom(to.WindowID, out, wire.Sender{AppID: RouterPeerAppID}))
}
func (r *Router) nativeAccept(from *AppInstance, data json.RawMessage) {
	var ack nativeAck
	if json.Unmarshal(data, &ack) != nil {
		return
	}
	r.native.mu.Lock()
	defer r.native.mu.Unlock()
	if w, ok := r.native.pending[ack.Token]; ok && w.target == from {
		select {
		case w.ch <- ack:
		default:
		}
	}
}
func (r *Router) nativeOpen(from *AppInstance, data json.RawMessage, id, reqID string) error {
	fail := func(code, msg string) error {
		return r.nativeReply(from, id, reqID, wire.OpenLocationResult{}, code, msg)
	}
	if from.Manifest == nil || !from.Manifest.HasCapability(CapOpen) || from.AppID != "com.wash.sourcegraphd" {
		return fail("unsupported", "native location requires source service CapOpen")
	}
	var req wire.OpenLocationRequest
	if json.Unmarshal(data, &req) != nil {
		return fail("invalid_argument", "invalid location")
	}
	if req.NativeContext == "" || req.NativeContext != r.nativeContext {
		return fail("host_unavailable", "wrong or expired native context")
	}
	r.native.mu.Lock()
	if r.native.busy {
		r.native.mu.Unlock()
		return fail("busy", "native navigation in progress")
	}
	timeout := r.native.timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r.native.caller = from
	r.native.request = reqID
	r.native.cancel = cancel
	r.native.busy = true
	r.native.mu.Unlock()
	go func() {
		defer func() {
			r.native.mu.Lock()
			r.native.busy = false
			r.native.caller = nil
			r.native.cancel = nil
			r.native.mu.Unlock()
		}()
		defer cancel()
		loc, result, code, msg := prepareNative(req)
		if code != "" {
			_ = fail(code, msg)
			return
		}
		target := r.resolveOpen(req.Path)
		if req.TargetKind == "directory" {
			target = r.nativeEntry("com.wash.fm")
		}
		if target == nil && req.IndexedText && req.TargetKind == "regular" {
			target = r.nativeEntry("com.wash.edit")
		}
		if target == nil {
			_ = fail("unsupported", "no registered native handler")
			return
		}
		// Only implementations with the acknowledgement protocol may be launched.
		switch target.Manifest.ID {
		case "com.wash.fm", "com.wash.edit", "com.wash.imageview":
		default:
			_ = fail("unsupported", "handler lacks native location protocol")
			return
		}
		r.mu.Lock()
		attached := r.headShell != nil
		r.mu.Unlock()
		if !attached {
			_ = fail("host_unavailable", "native display disconnected")
			return
		}
		key := from.InstanceID + "\x00" + req.Root + "\x00" + target.Manifest.ID
		r.native.mu.Lock()
		dest := r.native.destinations[key]
		r.native.mu.Unlock()
		r.mu.Lock()
		live := dest != nil && r.apps[dest.InstanceID] == dest
		r.mu.Unlock()
		if !live {
			dest = nil
		}
		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				_ = fail("host_unavailable", ctx.Err().Error())
				return
			}
			if dest == nil {
				var err error
				if r.native.spawn != nil {
					dest, err = r.native.spawn(ctx, target)
				} else {
					dest, err = r.spawnAndRun(ctx, target, false)
				}
				if err != nil {
					_ = fail("host_unavailable", err.Error())
					return
				}
			}
			token := fmt.Sprintf("native-%d", r.native.seq.Add(1))
			loc.Token = token
			ch := make(chan nativeAck, 1)
			r.native.mu.Lock()
			if r.native.pending == nil {
				r.native.pending = map[string]nativeWait{}
			}
			r.native.pending[token] = nativeWait{dest, ch}
			r.native.mu.Unlock()
			err := dest.WriteEvt(wire.NewEvtAppMsgFrom(dest.WindowID, map[string]any{"kind": "native.location", "token": loc.Token, "path": loc.Path, "line": loc.Line, "col": loc.Col}, wire.Sender{AppID: RouterPeerAppID}))
			var ack nativeAck
			if err == nil {
				select {
				case ack = <-ch:
				case <-ctx.Done():
					err = ctx.Err()
				}
			}
			r.native.mu.Lock()
			delete(r.native.pending, token)
			r.native.mu.Unlock()
			if err != nil {
				_ = fail("host_unavailable", err.Error())
				return
			}
			if ack.Code == "owned" && attempt == 0 {
				dest = nil
				continue
			}
			if ack.Code != "" {
				_ = fail(ack.Code, ack.Msg)
				return
			}
			r.native.mu.Lock()
			if r.native.destinations == nil {
				r.native.destinations = map[string]*AppInstance{}
			}
			if len(r.native.destinations) >= 128 {
				clear(r.native.destinations)
			}
			r.native.destinations[key] = dest
			r.native.mu.Unlock()
			result.InstanceID = dest.InstanceID
			_ = r.nativeReply(from, id, reqID, result, "", "")
			return
		}
	}()
	return nil
}
func (r *Router) nativeEntry(id string) *Entry {
	for _, e := range r.reg.Entries() {
		if e.Enabled() && e.Manifest.ID == id {
			return e
		}
	}
	return nil
}

// prepareNative confines before opening, bounds reads, and positions only exact
// matching content. Indexed evidence stays with the caller unchanged.
func prepareNative(req wire.OpenLocationRequest) (wire.NativeLocation, wire.OpenLocationResult, string, string) {
	loc := wire.NativeLocation{Path: req.Path}
	result := wire.OpenLocationResult{State: "opened"}
	fail := func(code, msg string) (wire.NativeLocation, wire.OpenLocationResult, string, string) {
		return loc, result, code, msg
	}
	if !utf8.ValidString(req.Root) || !utf8.ValidString(req.Path) {
		return fail("unsupported", "native paths require UTF-8")
	}
	if !filepath.IsAbs(req.Root) || !filepath.IsAbs(req.Path) || filepath.Clean(req.Root) != req.Root || filepath.Clean(req.Path) != req.Path {
		return fail("invalid_argument", "absolute canonical paths required")
	}
	contained := func(root, path string) bool {
		rel, err := filepath.Rel(root, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if !contained(req.Root, req.Path) {
		return fail("invalid_argument", "path outside root")
	}
	ri, err := os.Lstat(req.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return fail("missing_target", err.Error())
		}
		return fail("io_failure", err.Error())
	}
	if ri.Mode()&os.ModeSymlink != 0 || !ri.IsDir() {
		return fail("unsupported", "invalid root")
	}
	root, err := filepath.EvalSymlinks(req.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return fail("missing_target", err.Error())
		}
		return fail("io_failure", err.Error())
	}
	path, err := filepath.EvalSymlinks(req.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return fail("missing_target", err.Error())
		}
		return fail("io_failure", err.Error())
	}
	if !contained(root, path) {
		return fail("unsupported", "symlink escapes root")
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fail("missing_target", err.Error())
		}
		return fail("io_failure", err.Error())
	}
	if req.TargetKind == "directory" {
		if !info.IsDir() {
			return fail("invalid_argument", "not a directory")
		}
		return loc, result, "", ""
	}
	if req.TargetKind != "regular" || !info.Mode().IsRegular() {
		return fail("unsupported", "not a regular file")
	}
	if req.ContentHash != "" {
		if info.Size() > 16<<20 {
			return fail("resource_exhausted", "native verification exceeds 16 MiB")
		}
		rootFD, err := os.OpenRoot(root)
		if err != nil {
			return fail("io_failure", err.Error())
		}
		defer rootFD.Close()
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fail("unsupported", err.Error())
		}
		f, err := rootFD.Open(rel)
		if err != nil {
			return fail("io_failure", err.Error())
		}
		data, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
		f.Close()
		if err != nil {
			return fail("io_failure", err.Error())
		}
		if len(data) > 16<<20 {
			return fail("resource_exhausted", "native verification exceeds 16 MiB")
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != req.ContentHash {
			result.State = "opened_stale"
		} else if req.ByteOffset != nil {
			line, col, err := nativePosition(data, *req.ByteOffset)
			if err != nil {
				return fail("unsupported", err.Error())
			} else {
				loc.Line = line
				loc.Col = col
			}
		}
	}
	return loc, result, "", ""
}
func nativePosition(data []byte, offset int64) (int, int, error) {
	if offset < 0 || offset > int64(len(data)) || !utf8.Valid(data) || (offset < int64(len(data)) && !utf8.RuneStart(data[offset])) {
		return 0, 0, fmt.Errorf("unsupported source encoding or byte offset")
	}
	line, col := 1, 1
	for i := 0; i < int(offset); {
		r, n := utf8.DecodeRune(data[i:])
		if r == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			if int(offset) == i+1 {
				return 0, 0, fmt.Errorf("offset inside CRLF")
			}
			i++
			r = '\n'
		}
		if r == '\n' {
			line++
			col = 1
		} else if r > 0xffff {
			col += 2
		} else {
			col++
		}
		i += n
	}
	return line, col, nil
}

// nativeGone releases scoped handles and wakes waiters on disconnect.
func (r *Router) nativeGone(inst *AppInstance) {
	r.native.mu.Lock()
	defer r.native.mu.Unlock()
	if r.native.caller == inst && r.native.cancel != nil {
		r.native.cancel()
	}
	for key, dest := range r.native.destinations {
		if dest == inst || strings.HasPrefix(key, inst.InstanceID+"\x00") {
			delete(r.native.destinations, key)
		}
	}
	for _, w := range r.native.pending {
		if w.target == inst {
			select {
			case w.ch <- nativeAck{Code: "host_unavailable", Msg: "target disconnected"}:
			default:
			}
		}
	}
}
func (r *Router) nativeCancel(from *AppInstance, reqID string) {
	r.native.mu.Lock()
	defer r.native.mu.Unlock()
	if r.native.caller == from && r.native.request == reqID && r.native.cancel != nil {
		r.native.cancel()
	}
}
