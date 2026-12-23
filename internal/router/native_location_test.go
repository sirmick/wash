package router

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/wire"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestNativePosition(t *testing.T) {
	for _, tc := range []struct {
		s         string
		off       int64
		line, col int
		bad       bool
	}{
		{"a\nb", 2, 2, 1, false}, {"a\r\nb", 3, 2, 1, false}, {"😀b", 4, 1, 3, false}, {"é", 1, 0, 0, true}, {"\xff", 0, 0, 0, true}, {"a\r\nb", 2, 0, 0, true}, {"", 0, 1, 1, false}, {"a", 2, 0, 0, true},
	} {
		line, col, err := nativePosition([]byte(tc.s), tc.off)
		if (err != nil) != tc.bad || line != tc.line || col != tc.col {
			t.Errorf("%q offset %d: %d:%d %v", tc.s, tc.off, line, col, err)
		}
	}
}
func TestPrepareNative(t *testing.T) {
	root := t.TempDir()

	path := filepath.Join(root, "source")
	data := []byte("😀\r\ntext")
	os.WriteFile(path, data, 0600)
	offset := int64(6)
	req := wire.OpenLocationRequest{Root: root, Path: path, TargetKind: "regular", IndexedText: true, ContentHash: fmt.Sprintf("%x", sha256.Sum256(data)), ByteOffset: &offset}
	loc, res, code, _ := prepareNative(req)
	if code != "" || res.State != "opened" || loc.Line != 2 || loc.Col != 1 {
		t.Fatalf("%+v %+v %s", loc, res, code)
	}
	os.WriteFile(path, []byte("changed"), 0600)
	loc, res, code, _ = prepareNative(req)
	if code != "" || res.State != "opened_stale" || loc.Line != 0 {
		t.Fatal(loc, res, code)
	}
	for _, tc := range []struct {
		name   string
		change func(*wire.OpenLocationRequest)
		code   string
	}{

		{"missing", func(r *wire.OpenLocationRequest) { r.Path = filepath.Join(root, "missing") }, "missing_target"},
		{"raw bytes", func(r *wire.OpenLocationRequest) { r.Path = filepath.Join(root, "\xff") }, "unsupported"},
		{"outside", func(r *wire.OpenLocationRequest) { r.Path = filepath.Dir(root) }, "invalid_argument"},
		{"directory root", func(r *wire.OpenLocationRequest) { r.Path = root; r.TargetKind = "directory" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := req
			tc.change(&r)
			_, _, code, _ := prepareNative(r)
			if code != tc.code {
				t.Fatalf("%s want %s", code, tc.code)
			}
		})
	}
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "f"), nil, 0600)
	os.Symlink(outside, filepath.Join(root, "escape"))
	req.Path = filepath.Join(root, "escape", "f")
	_, _, code, _ = prepareNative(req)
	if code != "unsupported" {
		t.Fatal(code)
	}
}

// The transport test asserts ACK correlation and caller/target attestation;
// it deliberately does not claim browser rendering.
func TestNativeAcknowledgedReuse(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "README")
	os.WriteFile(path, []byte("text"), 0600)

	reg := NewRegistry()
	manifest := aboutManifest()
	manifest.ID = "com.wash.edit"
	reg.RegisterEntry(&Entry{Manifest: manifest, Path: "/unused/edit"})
	r := NewRouter(Config{}, reg, nil)
	r.headShell = &ShellSession{}
	callerPipe := wiretest.NewPipePair()
	defer callerPipe.Close()
	targetPipe := wiretest.NewPipePair()
	defer targetPipe.Close()
	source := aboutManifest()
	source.ID = "com.wash.sourcegraphd"
	source.Capabilities = []string{CapOpen}
	caller := &AppInstance{AppID: source.ID, InstanceID: "source", Manifest: source, Transport: callerPipe.EndA(), router: r}
	target := &AppInstance{AppID: manifest.ID, InstanceID: "edit", Manifest: manifest, Transport: targetPipe.EndA(), router: r}
	r.apps[target.InstanceID] = target
	r.native.destinations = map[string]*AppInstance{caller.InstanceID + "\x00" + root + "\x00" + target.AppID: target}
	req := wire.OpenLocationRequest{Root: root, Path: path, TargetKind: "regular", IndexedText: true}
	for i := 0; i < 2; i++ {
		raw, _ := json.Marshal(req)
		if err := r.nativeOpen(caller, withNativeContext(raw, r.nativeContext), "ui-id", "sdk-id"); err != nil {
			t.Fatal(err)
		}
		frame, err := targetPipe.EndB().ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		evt, err := wire.DecodeEvt(frame.Payload)
		if err != nil {
			t.Fatal(err)
		}
		msg := evt.(wire.EvtAppMsg)
		if msg.From == nil || msg.From.AppID != RouterPeerAppID {
			t.Fatal("missing router attestation")
		}
		var loc wire.NativeLocation
		json.Unmarshal(msg.Data, &loc)
		ack, _ := json.Marshal(nativeAck{Token: loc.Token})
		r.nativeAccept(caller, ack)
		r.native.mu.Lock()
		w := r.native.pending[loc.Token]
		r.native.mu.Unlock()
		if len(w.ch) != 0 {
			t.Fatal("accepted wrong target")
		}
		r.nativeAccept(target, ack)
		frame, err = callerPipe.EndB().ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		evt, _ = wire.DecodeEvt(frame.Payload)
		msg = evt.(wire.EvtAppMsg)
		var reply map[string]any
		json.Unmarshal(msg.Data, &reply)
		if reply["kind"] != "open.location_ok" || reply["id"] != "ui-id" || reply["req_id"] != "sdk-id" || reply["instance_id"] != "edit" {
			t.Fatal(reply)
		}
		// Wait for the response goroutine's deferred admission release.
		deadline := time.Now().Add(time.Second)
		for {
			r.native.mu.Lock()
			busy := r.native.busy
			r.native.mu.Unlock()
			if !busy {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("admission leak")
			}
			runtime.Gosched()
		}
	}
	r.nativeGone(target)
	if len(r.native.destinations) != 0 {
		t.Fatal("closed handle retained")
	}
}

