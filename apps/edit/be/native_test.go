package edit

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/internal/wiretest"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"testing"
	"time"
)

func TestNativeOwnedEditorRefusesWithoutNavigation(t *testing.T) {
	agentMu.Lock()
	saved := owner
	owner = "existing-agent"
	agentMu.Unlock()
	defer func() { agentMu.Lock(); owner = saved; agentMu.Unlock() }()
	pp := wiretest.NewPipePair()
	defer pp.Close()
	ready := make(chan *sdk.Conn, 1)
	go func() {
		conn, err := sdk.ConnectWith(pp.EndA(), &sdk.AppDef{Manifest: sdk.Manifest{ID: "com.wash.edit"}})
		if err == nil {
			ready <- conn
		}
	}()
	pp.EndB().ReadFrame()
	ack, _ := wire.EncodeCtrl(wire.NewIdentityAck("edit", 1))
	pp.EndB().WriteFrame(wire.Frame{Channel: 0, Flags: wire.FlagEnd, Payload: ack})
	var conn *sdk.Conn
	select {
	case conn = <-ready:
	case <-time.After(time.Second):
		t.Fatal("SDK connection unavailable")
	}
	defer conn.Close()
	b := sdk.NewBus(conn)
	registerNative(b)
	go conn.Run(context.Background())
	raw, _ := wire.EncodeEvt(wire.NewEvtAppMsgFrom(1, map[string]any{"kind": "native.location", "token": "t", "path": "/ignored"}, wire.Sender{AppID: "com.wash.router"}))
	pp.EndB().WriteFrame(wire.Frame{Channel: 1, Flags: wire.FlagEnd, Payload: raw})
	frame, err := pp.EndB().ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	evt, err := wire.DecodeEvt(frame.Payload)
	if err != nil {
		t.Fatal(err)
	}
	msg := evt.(wire.EvtAppMsg)
	var reply map[string]any
	json.Unmarshal(msg.Data, &reply)
	if msg.To == nil || msg.To.AppID != "com.wash.router" || reply["kind"] != "native.location_ack" || reply["code"] != "owned" {
		t.Fatal(msg, reply)
	}
	agentMu.Lock()
	unchanged := owner == "existing-agent"
	agentMu.Unlock()
	if !unchanged {
		t.Fatal("native navigation stole editor ownership")
	}
}
