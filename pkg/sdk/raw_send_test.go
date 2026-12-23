package sdk

import (
	"context"
	"encoding/json"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirmick/wash/pkg/wire"
)

type rawBlockedTransport struct {
	wire.FrameTransport
	started chan struct{}
	active  atomic.Int32
}

func (t *rawBlockedTransport) WriteFrame(f wire.Frame) error {
	t.active.Add(1)
	defer t.active.Add(-1)
	if f.Channel != channelControl {
		select {
		case t.started <- struct{}{}:
		default:
		}
	}
	return t.FrameTransport.WriteFrame(f)
}
func rawBlockedConn(t *testing.T) (*Bus, wire.FrameTransport, *rawBlockedTransport) {
	t.Helper()
	app, peer := net.Pipe()
	tr := &rawBlockedTransport{FrameTransport: wire.NewStreamTransport(app), started: make(chan struct{}, 4)}
	router := wire.NewStreamTransport(peer)
	connected := make(chan *Conn, 1)
	errs := make(chan error, 1)
	go func() {
		c, err := ConnectWith(tr, aboutDef(nil))
		if err != nil {
			errs <- err
			return
		}
		connected <- c
	}()
	readCtrl(t, router)
	writeCtrl(t, router, wire.NewIdentityAck("raw-test", 1))
	var c *Conn
	select {
	case c = <-connected:
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("handshake timed out")
	}
	t.Cleanup(func() { c.Close(); router.Close() })
	b := NewBus(c)
	go c.Run(context.Background())
	return b, router, tr
}
func rawExpectNoWaiters(t *testing.T, b *Bus) {
	t.Helper()
	b.rawPending.mu.Lock()
	n := len(b.rawPending.waiters)
	b.rawPending.mu.Unlock()
	b.mu.RLock()
	m := len(b.rawExpected)
	b.mu.RUnlock()
	if n != 0 || m != 0 {
		t.Fatalf("pending raw state retained: %d/%d", n, m)
	}
}
func TestRawCallCancelBlockedWrite(t *testing.T) {
	b, _, tr := rawBlockedConn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", json.RawMessage(`{"n":9223372036854775807}`))
		done <- err
	}()
	<-tr.started
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled RawCall remains blocked in WriteFrame")
	}
	if tr.active.Load() != 0 {
		t.Fatal("returned with active writer")
	}
	rawExpectNoWaiters(t, b)
	select {
	case <-b.conn.Done():
	default:
		t.Fatal("in-progress canceled write did not abort connection")
	}
}
func TestRawCallDisconnectBlockedWrite(t *testing.T) {
	b, router, tr := rawBlockedConn(t)
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() { _, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", nil); done <- err }()
	<-tr.started
	router.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disconnect succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("disconnected writer retained")
	}
	if tr.active.Load() != 0 {
		t.Fatal("writer still active")
	}
	rawExpectNoWaiters(t, b)
}

func TestRawLongRequestKindNeverEmitsNull(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	kind := strings.Repeat("x", 256)
	rejected := func() (rejected bool) {
		defer func() {
			if recover() != nil {
				rejected = true
			}
		}()
		HandleRaw(b, kind, func(*Conn, string, json.RawMessage) (json.RawMessage, error) { return nil, nil })
		return false
	}()
	if rejected {
		return
	}
	go b.conn.Run(context.Background())
	raw, _ := json.Marshal(map[string]string{"kind": kind, "id": "id"})
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(raw)))
	msg := readEvt(t, tr).(wire.EvtAppMsg)
	if string(msg.Data) == "null" {
		t.Fatal("accepted request kind emitted null reply")
	}
}

