package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirmick/wash/pkg/wire"
)

var precisePayload = json.RawMessage(`{"arguments":{"n":9007199254740993,"max":9223372036854775807,"items":null,"path":{"base64":"/w=="},"read_only":true,"roleGrant":"reviewer"}}`)

func TestRawSDKRoundTrip(t *testing.T) {
	client, clientRouter, closeClient := busTestConn(t)
	defer closeClient()
	server, serverRouter, closeServer := busTestConn(t)
	defer closeServer()
	HandleFromRaw(server, "source_call", func(c *Conn, id string, raw json.RawMessage, from wire.Sender) (json.RawMessage, error) {
		if from.AppID != "client" || from.InstanceID != "client-instance" {
			return nil, Errf(ErrForbidden, "wrong caller")
		}
		var req struct {
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"result":` + string(req.Arguments) + `}`), nil
	})
	go client.conn.Run(context.Background())
	go server.conn.Run(context.Background())
	done := make(chan rawReply, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		raw, err := RawCall(ctx, client, wire.Recipient{AppID: "source-service"}, "source_call", precisePayload)
		done <- rawReply{raw, err}
	}()
	request := readEvt(t, clientRouter).(wire.EvtAppMsg)
	if request.To == nil || request.To.AppID != "source-service" {
		t.Fatal(request)
	}
	writeEvt(t, serverRouter, wire.NewEvtAppMsgFrom(1, request.Data, wire.Sender{AppID: "client", InstanceID: "client-instance"}))
	reply := readEvt(t, serverRouter).(wire.EvtAppMsg)
	if reply.To == nil || reply.To.InstanceID != "client-instance" {
		t.Fatal(reply)
	}
	writeEvt(t, clientRouter, wire.NewEvtAppMsgFrom(1, reply.Data, wire.Sender{AppID: "source-service", InstanceID: "service-instance"}))
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	var out struct {
		Result struct {
			N        int64             `json:"n"`
			Max      int64             `json:"max"`
			Items    []string          `json:"items"`
			Path     map[string]string `json:"path"`
			ReadOnly bool              `json:"read_only"`
			Role     string            `json:"roleGrant"`
		} `json:"result"`
	}
	if err := json.Unmarshal(got.data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Result.N != 9007199254740993 || out.Result.Max != 9223372036854775807 || out.Result.Items != nil || out.Result.Path["base64"] != "/w==" || !out.Result.ReadOnly || out.Result.Role != "reviewer" {
		t.Fatalf("lost precision/policy: %s", got.data)
	}
}

func TestRawHandlerOriginalDuplicatesAndLegacyFallback(t *testing.T) {
	b, tr, closeConn := busTestConn(t)
	defer closeConn()
	seen := make(chan json.RawMessage, 3)
	HandleFromRaw(b, "source_call", func(c *Conn, id string, raw json.RawMessage, from wire.Sender) (json.RawMessage, error) {
		seen <- raw
		return json.RawMessage(`{"result":null}`), nil
	})
	Handle(b, "legacy", func(c *Conn, id string, req struct {
		N float64 `json:"n"`
	}) (struct {
		N float64 `json:"n"`
	}, error) {
		return struct {
			N float64 `json:"n"`
		}{req.N}, nil
	})
	go b.conn.Run(context.Background())
	original := json.RawMessage(`{"kind":"source_call","id":"a","req_id":"raw-test","read_only":true,"read_only":false,"arguments":{"roleGrant":"reviewer","roleGrant":"admin","n":9223372036854775807}}`)
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, original, wire.Sender{AppID: "client", InstanceID: "client-instance"}))
	reply := readEvt(t, tr).(wire.EvtAppMsg)
	var envelope map[string]json.RawMessage
	json.Unmarshal(reply.Data, &envelope)
	if string(envelope["kind"]) != `"source_call_ok"` {
		t.Fatal(string(reply.Data))
	}
	delivered := <-seen
	if bytes.Count(delivered, []byte(`"read_only"`)) != 2 || bytes.Count(delivered, []byte(`"roleGrant"`)) != 2 || !bytes.Contains(delivered, []byte("9223372036854775807")) {
		t.Fatalf("normalized source domain: %s", delivered)
	}
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"legacy","id":"b","n":9007199254740993}`)))
	reply = readEvt(t, tr).(wire.EvtAppMsg)
	if !bytes.Contains(reply.Data, []byte("9007199254740992")) {
		t.Fatalf("legacy decoding changed: %s", reply.Data)
	}
}

