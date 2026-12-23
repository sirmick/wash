// Package sourcegraph is the window adapter; sourcegraphd owns all source authority.
package sourcegraph

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/version"
	"github.com/sirmick/wash/pkg/apps/registry"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

//go:embed all:assets
var assets embed.FS
var def *sdk.AppDef

const serviceID = "com.wash.sourcegraphd"

func init() {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(err)
	}
	def = &sdk.AppDef{Manifest: sdk.Manifest{ID: "com.wash.sourcegraph", Name: "Source graph", Version: version.Version, ProtocolVersion: sdk.ProtocolVersion, Element: "wash-app-sourcegraph", Surface: sdk.SurfaceWindow, Icon: "network", Instancing: sdk.InstancingMulti, Window: &sdk.WindowHints{DefaultWidth: 1120, DefaultHeight: 740}}, Assets: sub, OnReady: ready}
	registry.Register(&registry.App{Name: "wash-sourcegraph", Manifest: def.Manifest, Assets: sub, Run: func(ctx context.Context) error { return sdk.Run(ctx, def) }})
}
func Def() *sdk.AppDef { return def }

type pending struct {
	id, kind string
	timer    *time.Timer
}
type bridge struct {
	mu      sync.Mutex
	conn    *sdk.Conn
	owner   string
	seq     uint64
	pending map[string]pending
}

func ready(c *sdk.Conn, instance string, _ uint32) {
	b := &bridge{conn: c, owner: instance, pending: map[string]pending{}}
	// Raw callbacks intentionally attest sender BEFORE any request correlation.
	def.OnAppMsg = func(_ *sdk.Conn, _ uint32, data any) { b.front(data) }
	def.OnAppMsgFrom = func(_ *sdk.Conn, _ uint32, data any, from wire.Sender) { b.back(data, from) }
	bus := sdk.NewBus(c)
	sdk.HandlePersist(bus)
}
func decode(data any, out any) bool {
	raw, e := json.Marshal(data)
	return e == nil && json.Unmarshal(raw, out) == nil
}
func failure(id, code, msg string) sourceproto.SDKResponse {
	return sourceproto.SDKResponse{Kind: "source_error", ID: id, Error: &sourceproto.APIError{Code: code, Message: msg}}
}
func (b *bridge) front(data any) {
	var req sourceproto.SDKRequest
	if !decode(data, &req) {
		return
	}
	if req.Kind == "source_window_ready" {
		_ = b.conn.SendAppMsg(map[string]any{"kind": "source_launch", "root": b.conn.LaunchOpenPath()})
		return
	}
	original := req.Kind
	switch req.Kind {
	case "source_select_root":
		var arg struct {
			Root string `json:"root"`
		}
		if json.Unmarshal(req.Arguments, &arg) != nil || !filepath.IsAbs(arg.Root) {
			_ = b.conn.SendAppMsg(failure(req.ID, "invalid_argument", "Select an absolute source folder"))
			return
		}
		req = sourceproto.SDKRequest{Kind: "source_binding_provision", ID: req.ID, Provision: &sourceproto.ProvisionRequest{Root: filepath.Clean(arg.Root), OwnerSession: ""}}
	case "source_call", "source_job_get", "source_job_cancel", "source_subscribe", "source_unsubscribe", "source_binding_get":
		// Browser cannot send policy, owner session or provisioning credentials.
		req.Provision = nil
	default:
		_ = b.conn.SendAppMsg(failure(req.ID, "unsupported", "Unsupported window control"))
		return
	}
	b.mu.Lock()
	if len(b.pending) >= 64 {
		b.mu.Unlock()
		_ = b.conn.SendAppMsg(failure(req.ID, "busy", "Too many pending window requests"))
		return
	}
	b.seq++
	key := b.owner + "-" + strconv.FormatUint(b.seq, 10)
	id := req.ID
	req.ID = key
	timer := time.AfterFunc(12*time.Second, func() {
		b.mu.Lock()
		_, ok := b.pending[key]
		delete(b.pending, key)
		b.mu.Unlock()
		if ok {
			_ = b.conn.SendAppMsg(failure(id, "host_unavailable", "Source service response unavailable; action outcome may be unknown. No request was replayed"))
		}
	})
	b.pending[key] = pending{id: id, kind: original, timer: timer}
	b.mu.Unlock()
	if err := b.conn.SendAppMsgTo(wire.Recipient{AppID: serviceID}, req); err != nil {
		b.mu.Lock()
		delete(b.pending, key)
		b.mu.Unlock()
		timer.Stop()
		_ = b.conn.SendAppMsg(failure(id, "host_unavailable", "Cannot reach Source service"))
	}
}

// publicReply removes private provisioning fields before reaching the browser.
func publicReply(r sourceproto.SDKResponse) sourceproto.SDKResponse {
	r.Credentials = nil
	if r.Binding != nil {
		v := *r.Binding
		v.Index = ""
		v.NativeContext = ""
		r.Binding = &v
	}
	return r
}
func (b *bridge) back(data any, from wire.Sender) {
	if from.AppID != serviceID {
		return
	}
	var r sourceproto.SDKResponse
	if !decode(data, &r) {
		return
	}
	if r.Kind == "source_job" {
		_ = b.conn.SendAppMsg(publicReply(r))
		return
	}
	b.mu.Lock()
	p, ok := b.pending[r.ID]
	if ok {
		delete(b.pending, r.ID)
	}
	b.mu.Unlock()
	if !ok {
		return
	}
	p.timer.Stop()
	r.ID = p.id
	r.Kind = p.kind + "_ok"
	if (p.kind == "source_binding_get" && r.Error == nil || r.APIVersion != "") && (r.APIVersion != sourceproto.APIVersion || r.SchemaHash != sourceproto.SchemaHash) {
		r = failure(p.id, "unsupported", "Source service protocol mismatch")
	}
	_ = b.conn.SendAppMsg(publicReply(r))
}
