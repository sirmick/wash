package sourcegraphd

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"path/filepath"
	"testing"
	"time"
)

func nativeFixture(t *testing.T) (sourceproto.Binding, sourceproto.Location) {
	t.Helper()
	root := t.TempDir()
	raw, _ := json.Marshal(map[string]string{"absolute_path": root, "host": "local", "id": "unchanged-root-id"})
	return sourceproto.Binding{Root: root, NativeContext: "router-context"}, sourceproto.Location{Root: raw, Path: json.RawMessage(`"README"`), Content: "hash", IndexedText: true, Range: json.RawMessage(`{"start":{"byte":4,"line":0,"column":4},"end":{"byte":8,"line":0,"column":8}}`)}
}
func TestNativeRequestBindingAndLosslessLocation(t *testing.T) {
	b, l := nativeFixture(t)
	original, _ := json.Marshal(l)
	req, err := nativeRequest(b, l, "router-context")
	if err != nil {
		t.Fatal(err)
	}
	if req.Path != filepath.Join(b.Root, "README") || req.ByteOffset == nil || *req.ByteOffset != 4 || !req.IndexedText || req.TargetKind != "regular" {
		t.Fatal(req)
	}
	after, _ := json.Marshal(l)
	if string(original) != string(after) {
		t.Fatal("indexed location changed")
	}
	for _, tc := range []struct {
		name   string
		change func(*sourceproto.Binding, *sourceproto.Location)
		code   string
	}{
		{"readonly", func(b *sourceproto.Binding, l *sourceproto.Location) { b.ReadOnly = true }, "unsupported"},
		{"wrong context", func(b *sourceproto.Binding, l *sourceproto.Location) { b.NativeContext = "another-router" }, "host_unavailable"},
		{"wrong root", func(b *sourceproto.Binding, l *sourceproto.Location) {
			l.Root = json.RawMessage(`{"absolute_path":"/elsewhere"}`)
		}, "invalid_argument"},
		{"historical", func(b *sourceproto.Binding, l *sourceproto.Location) { l.GitObject = "old-blob" }, "unsupported"},
		{"raw bytes", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`{"base64":"/w=="}`) }, "unsupported"},
		{"empty", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`""`) }, "invalid_argument"},
		{"absolute", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`"/etc/passwd"`) }, "invalid_argument"},
		{"traversal", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`"../escape"`) }, "invalid_argument"},
		{"alias", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`"a/./b"`) }, "invalid_argument"},
		{"root as file", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Path = json.RawMessage(`"."`) }, "invalid_argument"},
		{"position without hash", func(b *sourceproto.Binding, l *sourceproto.Location) { l.Content = "" }, "unsupported"},
		{"bad range", func(b *sourceproto.Binding, l *sourceproto.Location) {
			l.Range = json.RawMessage(`{"start":{"byte":-1},"end":{"byte":2}}`)
		}, "invalid_argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyB, copyL := b, l
			tc.change(&copyB, &copyL)
			_, err := nativeRequest(copyB, copyL, "router-context")
			if err == nil || err.Code != tc.code {
				t.Fatal(err)
			}
		})
	}
	l.Kind = "directory"
	l.Path = json.RawMessage(`"."`)
	l.Range = nil
	l.Content = ""
	req, err = nativeRequest(b, l, "router-context")
	if err != nil || req.Path != b.Root || req.ByteOffset != nil {
		t.Fatal(req, err)
	}
	l.Kind = "regular"
	l.Path = json.RawMessage(`"space and\nnewline"`)
	req, err = nativeRequest(b, l, "router-context")
	if err != nil || req.Path != filepath.Join(b.Root, "space and\nnewline") {
		t.Fatal(req, err)
	}
}
func TestNativeNoConnectionAndErrorMapping(t *testing.T) {
	b, l := nativeFixture(t)
	_, err := OpenNative(context.Background(), nil, b, l)
	if err == nil || err.Code != "host_unavailable" {
		t.Fatal(err)
	}
	b.ReadOnly = true
	_, err = OpenNative(context.Background(), nil, b, l)
	if err == nil || err.Code != "unsupported" {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		err   error
		code  string
		retry bool
	}{{sdk.Err{Code: "busy", Msg: "busy"}, "busy", true}, {sdk.Err{Code: "unsupported"}, "unsupported", false}, {context.Canceled, "canceled", false}, {context.DeadlineExceeded, "host_unavailable", false}} {
		got := nativeCallError(tc.err)
		if got.Code != tc.code || got.Retryable != tc.retry {
			t.Fatal(got)
		}
	}
}
func TestNativePathTaggedBytes(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"base64":null}`, `{"base64":"/w==","extra":1}`, `{"base64":"/w==\n"}`} {
		if _, err := nativePath(json.RawMessage(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	path, err := nativePath(json.RawMessage(`{"base64":"/w=="}`))
	if err != nil || path != "\xff" {
		t.Fatal(path, err)
	}
}

func TestOpenNativeSDKRoundTrip(t *testing.T) {
	for _, state := range []string{"opened", "opened_stale", "missing_target", "disconnect"} {
		t.Run(state, func(t *testing.T) {
			binding, location := nativeFixture(t)
			pp := wiretest.NewPipePair()
			defer pp.Close()
			connected := make(chan *sdk.Conn, 1)
			connectErr := make(chan error, 1)
			go func() {
				conn, err := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: sdk.Manifest{ID: "com.wash.sourcegraphd"}})
				if err != nil {
					connectErr <- err
					return
				}
				connected <- conn
			}()
			if _, err := pp.EndB().ReadFrame(); err != nil {
				t.Fatal(err)
			}
			ack := wire.NewIdentityAck("source-service", 0)
			ack.Session = &wire.Session{NativeContext: "router-context"}
			data, _ := wire.EncodeCtrl(ack)
			if err := pp.EndB().WriteFrame(wire.Frame{Channel: 0, Flags: wire.FlagEnd, Payload: data}); err != nil {
				t.Fatal(err)
			}
			var conn *sdk.Conn
			select {
			case conn = <-connected:
			case err := <-connectErr:
				t.Fatal(err)
			case <-time.After(time.Second):
				t.Fatal("SDK handshake timed out")
			}
			defer conn.Close()
			bus := sdk.NewBus(conn)
			go conn.Run(context.Background())
			type answer struct {
				state string
				err   *sourceproto.APIError
			}
			done := make(chan answer, 1)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			go func() { s, e := OpenNative(ctx, bus, binding, location); done <- answer{s, e} }()
			frame, err := pp.EndB().ReadFrame()
			if err != nil {
				t.Fatal(err)
			}
			event, err := wire.DecodeEvt(frame.Payload)
			if err != nil {
				t.Fatal(err)
			}
			msg := event.(wire.EvtAppMsg)
			if msg.To == nil || msg.To.AppID != "com.wash.router" {
				t.Fatal(msg)
			}
			var req map[string]any
			json.Unmarshal(msg.Data, &req)
			if req["kind"] != "open.location" || req["native_context"] != "router-context" || req["byte_offset"] != float64(4) {
				t.Fatal(req)
			}
			if state == "disconnect" {
				conn.Close()
			} else {
				reply := map[string]any{"kind": "open.location_ok", "req_id": req["req_id"], "state": state, "instance_id": "edit"}
				if state == "missing_target" {
					reply["kind"] = "open.location_err"
					reply["code"] = "missing_target"
					reply["msg"] = "gone"
				}
				data, _ = wire.EncodeEvt(wire.NewEvtAppMsgFrom(0, reply, wire.Sender{AppID: "com.wash.router"}))
				if err := pp.EndB().WriteFrame(wire.Frame{Channel: 1, Flags: wire.FlagEnd, Payload: data}); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case got := <-done:
				if state == "disconnect" {
					if got.err == nil || got.err.Code != "host_unavailable" {
						t.Fatal(got)
					}
				} else if got.err != nil || got.state != state {
					t.Fatal(got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("native SDK callback stranded")
			}
		})
	}
}