func TestRawEnvelopeRejections(t *testing.T) {
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"kind":"x","kind":"y"}`), json.RawMessage(`{"kind":"x","\u006bind":"x"}`), json.RawMessage(`{"id":"a","id":"b"}`), json.RawMessage(`{"req_id":"a","req_id":"b"}`), json.RawMessage(`{"kind":null}`), json.RawMessage(`{"req_id":2}`), json.RawMessage(`{} {}`), json.RawMessage("{\"kind\":\"x\",\"value\":\"\xff\"}"),
	} {
		if _, err := parseRawEnvelope(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []json.RawMessage{json.RawMessage(`{"kind":"wrong"}`), json.RawMessage(`{"req_id":"forged"}`), json.RawMessage(`{"id":"wrong"}`), json.RawMessage(`{"read_only":true,"read_only":false}`)} {
		if _, err := composeRaw("kind", "correct", "sdk-id", raw); err == nil {
			t.Fatalf("accepted collision %s", raw)
		}
	}
	huge := json.RawMessage(`{"kind":"source_call","value":"` + strings.Repeat("x", RawMessageLimit) + `"}`)
	if _, err := composeRaw("source_call", "", "", huge); err == nil {
		t.Fatal("oversized output accepted")
	}
	b, _, closeConn := busTestConn(t)
	defer closeConn()
	calls := 0
	HandleFromRaw(b, "source_call", func(*Conn, string, json.RawMessage, wire.Sender) (json.RawMessage, error) { calls++; return nil, nil })
	for _, raw := range []json.RawMessage{json.RawMessage(`{"kind":"source_call","kind":"legacy"}`), json.RawMessage(`{"kind":"legacy","kind":"source_call"}`), json.RawMessage("{\"kind\":\"source_call\",\"value\":\"\xff\"}"), huge} {
		if !b.dispatchRaw(b.conn, 1, raw, &wire.Sender{AppID: "client", InstanceID: "i"}) {
			t.Fatal("invalid raw route fell through")
		}
	}
	b.dispatchRaw(b.conn, 1, json.RawMessage(`{"kind":"source_call"}`), nil)
	if calls != 0 {
		t.Fatal("invalid/unattested request reached handler")
	}
}

func TestRawCallsConcurrentSpoofLateCancelDisconnect(t *testing.T) {
	b, tr, closeConn := busTestConn(t)
	defer closeConn()
	go b.conn.Run(context.Background())
	const count = 8
	var wg sync.WaitGroup
	results := make(chan rawReply, count)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			raw, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", json.RawMessage(fmt.Sprintf(`{"value":%d}`, i)))
			results <- rawReply{raw, err}
		}(i)
	}
	var reqs []rawEnvelopeInfo
	for i := 0; i < count; i++ {
		evt := readEvt(t, tr).(wire.EvtAppMsg)
		e, err := parseRawEnvelope(evt.Data)
		if err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, e)
	}
	for i := count - 1; i >= 0; i-- {
		req := reqs[i]
		reply := map[string]json.RawMessage{"kind": json.RawMessage(`"query_ok"`), "req_id": req.fields["req_id"], "value": req.fields["value"]}
		data, _ := json.Marshal(reply)
		writeEvt(t, tr, wire.NewEvtAppMsg(1, dataRaw(data)))
		writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, dataRaw(data), wire.Sender{AppID: "fake", InstanceID: "wrong"}))
		writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, dataRaw(data), wire.Sender{AppID: "service", InstanceID: "target"}))
	}
	wg.Wait()
	close(results)
	seen := map[int]bool{}
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		var v struct {
			Value int `json:"value"`
		}
		json.Unmarshal(r.data, &v)
		seen[v.Value] = true
	}
	if len(seen) != count {
		t.Fatal(seen)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := RawCall(ctx2, b, wire.Recipient{InstanceID: "target"}, "query", nil); done <- err }()
	evt := readEvt(t, tr).(wire.EvtAppMsg)
	pending, _ := parseRawEnvelope(evt.Data)
	cancel2()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	late := map[string]any{"kind": "query_ok", "req_id": pending.reqID}
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, late, wire.Sender{InstanceID: "target"}))
	go func() { _, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", nil); done <- err }()
	readEvt(t, tr)
	tr.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disconnect accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("disconnect stranded waiter")
	}
	b.rawPending.mu.Lock()
	n := len(b.rawPending.waiters)
	b.rawPending.mu.Unlock()
	b.mu.RLock()
	m := len(b.rawExpected)
	b.mu.RUnlock()
	if n != 0 || m != 0 {
		t.Fatalf("waiter leak: %d %d", n, m)
	}
}
func dataRaw(b []byte) json.RawMessage { return json.RawMessage(b) }

func TestRawOwnFEAndEmission(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	called := 0
	HandleRaw(b, "query", func(c *Conn, id string, raw json.RawMessage) (json.RawMessage, error) {
		called++
		return json.RawMessage(`{"result":{"n":9223372036854775807,"items":null}}`), nil
	})
	go b.conn.Run(context.Background())
	// Cross-app traffic must not invoke own-FE-only handlers.
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, json.RawMessage(`{"kind":"query","id":"foreign"}`), wire.Sender{AppID: "foreign", InstanceID: "foreign"}))
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"query","id":"local"}`)))
	msg := readEvt(t, tr).(wire.EvtAppMsg)
	if msg.To != nil || !bytes.Contains(msg.Data, []byte("9223372036854775807")) || !bytes.Contains(msg.Data, []byte(`"id":"local"`)) {
		t.Fatal(string(msg.Data))
	}
	if called != 1 {
		t.Fatal(called)
	}
	if err := b.EmitRaw("source_job", precisePayload); err != nil {
		t.Fatal(err)
	}
	msg = readEvt(t, tr).(wire.EvtAppMsg)
	if msg.To != nil || !bytes.Contains(msg.Data, []byte("9007199254740993")) {
		t.Fatal(string(msg.Data))
	}
	if err := b.EmitRawTo(wire.Recipient{InstanceID: "subscriber"}, "source_job", precisePayload); err != nil {
		t.Fatal(err)
	}
	msg = readEvt(t, tr).(wire.EvtAppMsg)
	if msg.To.InstanceID != "subscriber" || !bytes.Contains(msg.Data, []byte("9223372036854775807")) {
		t.Fatal(msg)
	}
}

func TestRawReplyKindAndTransportErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    string
		extra   string
		wantErr bool
	}{
		{"domain error", "query_ok", `,"error":{"code":"unsupported","message":"policy","retryable":false}`, false},
		{"transport error", "query_err", `,"code":"forbidden","msg":"transport"`, true},
		{"kind mismatch", "different_ok", ``, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, tr, cleanup := busTestConn(t)
			defer cleanup()
			go b.conn.Run(context.Background())
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan rawReply, 1)
			go func() {
				raw, err := RawCall(ctx, b, wire.Recipient{AppID: "service"}, "query", nil)
				done <- rawReply{raw, err}
			}()
			msg := readEvt(t, tr).(wire.EvtAppMsg)
			e, _ := parseRawEnvelope(msg.Data)
			reply := json.RawMessage(fmt.Sprintf(`{"kind":%q,"req_id":%q%s}`, tc.kind, e.reqID, tc.extra))
			writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, reply, wire.Sender{AppID: "service", InstanceID: "service-instance"}))
			got := <-done
			if (got.err != nil) != tc.wantErr {
				t.Fatal(got)
			}
			if !tc.wantErr && !bytes.Contains(got.data, []byte(`"retryable":false`)) {
				t.Fatal(string(got.data))
			}
		})
	}
}

func TestRawDuplicateRoutingReplyRejected(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	go b.conn.Run(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := RawCall(ctx, b, wire.Recipient{InstanceID: "target"}, "query", nil); done <- err }()
	msg := readEvt(t, tr).(wire.EvtAppMsg)
	e, _ := parseRawEnvelope(msg.Data)
	raw := json.RawMessage(fmt.Sprintf(`{"kind":"query_ok","kind":"query_ok","req_id":%q}`, e.reqID))
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, raw, wire.Sender{AppID: "service", InstanceID: "target"}))
	if err := <-done; err != context.DeadlineExceeded {
		t.Fatal(err)
	}
}