func TestNativeNoHandlerAndCapability(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "unknown.bin")
	os.WriteFile(path, []byte{0}, 0600)

	for _, capable := range []bool{false, true} {
		r := NewRouter(Config{}, NewRegistry(), nil)
		pp := wiretest.NewPipePair()
		defer pp.Close()
		m := aboutManifest()
		m.ID = "com.wash.sourcegraphd"
		if capable {
			m.Capabilities = []string{CapOpen}
		}
		caller := &AppInstance{AppID: m.ID, InstanceID: "s", Manifest: m, Transport: pp.EndA(), router: r}
		raw, _ := json.Marshal(wire.OpenLocationRequest{Root: root, Path: path, TargetKind: "regular"})
		r.nativeOpen(caller, withNativeContext(raw, r.nativeContext), "id", "req")
		frame, _ := pp.EndB().ReadFrame()
		evt, _ := wire.DecodeEvt(frame.Payload)
		var reply map[string]any
		json.Unmarshal(evt.(wire.EvtAppMsg).Data, &reply)
		if reply["kind"] != "open.location_err" || reply["code"] != "unsupported" || reply["req_id"] != "req" {
			t.Fatal(reply)
		}
	}
}

func TestNativeSpawnRefusalTimeoutDisconnect(t *testing.T) {
	for _, scenario := range []string{"spawn", "owned", "timeout", "disconnect", "cancel", "doubleclick"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()

			reg := NewRegistry()
			m := aboutManifest()
			m.ID = "com.wash.fm"
			reg.RegisterEntry(&Entry{Manifest: m, Path: "/unused/fm"})
			r := NewRouter(Config{}, reg, nil)
			r.headShell = &ShellSession{}
			r.native.timeout = 100 * time.Millisecond
			pp := wiretest.NewPipePair()
			defer pp.Close()
			source := aboutManifest()
			source.ID = "com.wash.sourcegraphd"
			source.Capabilities = []string{CapOpen}
			caller := &AppInstance{AppID: source.ID, InstanceID: "s", Manifest: source, Transport: pp.EndA(), router: r}
			targetPipe := wiretest.NewPipePair()
			defer targetPipe.Close()
			target := &AppInstance{AppID: m.ID, InstanceID: "fm", Manifest: m, Transport: targetPipe.EndA(), router: r}
			spawns := 0
			r.native.spawn = func(context.Context, *Entry) (*AppInstance, error) { spawns++; return target, nil }
			raw, _ := json.Marshal(wire.OpenLocationRequest{Root: root, Path: root, TargetKind: "directory"})
			r.nativeOpen(caller, withNativeContext(raw, r.nativeContext), "id", "req")
			frame, _ := targetPipe.EndB().ReadFrame()
			evt, _ := wire.DecodeEvt(frame.Payload)
			var loc wire.NativeLocation
			json.Unmarshal(evt.(wire.EvtAppMsg).Data, &loc)
			if scenario == "doubleclick" {
				r.nativeOpen(caller, withNativeContext(raw, r.nativeContext), "id2", "req2")
				frame, _ = pp.EndB().ReadFrame()
				evt, _ = wire.DecodeEvt(frame.Payload)
				var busy map[string]any
				json.Unmarshal(evt.(wire.EvtAppMsg).Data, &busy)
				if busy["code"] != "busy" || busy["req_id"] != "req2" {
					t.Fatal(busy)
				}
			}
			switch scenario {
			case "timeout":
			case "disconnect":
				r.nativeGone(target)
			case "cancel":
				r.nativeCancel(caller, "req")
			case "owned":
				ack, _ := json.Marshal(nativeAck{Token: loc.Token, Code: "owned"})
				r.nativeAccept(target, ack)
				frame, _ = targetPipe.EndB().ReadFrame()
				evt, _ = wire.DecodeEvt(frame.Payload)
				json.Unmarshal(evt.(wire.EvtAppMsg).Data, &loc)
				fallthrough
			default:
				ack, _ := json.Marshal(nativeAck{Token: loc.Token})
				r.nativeAccept(target, ack)
			}
			frame, _ = pp.EndB().ReadFrame()
			evt, _ = wire.DecodeEvt(frame.Payload)
			var result map[string]any
			json.Unmarshal(evt.(wire.EvtAppMsg).Data, &result)
			bad := scenario == "timeout" || scenario == "disconnect" || scenario == "cancel"
			if (result["kind"] == "open.location_err") != bad {
				t.Fatal(result)
			}
			if scenario == "owned" && spawns != 2 {
				t.Fatalf("owner adoption did not spawn replacement: %d", spawns)
			}
			r.native.mu.Lock()
			n := len(r.native.pending)
			r.native.mu.Unlock()
			if n != 0 {
				t.Fatal("dangling waiter")
			}
		})
	}
}

