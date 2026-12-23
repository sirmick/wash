package sourcegraph

import (
	"encoding/json"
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
func TestAttestationPrecedesCorrelation(t *testing.T) {
	b := &bridge{pending: map[string]pending{"known": {id: "frontend"}}}
	b.back(map[string]any{"kind": "source_call_ok", "id": "known"}, wire.Sender{AppID: "com.wash.other"})
	if _, ok := b.pending["known"]; !ok {
		t.Fatal("forged sender consumed request")
	}
	// Valid sender still cannot resolve an unrelated request.
	b.back(map[string]any{"kind": "source_call_ok", "id": "unknown"}, wire.Sender{AppID: serviceID})
	if len(b.pending) != 1 {
		t.Fatal("unknown response changed pending requests")
	}
}

func TestSDKWindowBridge(t *testing.T) {
	pp := wiretest.NewPipePair()
	defer pp.Close()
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
	defer c.Close()
	b := &bridge{conn: c, owner: "window", pending: map[string]pending{}}
	go b.front(map[string]any{"kind": "source_select_root", "id": "fe1", "arguments": map[string]any{"root": "/repo"}, "provision": map[string]any{"read_only": false, "owner_session": "forged"}})
	f, e := router.ReadFrame()
	if e != nil {
		t.Fatal(e)
	}
	evt, e := wire.DecodeEvt(f.Payload)
	if e != nil {
		t.Fatal(e)
	}
	msg := evt.(wire.EvtAppMsg)
	if msg.To.AppID != serviceID {
		t.Fatal("incorrect service recipient")
	}
	var request sourceproto.SDKRequest
	if e = json.Unmarshal(msg.Data, &request); e != nil {
		t.Fatal(e)
	}
	if request.ID == "fe1" || request.Provision.Root != "/repo" || request.Provision.OwnerSession != "" || request.Provision.ReadOnly {
		t.Fatalf("wrong backend provision: %+v", request)
	}
	go b.back(sourceproto.SDKResponse{Kind: "source_binding_provision_ok", ID: request.ID, Binding: &sourceproto.Binding{BindingID: "b", Root: "/repo", Index: "private"}, Credentials: &sourceproto.Credentials{Token: "secret"}}, wire.Sender{AppID: serviceID, InstanceID: "service"})
	f, e = router.ReadFrame()
	if e != nil {
		t.Fatal(e)
	}
	evt, e = wire.DecodeEvt(f.Payload)
	if e != nil {
		t.Fatal(e)
	}
	msg = evt.(wire.EvtAppMsg)
	var response sourceproto.SDKResponse
	if e = json.Unmarshal(msg.Data, &response); e != nil {
		t.Fatal(e)
	}
	if response.ID != "fe1" || response.Kind != "source_select_root_ok" || response.Credentials != nil || response.Binding.Index != "" {
		t.Fatalf("wrong public response: %+v", response)
	}
}
