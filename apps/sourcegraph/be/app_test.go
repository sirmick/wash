package sourcegraph

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"strings"
	"testing"
	"time"
)

func TestPublicReplyRemovesPrivateProvisioning(t *testing.T) {
	input := sourceproto.SDKResponse{Credentials: &sourceproto.Credentials{Token: "secret-token", Socket: "private-socket"}, Binding: &sourceproto.Binding{BindingID: "b", Root: "/repo", Index: "private-index", NativeContext: "private-context"}}
	raw, _ := json.Marshal(publicReply(input))
	for _, v := range []string{"secret-token", "private-socket", "private-index", "private-context", "credentials"} {
		if strings.Contains(string(raw), v) {
			t.Fatalf("private field leaked: %s", v)
		}
	}
	if input.Binding.Index != "private-index" {
		t.Fatal("mutated service binding")
	}
}

func windowPipe(t *testing.T) (func(string, *wire.Sender), func() wire.EvtAppMsg) {
	t.Helper()
	pp := wiretest.NewPipePair()
	t.Cleanup(pp.Close)
	router := pp.EndB()
	connected := make(chan *sdk.Conn, 1)
	go func() {
		c, e := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: def.Manifest})
		if e == nil {
			connected <- c
		}
	}()
	if _, e := router.ReadFrame(); e != nil {
		t.Fatal(e)
	}
	raw, _ := wire.EncodeCtrl(wire.NewIdentityAck("window", 1))
	if e := router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 0, Payload: raw}); e != nil {
		t.Fatal(e)
	}
	var c *sdk.Conn
	select {
	case c = <-connected:
	case <-time.After(time.Second):
		t.Fatal("handshake timeout")
	}
	t.Cleanup(func() { _ = c.Close() })
	b := &bridge{conn: c, bus: sdk.NewBus(c), admitted: make(chan struct{}, 64)}
	b.register()
	go func() { _ = c.Run(context.Background()) }()
	send := func(raw string, from *wire.Sender) {
		t.Helper()
		payload, e := wire.EncodeEvt(wire.EvtAppMsg{T: wire.TEvtAppMsg, Win: 1, Data: json.RawMessage(raw), From: from})
		if e != nil {
			t.Fatal(e)
		}
		if e = router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 1, Payload: payload}); e != nil {
			t.Fatal(e)
		}
	}
	read := func() wire.EvtAppMsg {
		t.Helper()
		out := make(chan wire.Frame, 1)
		go func() { f, _ := router.ReadFrame(); out <- f }()
		select {
		case frame := <-out:
			evt, e := wire.DecodeEvt(frame.Payload)
			if e != nil {
				t.Fatal(e)
			}
			return evt.(wire.EvtAppMsg)
		case <-time.After(2 * time.Second):
			t.Fatal("bridge response timeout")
			return wire.EvtAppMsg{}
		}
	}
	return send, read
}
func correlation(t *testing.T, msg wire.EvtAppMsg) string {
	t.Helper()
	fields, e := rawFields(msg.Data)
	if e != nil {
		t.Fatal(e)
	}
	return string(fields["req_id"])
}

var trusted = &wire.Sender{AppID: serviceID, InstanceID: "service"}