func waitRawExpected(t *testing.T, b *Bus, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		b.mu.RLock()
		n := len(b.rawExpected)
		b.mu.RUnlock()
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d pending calls, got %d", want, n)
		}
		runtime.Gosched()
	}
}
func TestRawCallCanceledDuringAdmissionKeepsConnection(t *testing.T) {
	for _, blocker := range []string{"legacy", "raw"} {
		t.Run(blocker, func(t *testing.T) {
			b, router, tr := rawBlockedConn(t)
			firstDone := make(chan error, 1)
			firstCtx, firstCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer firstCancel()
			if blocker == "legacy" {
				go func() { firstDone <- b.conn.SendAppMsg(map[string]string{"kind": "legacy"}) }()
			} else {
				go func() {
					_, err := RawCall(firstCtx, b, wire.Recipient{InstanceID: "target"}, "first", nil)
					firstDone <- err
				}()
			}
			<-tr.started
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			secondDone := make(chan error, 1)
			go func() {
				_, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "second", nil)
				secondDone <- err
			}()
			want := 1
			if blocker == "raw" {
				want++
			}
			waitRawExpected(t, b, want)
			cancel()
			select {
			case err := <-secondDone:
				if err != context.Canceled {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("canceled admission retained waiter")
			}
			select {
			case <-b.conn.Done():
				t.Fatal("queued cancellation closed unrelated writer's connection")
			default:
			}
			if tr.active.Load() != 1 {
				t.Fatalf("queued request reached transport: %d writers", tr.active.Load())
			}
			// Finish the original write and, for RawCall, supply its legitimate reply.
			evt := readEvt(t, router).(wire.EvtAppMsg)
			if blocker == "raw" {
				env, err := parseRawEnvelope(evt.Data)
				if err != nil {
					t.Fatal(err)
				}
				writeEvt(t, router, wire.NewEvtAppMsgFrom(1, map[string]string{"kind": "first_ok", "req_id": env.reqID}, wire.Sender{AppID: "service", InstanceID: "target"}))
			}
			select {
			case err := <-firstDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("original writer did not complete")
			}
			rawExpectNoWaiters(t, b)
			select {
			case <-b.conn.Done():
				t.Fatal("connection closed after successful unrelated send")
			default:
			}
		})
	}
}
func TestRawCallDisconnectDuringAdmission(t *testing.T) {
	b, router, tr := rawBlockedConn(t)
	firstDone := make(chan error, 1)
	go func() { firstDone <- b.conn.SendAppMsg(map[string]string{"kind": "legacy"}) }()
	<-tr.started
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() { _, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "queued", nil); done <- err }()
	waitRawExpected(t, b, 1)
	router.Close()
	for _, ch := range []chan error{firstDone, done} {
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("disconnected write succeeded")
			}
		case <-time.After(time.Second):
			t.Fatal("disconnected admission or writer stranded")
		}
	}
	if tr.active.Load() != 0 {
		t.Fatal("writer retained")
	}
	rawExpectNoWaiters(t, b)
}
func TestRawRequestKindReplyBoundaries(t *testing.T) {
	for _, outcome := range []string{"success", "error", "fallback"} {
		t.Run(outcome, func(t *testing.T) {
			b, tr, cleanup := busTestConn(t)
			defer cleanup()
			kind := strings.Repeat("x", 252)
			HandleRaw(b, kind, func(*Conn, string, json.RawMessage) (json.RawMessage, error) {
				switch outcome {
				case "error":
					return nil, Errf(ErrForbidden, "test")
				case "fallback":
					return json.RawMessage(`{"kind":"wrong"}`), nil
				}
				return nil, nil
			})
			go b.conn.Run(context.Background())
			request, _ := json.Marshal(map[string]string{"kind": kind, "id": "ui"})
			writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(request)))
			msg := readEvt(t, tr).(wire.EvtAppMsg)
			e, err := parseRawEnvelope(msg.Data)
			if err != nil {
				t.Fatal(err)
			}
			suffix := "_ok"
			if outcome != "success" {
				suffix = "_err"
			}
			if e.kind != kind+suffix || e.id != "ui" {
				t.Fatalf("invalid boundary reply: %s", msg.Data)
			}
		})
	}
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	for _, n := range []int{253, 256, 257} {
		kind := strings.Repeat("x", n)
		if _, err := RawCall(context.Background(), b, wire.Recipient{InstanceID: "target"}, kind, nil); err == nil {
			t.Fatalf("RawCall accepted %d byte request kind", n)
		}
		rejected := func() (rejected bool) {
			defer func() {
				if recover() != nil {
					rejected = true
				}
			}()
			HandleRaw(b, kind, func(*Conn, string, json.RawMessage) (json.RawMessage, error) { return nil, nil })
			return false
		}()
		if !rejected {
			t.Fatalf("nonvoid handler accepted %d byte request kind", n)
		}
	}
	rawExpectNoWaiters(t, b)
	// Void handlers and emitted events do not derive a reply kind.
	HandleRawVoid(b, strings.Repeat("v", 256), func(*Conn, string, json.RawMessage) error { return nil })
	if err := b.EmitRaw(strings.Repeat("e", 256), nil); err != nil {
		t.Fatal(err)
	}
	evt := readEvt(t, tr).(wire.EvtAppMsg)
	e, err := parseRawEnvelope(evt.Data)
	if err != nil || len(e.kind) != 256 {
		t.Fatal(e.kind, err)
	}
	if err := b.shipRaw(nil, nil, wire.ClassInteractive); err == nil {
		t.Fatal("nil reply was shippable")
	}
	if err := b.shipRaw(json.RawMessage(`null`), nil, wire.ClassInteractive); err == nil {
		t.Fatal("null reply was shippable")
	}
}

func TestRawCallPreCanceledDoesNotClose(t *testing.T) {
	b, _, tr := rawBlockedConn(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", nil)
	if err != context.Canceled {
		t.Fatal(err)
	}
	if tr.active.Load() != 0 {
		t.Fatal("pre-canceled call started a writer")
	}
	rawExpectNoWaiters(t, b)
	select {
	case <-b.conn.Done():
		t.Fatal("pre-canceled call closed connection")
	default:
	}
}
func TestRawCallDeadlineInterruptsBlockedWrite(t *testing.T) {
	b, _, tr := rawBlockedConn(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", nil); done <- err }()
	<-tr.started
	select {
	case err := <-done:
		if err != context.DeadlineExceeded {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("deadline did not interrupt write")
	}
	if tr.active.Load() != 0 {
		t.Fatal("deadline left active writer")
	}
	rawExpectNoWaiters(t, b)
}