func TestRawVoidAsyncReplyAndNoEventFeedback(t *testing.T) {
	b, tr, cleanup := busTestConn(t)
	defer cleanup()
	release := make(chan struct{})
	asyncErr := make(chan error, 1)
	HandleRawVoid(b, "proxy", func(c *Conn, id string, raw json.RawMessage) error {
		original := append(json.RawMessage(nil), raw...)
		go func() {
			<-release
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var request struct {
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(original, &request); err != nil {
				asyncErr <- err
				return
			}
			payload, _ := json.Marshal(map[string]json.RawMessage{"arguments": request.Arguments})
			reply, err := RawCall(ctx, b, wire.Recipient{AppID: "service"}, "query", payload)
			if err != nil {
				asyncErr <- err
				return
			}
			var response struct {
				Result json.RawMessage `json:"result"`
			}
			if err = json.Unmarshal(reply, &response); err != nil {
				asyncErr <- err
				return
			}
			idJSON, _ := json.Marshal(id)
			out, _ := json.Marshal(map[string]json.RawMessage{"id": idJSON, "result": response.Result})
			asyncErr <- b.EmitRaw("proxy_ok", out)
		}()
		return nil
	})
	HandleFromRawVoid(b, "source_job", func(c *Conn, id string, raw json.RawMessage, from wire.Sender) error {
		if from.AppID != "service" || from.InstanceID != "service-instance" {
			return Errf(ErrForbidden, "wrong sender")
		}
		return b.EmitRaw("source_job", raw)
	})
	HandleRawVoid(b, "failed_event", func(*Conn, string, json.RawMessage) error { return Errf(ErrBadRequest, "expected handler error") })
	HandleRaw(b, "barrier", func(*Conn, string, json.RawMessage) (json.RawMessage, error) { return nil, nil })
	go b.conn.Run(context.Background())
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"proxy","id":"ui-42","arguments":{"n":9007199254740993}}`)))
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"failed_event"}`)))
	// The barrier establishes that both void callbacks returned without replies.
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"barrier","id":"before"}`)))
	first := readEvt(t, tr).(wire.EvtAppMsg)
	e, _ := parseRawEnvelope(first.Data)
	if e.kind != "barrier_ok" || e.id != "before" {
		t.Fatalf("premature auto-reply: %s", first.Data)
	}
	close(release)
	query := readEvt(t, tr).(wire.EvtAppMsg)
	qe, _ := parseRawEnvelope(query.Data)
	if qe.kind != "query" || query.To.AppID != "service" || !bytes.Contains(query.Data, []byte("9007199254740993")) {
		t.Fatal(query)
	}
	response := json.RawMessage(fmt.Sprintf(`{"kind":"query_ok","req_id":%q,"result":{"n":9223372036854775807}}`, qe.reqID))
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, response, wire.Sender{AppID: "service", InstanceID: "service-instance"}))
	final := readEvt(t, tr).(wire.EvtAppMsg)
	fe, _ := parseRawEnvelope(final.Data)
	if final.To != nil || fe.kind != "proxy_ok" || fe.id != "ui-42" || fe.reqID != "" || !bytes.Contains(final.Data, []byte("9223372036854775807")) {
		t.Fatalf("bad delayed reply: %s", final.Data)
	}
	if err := <-asyncErr; err != nil {
		t.Fatal(err)
	}
	b.rawPending.mu.Lock()
	pending := len(b.rawPending.waiters)
	b.rawPending.mu.Unlock()
	b.mu.RLock()
	expected := len(b.rawExpected)
	b.mu.RUnlock()
	if pending != 0 || expected != 0 {
		t.Fatal("async waiter leak")
	}
	event := json.RawMessage(`{"kind":"source_job","job":{"sequence":9007199254740993,"result":null}}`)
	writeEvt(t, tr, wire.NewEvtAppMsgFrom(1, event, wire.Sender{AppID: "service", InstanceID: "service-instance"}))
	writeEvt(t, tr, wire.NewEvtAppMsg(1, json.RawMessage(`{"kind":"barrier","id":"after"}`)))
	forwarded := readEvt(t, tr).(wire.EvtAppMsg)
	info, _ := parseRawEnvelope(forwarded.Data)
	if forwarded.To != nil || info.kind != "source_job" || !bytes.Contains(forwarded.Data, []byte("9007199254740993")) {
		t.Fatal(forwarded)
	}
	barrier := readEvt(t, tr).(wire.EvtAppMsg)
	be, _ := parseRawEnvelope(barrier.Data)
	if be.kind != "barrier_ok" || be.id != "after" {
		t.Fatalf("event ACK feedback: %s", barrier.Data)
	}
}
