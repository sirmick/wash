package imageview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// A native target can be accepted before a frontend mounts. Its initial
// stateless scan must recover that target even if the first scan_ok was lost.
func TestNativeImageBeforeFrontendMount(t *testing.T) {
	root := t.TempDir()
	defaultFolder := filepath.Join(root, "default")
	targetFolder := filepath.Join(root, "target")
	for _, dir := range []string{defaultFolder, targetFolder} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WASH_IMAGEVIEW_DIR", defaultFolder)
	first := filepath.Join(targetFolder, "a.png")
	second := filepath.Join(targetFolder, "b.png")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("scan fixture; decoding is tested in browser QA"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pp := wiretest.NewPipePair()
	defer pp.Close()
	ready := make(chan *sdk.Conn, 1)
	errs := make(chan error, 1)
	go func() {
		conn, err := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: sdk.Manifest{ID: "com.wash.imageview"}, OnReady: onReady})
		if err != nil {
			errs <- err
			return
		}
		ready <- conn
	}()
	if _, err := pp.EndB().ReadFrame(); err != nil {
		t.Fatal(err)
	}
	ack, _ := wire.EncodeCtrl(wire.NewIdentityAck("image", 1))
	if err := pp.EndB().WriteFrame(wire.Frame{Channel: 0, Flags: wire.FlagEnd, Payload: ack}); err != nil {
		t.Fatal(err)
	}
	var conn *sdk.Conn
	select {
	case conn = <-ready:
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("connect timeout")
	}
	defer conn.Close()
	runDone := make(chan struct{})
	go func() { defer close(runDone); _ = conn.Run(context.Background()) }()
	defer func() { _ = conn.Close(); <-runDone }()
	frames := make(chan wire.Frame, 32)
	go func() {
		defer close(frames)
		for {
			f, err := pp.EndB().ReadFrame()
			if err != nil {
				return
			}
			frames <- f
		}
	}()
	send := func(data map[string]any, from wire.Sender) {
		t.Helper()
		raw, err := wire.EncodeEvt(wire.NewEvtAppMsgFrom(1, data, from))
		if err != nil {
			t.Fatal(err)
		}
		if err := pp.EndB().WriteFrame(wire.Frame{Channel: 1, Flags: wire.FlagEnd, Payload: raw}); err != nil {
			t.Fatal(err)
		}
	}
	next := func(kind string) map[string]json.RawMessage {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatal("connection closed")
				}
				evt, err := wire.DecodeEvt(f.Payload)
				if err != nil {
					continue
				}
				msg, ok := evt.(wire.EvtAppMsg)
				if !ok {
					continue
				}
				var m map[string]json.RawMessage
				if err := json.Unmarshal(msg.Data, &m); err != nil {
					t.Fatal(err)
				}
				var got string
				_ = json.Unmarshal(m["kind"], &got)
				if got == kind {
					return m
				}
			case <-timer.C:
				t.Fatalf("waiting for %s", kind)
			}
		}
	}
	assertScan := func(m map[string]json.RawMessage, path string) {
		t.Helper()
		var got string
		_ = json.Unmarshal(m["open"], &got)
		if got != path {
			t.Fatalf("selected %q; want %q", got, path)
		}
		var images []imageItem
		if err := json.Unmarshal(m["images"], &images); err != nil {
			t.Fatal(err)
		}
		if len(images) != 2 || images[0].Path != first || images[1].Path != second {
			t.Fatalf("wrong images: %+v", images)
		}
	}
	for _, path := range []string{second, first} {
		send(map[string]any{"kind": "native.location", "token": "native", "path": path}, wire.Sender{AppID: "com.wash.router"})
		assertScan(next("scan_ok"), path) // Deliberately discarded before mount.
		accepted := next("native.location_ack")
		var code string
		_ = json.Unmarshal(accepted["code"], &code)
		if code != "" {
			t.Fatalf("native refusal: %s", code)
		}
		for i := 0; i < 2; i++ { // First mount and stateless reconnect.
			send(map[string]any{"kind": "scan"}, wire.Sender{})
			assertScan(next("scan_ok"), path)
		}
		// A refused target must not replace the retained accepted image.
		send(map[string]any{"kind": "native.location", "token": "missing", "path": filepath.Join(root, "missing.png")}, wire.Sender{AppID: "com.wash.router"})
		refused := next("native.location_ack")
		_ = json.Unmarshal(refused["code"], &code)
		if code == "" {
			t.Fatal("missing target accepted")
		}
		send(map[string]any{"kind": "scan"}, wire.Sender{})
		assertScan(next("scan_ok"), path)
	}
	// An explicit picker/saved-state request still chooses its own directory.
	send(map[string]any{"kind": "scan", "dir": defaultFolder}, wire.Sender{})
	m := next("scan_ok")
	var got string
	_ = json.Unmarshal(m["dir"], &got)
	if got != defaultFolder {
		t.Fatalf("explicit folder ignored: %s", got)
	}
	send(map[string]any{"kind": "scan", "dir": second}, wire.Sender{})
	assertScan(next("scan_ok"), second)
}