func TestRawSDKWindowProvision(t *testing.T) {
	send, read := windowPipe(t)
	send(`{"kind":"source_select_root","id":"fe1","arguments":{"root":"/repo"},"provision":{"owner_session":"forged","read_only":true}}`, nil)
	request := read()
	if request.To == nil || request.To.AppID != serviceID {
		t.Fatal("wrong service recipient")
	}
	var req sourceproto.SDKRequest
	if e := json.Unmarshal(request.Data, &req); e != nil {
		t.Fatal(e)
	}
	if req.Provision.Root != "/repo" || req.Provision.OwnerSession != "" || req.Provision.ReadOnly {
		t.Fatal("browser policy reached provision")
	}
	send(fmt.Sprintf(`{"kind":"source_binding_provision_ok","id":"fe1","req_id":%s,"binding":{"binding_id":"b","root":"/repo","index":"private"},"credentials":{"token":"secret"}}`, correlation(t, request)), trusted)
	reply := read()
	var response sourceproto.SDKResponse
	if e := json.Unmarshal(reply.Data, &response); e != nil {
		t.Fatal(e)
	}
	if response.ID != "fe1" || response.Kind != "source_select_root_ok" || response.Credentials != nil || response.Binding.Index != "" {
		t.Fatalf("wrong public reply %s", reply.Data)
	}
}
func TestRawSDKExactResultsAndAttestation(t *testing.T) {
	send, read := windowPipe(t)
	send(`{"kind":"source_call","id":"fe2","binding_id":"b","operation":"inspect","arguments":{"id":"f","max_bytes":8192}}`, nil)
	request := read()
	corr := correlation(t, request)
	response := fmt.Sprintf(`{"kind":"source_call_ok","id":"fe2","req_id":%s,"job":{"id":"j","binding_id":"b","operation":"inspect","state":"succeeded","sequence":1,"started_at":"now","result":{"counter":9007199254740993,"path":{"base64":"/w=="}}}}`, corr)
	send(strings.Replace(response, "9007199254740993", "17", 1), &wire.Sender{AppID: "com.wash.fake", InstanceID: "forged"})
	send(response, trusted)
	reply := read()
	if !strings.Contains(string(reply.Data), `"counter":9007199254740993`) || !strings.Contains(string(reply.Data), `"base64":"/w=="`) {
		t.Fatalf("canonical result rounded or forged reply consumed: %s", reply.Data)
	}
	send(`{"kind":"source_job","job":{"id":"j","binding_id":"b","operation":"scan","state":"running","sequence":2,"started_at":"now","progress":{"files_done":9007199254740993}}}`, trusted)
	event := read()
	if !strings.Contains(string(event.Data), `"files_done":9007199254740993`) {
		t.Fatalf("event rounded: %s", event.Data)
	}
	// Barrier response must be next: event sink produced no ACK feedback.
	send(`{"kind":"source_job_get","id":"barrier","job_id":"j","job_id":"j2"}`, nil)
	barrier := read()
	if !strings.Contains(string(barrier.Data), `"id":"barrier"`) {
		t.Fatalf("unsolicited event ACK: %s", barrier.Data)
	}
}
func TestRawSDKRejectsUnsafeRequestsAndDuplicateControls(t *testing.T) {
	send, read := windowPipe(t)
	for _, request := range []string{
		`{"kind":"source_call","id":"bad","operation":"inspect","arguments":{"max_bytes":9007199254740993}}`,
		`{"kind":"source_call","id":"bad","operation":"inspect","binding_id":"one","binding_id":"two","arguments":{}}`,
	} {
		send(request, nil)
		reply := read()
		if reply.To != nil || !strings.Contains(string(reply.Data), `"code":"invalid_argument"`) {
			t.Fatalf("bad request forwarded: %s", reply.Data)
		}
	}
	// Nested duplicates remain raw until canonical service validation, not normalized.
	send(`{"kind":"source_call","id":"domain","operation":"inspect","arguments":{"id":"one","id":"two"}}`, nil)
	request := read()
	if !strings.Contains(string(request.Data), `"id":"one","id":"two"`) {
		t.Fatalf("domain duplicate lost: %s", request.Data)
	}
	send(fmt.Sprintf(`{"kind":"source_call_ok","id":"domain","req_id":%s,"error":{"code":"stale_revision","message":"changed","retryable":false,"current_revision":"r2"}}`, correlation(t, request)), trusted)
	reply := read()
	var response sourceproto.SDKResponse
	if e := json.Unmarshal(reply.Data, &response); e != nil {
		t.Fatal(e)
	}
	if response.Error == nil || response.Error.Code != "stale_revision" || response.Error.CurrentRevision != "r2" || response.Error.Retryable {
		t.Fatalf("API error flattened: %s", reply.Data)
	}
}
