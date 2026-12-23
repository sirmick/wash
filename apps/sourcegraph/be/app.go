// Package sourcegraph is the window adapter; sourcegraphd owns all source authority.
package sourcegraph

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"path/filepath"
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

type bridge struct {
	conn     *sdk.Conn
	bus      *sdk.Bus
	admitted chan struct{}
}

func ready(c *sdk.Conn, _ string, _ uint32) {
	b := &bridge{conn: c, bus: sdk.NewBus(c), admitted: make(chan struct{}, 64)}
	b.register()
	sdk.HandlePersist(b.bus)
	sdk.EnableFilePicker(c)
}

func (b *bridge) register() {
	for _, kind := range []string{"source_window_ready", "source_select_root", "source_call", "source_job_get", "source_job_cancel", "source_subscribe", "source_unsubscribe", "source_binding_get"} {
		sdk.HandleRawVoid(b.bus, kind, func(_ *sdk.Conn, id string, raw json.RawMessage) error {
			// A raw handler must return before RawCall waits for bus dispatch.
			select {
			case b.admitted <- struct{}{}:
				go func() { defer func() { <-b.admitted }(); b.front(id, raw) }()
			default:
				b.emit(failure(id, "busy", "Too many pending window requests"))
			}
			return nil
		})
	}
	sdk.HandleFromRawVoid(b.bus, "source_job", func(_ *sdk.Conn, _ string, raw json.RawMessage, from wire.Sender) error {
		if from.AppID != serviceID || from.InstanceID == "" {
			return nil
		}
		response, err := decodeResponse(raw)
		if err != nil {
			return err
		}
		b.emit(publicReply(response))
		return nil
	})
}
func failure(id, code, msg string) sourceproto.SDKResponse {
	return sourceproto.SDKResponse{Kind: "source_error", ID: id, Error: &sourceproto.APIError{Code: code, Message: msg}}
}
func (b *bridge) emit(response sourceproto.SDKResponse) {
	raw, err := json.Marshal(response)
	if err == nil {
		err = b.bus.EmitRaw(response.Kind, raw)
	}
	if err != nil {
		fallback, _ := json.Marshal(failure(response.ID, "io_failure", "Source response could not be delivered within the SDK transport limits; no action was replayed"))
		_ = b.bus.EmitRaw("source_error", fallback)
	}
}
func (b *bridge) front(id string, raw json.RawMessage) {
	var req sourceproto.SDKRequest
	if err := decodeWindowRequest(raw, &req); err != nil {
		b.emit(failure(id, "invalid_argument", err.Error()))
		return
	}
	if req.Kind == "source_window_ready" {
		response, _ := json.Marshal(struct {
			Kind string `json:"kind"`
			Root string `json:"root"`
		}{"source_launch", b.conn.LaunchOpenPath()})
		_ = b.bus.EmitRaw("source_launch", response)
		return
	}
	original := req.Kind
	switch req.Kind {
	case "source_select_root":
		var arg struct {
			Root string `json:"root"`
		}
		if err := decodeWindowRequest(req.Arguments, &arg); err != nil || !filepath.IsAbs(arg.Root) {
			b.emit(failure(id, "invalid_argument", "Select an absolute source folder"))
			return
		}
		req = sourceproto.SDKRequest{Kind: "source_binding_provision", ID: id, Provision: &sourceproto.ProvisionRequest{Root: filepath.Clean(arg.Root)}}
	case "source_call", "source_job_get", "source_job_cancel", "source_subscribe", "source_unsubscribe", "source_binding_get":
		if req.Provision != nil {
			b.emit(failure(id, "unsupported", "Browser provisioning policy is forbidden"))
			return
		}
	default:
		b.emit(failure(id, "unsupported", "Unsupported window control"))
		return
	}
	payload, err := json.Marshal(req)
	if err != nil {
		b.emit(failure(id, "invalid_argument", err.Error()))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	reply, err := sdk.RawCall(ctx, b.bus, wire.Recipient{AppID: serviceID}, req.Kind, payload)
	if err != nil {
		b.emit(failure(id, "host_unavailable", "Source service response unavailable; action outcome may be unknown. No request was replayed"))
		return
	}
	response, err := decodeResponse(reply)
	if err != nil {
		b.emit(failure(id, "io_failure", "Malformed Source service response"))
		return
	}
	response.ID = id
	response.Kind = original + "_ok"
	if (original == "source_binding_get" && response.Error == nil || response.APIVersion != "") && (response.APIVersion != sourceproto.APIVersion || response.SchemaHash != sourceproto.SchemaHash) {
		response = failure(id, "unsupported", "Source service protocol mismatch")
	}
	b.emit(publicReply(response))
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
