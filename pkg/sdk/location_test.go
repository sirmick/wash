package sdk

import (
	"context"
	"github.com/sirmick/wash/pkg/wire"
	"testing"
	"time"
)

func TestNativeHandlerAttestationAndRefusal(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	called := 0
	HandleNativeLocation(b, func(req wire.NativeLocation) error { called++; return Err{Code: "owned", Msg: "owned editor"} })
	data := map[string]any{"kind": "native.location", "token": "t", "path": "/a"}
	b.dispatch(b.conn, 1, data, nil)
	b.dispatch(b.conn, 1, data, &wire.Sender{AppID: "com.wash.ai"})
	b.dispatch(b.conn, 1, data, &wire.Sender{AppID: "com.wash.router", InstanceID: "fake"})
	if called != 0 {
		t.Fatal("accepted unattested navigation")
	}
	b.dispatch(b.conn, 1, data, &wire.Sender{AppID: "com.wash.router"})
	evt := readEvt(t, tr).(wire.EvtAppMsg)
	m := decodeAppMsgData(t, evt.Data)
	if called != 1 || evt.To.AppID != "com.wash.router" || m["kind"] != "native.location_ack" || m["token"] != "t" || m["code"] != "owned" {
		t.Fatal(evt, m, called)
	}
}
func TestNativeCallCorrelationAndCancellation(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	b.conn.session.NativeContext = "router-context"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := OpenLocation(ctx, b, wire.OpenLocationRequest{Root: "/tmp", Path: "/tmp/f"})
		done <- err
	}()
	evt := readEvt(t, tr).(wire.EvtAppMsg)
	m := decodeAppMsgData(t, evt.Data)
	reqID := m["req_id"].(string)
	forged := map[string]any{"kind": "open.location_ok", "req_id": reqID, "state": "opened"}
	b.dispatch(b.conn, 1, forged, &wire.Sender{AppID: "com.wash.edit"})
	select {
	case <-done:
		t.Fatal("accepted forged reply")
	default:
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation blocked")
	}
	evt = readEvt(t, tr).(wire.EvtAppMsg)
	m = decodeAppMsgData(t, evt.Data)
	if m["kind"] != "open.location_cancel" || m["req_id"] != reqID {
		t.Fatal(m)
	}
	b.pending.mu.Lock()
	n := len(b.pending.waiters)
	b.pending.mu.Unlock()
	if n != 0 {
		t.Fatal("waiter leaked")
	}
}
func TestNativeRawPathRefused(t *testing.T) {
	_, err := OpenLocation(context.Background(), nil, wire.OpenLocationRequest{Path: "/tmp/\xff"})
	if e, ok := err.(Err); !ok || e.Code != "unsupported" {
		t.Fatal(err)
	}
}