func withNativeContext(raw []byte, ctx string) []byte {
	var m map[string]any
	json.Unmarshal(raw, &m)
	m["native_context"] = ctx
	out, _ := json.Marshal(m)
	return out
}
func TestNativeContextRouterLifetime(t *testing.T) {
	a := NewRouter(Config{}, NewRegistry(), nil)
	b := NewRouter(Config{}, NewRegistry(), nil)
	if a.handshakeSession().NativeContext == "" || a.handshakeSession().NativeContext == b.handshakeSession().NativeContext {
		t.Fatal("router contexts not distinct")
	}
	pp := wiretest.NewPipePair()
	defer pp.Close()
	m := aboutManifest()
	m.ID = "com.wash.sourcegraphd"
	m.Capabilities = []string{CapOpen}
	caller := &AppInstance{AppID: m.ID, Manifest: m, Transport: pp.EndA(), router: b}
	b.nativeOpen(caller, withNativeContext([]byte(`{}`), a.nativeContext), "id", "req")
	f, _ := pp.EndB().ReadFrame()
	evt, _ := wire.DecodeEvt(f.Payload)
	var reply map[string]any
	json.Unmarshal(evt.(wire.EvtAppMsg).Data, &reply)
	if reply["code"] != "host_unavailable" {
		t.Fatal(reply)
	}
}

func TestNativeDisconnectedDisplay(t *testing.T) {
	root := t.TempDir()
	reg := NewRegistry()
	m := aboutManifest()
	m.ID = "com.wash.fm"
	reg.RegisterEntry(&Entry{Manifest: m, Path: "/unused/fm"})
	r := NewRouter(Config{}, reg, nil)
	pp := wiretest.NewPipePair()
	defer pp.Close()
	source := aboutManifest()
	source.ID = "com.wash.sourcegraphd"
	source.Capabilities = []string{CapOpen}
	caller := &AppInstance{AppID: source.ID, Manifest: source, Transport: pp.EndA(), router: r}
	spawned := false
	r.native.spawn = func(context.Context, *Entry) (*AppInstance, error) {
		spawned = true
		return nil, fmt.Errorf("unexpected spawn")
	}
	raw, _ := json.Marshal(wire.OpenLocationRequest{Root: root, Path: root, NativeContext: r.nativeContext, TargetKind: "directory"})
	r.nativeOpen(caller, raw, "id", "req")
	frame, _ := pp.EndB().ReadFrame()
	evt, _ := wire.DecodeEvt(frame.Payload)
	var reply map[string]any
	json.Unmarshal(evt.(wire.EvtAppMsg).Data, &reply)
	if reply["code"] != "host_unavailable" || spawned {
		t.Fatal(reply, spawned)
	}
}
