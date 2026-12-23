package sourcegraphd

import (
	"context"
	"encoding/json"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSDKProvisionAttestationAndCorrelation(t *testing.T) {
	m, _, binding := setup(t)
	pp := wiretest.NewPipePair()
	defer pp.Close()
	router := pp.EndB()
	connected := make(chan *sdk.Conn, 1)
	errCh := make(chan error, 1)
	go func() {
		c, e := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: def.Manifest})
		if e != nil {
			errCh <- e
			return
		}
		connected <- c
	}()
	if _, e := router.ReadFrame(); e != nil {
		t.Fatal(e)
	}
	ack := wire.NewIdentityAck("service", 0)
	ack.Session = &wire.Session{Root: binding.Root, NativeContext: "genuine-router-context"}
	raw, e := wire.EncodeCtrl(ack)
	if e != nil {
		t.Fatal(e)
	}
	if e = router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 0, Payload: raw}); e != nil {
		t.Fatal(e)
	}
	var c *sdk.Conn
	select {
	case c = <-connected:
	case e = <-errCh:
		t.Fatal(e)
	case <-time.After(time.Second):
		t.Fatal("SDK handshake timeout")
	}
	defer c.Close()
	bus := sdk.NewBus(c)
	m.Register(bus)
	go func() { _ = c.Run(context.Background()) }()
	send := func(app string, payload any) p.SDKResponse {
		msg := wire.NewEvtAppMsgFrom(0, payload, wire.Sender{AppID: app, InstanceID: "source-window"})
		raw, e := wire.EncodeEvt(msg)
		if e != nil {
			t.Fatal(e)
		}
		if e = router.WriteFrame(wire.Frame{Flags: wire.FlagEnd, Channel: 1, Payload: raw}); e != nil {
			t.Fatal(e)
		}
		f, e := router.ReadFrame()
		if e != nil {
			t.Fatal(e)
		}
		evt, e := wire.DecodeEvt(f.Payload)
		if e != nil {
			t.Fatal(e)
		}
		reply, ok := evt.(wire.EvtAppMsg)
		if !ok {
			t.Fatalf("reply %T", evt)
		}
		if reply.To.InstanceID != "source-window" {
			t.Fatal("reply target", reply.To)
		}
		var envelope map[string]json.RawMessage
		if e = json.Unmarshal(reply.Data, &envelope); e != nil {
			t.Fatal(e)
		}
		if string(envelope["req_id"]) != `"correlation"` {
			t.Fatal("lost SDK correlation")
		}
		var resp p.SDKResponse
		if e = json.Unmarshal(reply.Data, &resp); e != nil {
			t.Fatal(e)
		}
		return resp
	}
	payload := map[string]any{"kind": "source_binding_provision", "req_id": "correlation", "id": "ui-request", "provision": map[string]any{"root": binding.Root}}
	if r := send("com.wash.fake", payload); r.Error == nil || r.Error.Code != "unsupported" {
		t.Fatal("unattested sender accepted", r)
	}
	r := send("com.wash.sourcegraph", payload)
	if r.Error != nil || r.Binding == nil || r.Binding.NativeContext != "genuine-router-context" || r.Credentials != nil {
		t.Fatalf("provision response %+v", r)
	}
	rootJSON, _ := json.Marshal(binding.Root)
	malformed := json.RawMessage(`{"kind":"source_binding_provision","req_id":"correlation","id":"ui-request","provision":{"root":` + string(rootJSON) + `,"read_only":true,"read_only":false}}`)
	if response := send("com.wash.sourcegraph", malformed); response.Error == nil || response.Error.Code != "invalid_argument" {
		t.Fatal("original duplicate policy fields normalized before validation", response)
	}
	t.Setenv("SOURCE_FIXTURE_MODE", "echo")
	args := json.RawMessage(`{"limit":9007199254740993,"max_bytes":9223372036854775807,"kinds":null,"path_prefix":{"base64":"/w=="}}`)
	request := map[string]any{"kind": "source_call", "req_id": "correlation", "id": "ui-request", "binding_id": r.Binding.BindingID, "operation": "search", "arguments": args}
	accepted := send("com.wash.sourcegraph", request)
	if accepted.Error != nil || accepted.Job == nil {
		t.Fatal(accepted)
	}
	who := Principal{Sender: wire.Sender{AppID: "com.wash.sourcegraph", InstanceID: "source-window"}}
	terminal(t, m, who, accepted.Job.ID)
	result := send("com.wash.sourcegraph", map[string]any{"kind": "source_job_get", "req_id": "correlation", "id": "ui-request", "job_id": accepted.Job.ID})
	if result.Job == nil || string(result.Job.Result) != string(args) {
		t.Fatalf("raw SDK/worker roundtrip altered JSON: %+v", result.Job)
	}
	if e := emitJob(bus, "source-window", *result.Job); e != nil {
		t.Fatal(e)
	}
	event, e := router.ReadFrame()
	if e != nil {
		t.Fatal(e)
	}
	decoded, e := wire.DecodeEvt(event.Payload)
	if e != nil {
		t.Fatal(e)
	}
	msg := decoded.(wire.EvtAppMsg)
	var observed p.SDKResponse
	if json.Unmarshal(msg.Data, &observed) != nil || observed.Kind != "source_job" || observed.Job == nil || string(observed.Job.Result) != string(args) || msg.To.InstanceID != "source-window" {
		t.Fatalf("raw event altered result: %s", msg.Data)
	}

}
func TestUnixHTTPRoundTripAndRevocation(t *testing.T) {
	m, _, b := setup(t)
	short, e0 := os.MkdirTemp("/tmp", "source-uds-")
	if e0 != nil {
		t.Fatal(e0)
	}
	defer os.RemoveAll(short)
	m.opts.SocketPath = filepath.Join(short, "source.sock")
	who := Principal{Sender: wire.Sender{AppID: "com.wash.agentd", InstanceID: "agentd"}}
	binding, creds, e := m.Provision(who, p.ProvisionRequest{Root: b.Root, OwnerSession: "hosted"})
	if e != nil {
		t.Fatal(e)
	}
	server, err := m.ServeHTTP()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", creds.Socket)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	request := func(method, path, body string) (int, []byte) {
		r, err := http.NewRequest(method, "http://source"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+creds.Token)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, raw
	}
	for _, selector := range []string{"?binding_id=" + binding.BindingID, ""} {
		status, raw := request("GET", "/source/binding"+selector, "")
		var desc p.BindingResponse
		if json.Unmarshal(raw, &desc) != nil || status != 200 || desc.Binding == nil || desc.Binding.BindingID != binding.BindingID || desc.Error != nil {
			t.Fatal("binding description", string(raw))
		}
	}
	for _, selector := range []string{"?binding_id=forged", "?binding_id=", "?binding_id=" + binding.BindingID + "&binding_id=forged"} {
		_, raw := request("GET", "/source/binding"+selector, "")
		var desc p.BindingResponse
		if json.Unmarshal(raw, &desc) != nil || desc.Error == nil || desc.Binding != nil {
			t.Fatal("forged binding selector", string(raw))
		}
	}
	_, raw := request("POST", "/source/call", `{"binding_id":"`+binding.BindingID+`","operation":"status","arguments":{}}`)
	var accepted p.CallResponse
	if err = json.Unmarshal(raw, &accepted); err != nil || accepted.Error != nil || accepted.Job == nil {
		t.Fatal(string(raw), err)
	}
	terminal(t, m, who, accepted.Job.ID)
	_, raw = request("GET", "/source/jobs/"+accepted.Job.ID, "")
	var result p.JobResponse
	if err = json.Unmarshal(raw, &result); err != nil || result.Job == nil || result.Job.State != "succeeded" {
		t.Fatal(string(raw), err)
	}
	if e = m.Revoke(who, binding.BindingID); e != nil {
		t.Fatal(e)
	}
	if status, _ := request("GET", "/source/binding", ""); status != http.StatusUnauthorized {
		t.Fatal("revoked credentials accepted")
	}
}

func TestSDKCapacityIsExplicit(t *testing.T) {
	payload, _ := json.Marshal(strings.Repeat("x", sdk.RawMessageLimit))
	raw, e := encodeResponse(p.SDKResponse{Kind: "source_job_get_ok", ID: "request", Job: &p.Job{ID: "large", State: "succeeded", Result: payload}})
	if e != nil {
		t.Fatal(e)
	}
	var response p.SDKResponse
	if json.Unmarshal(raw, &response) != nil || response.Error == nil || response.Error.Code != "resource_exhausted" || response.Job != nil || response.ID != "request" {
		t.Fatal("oversized result did not fail explicitly")
	}
}
