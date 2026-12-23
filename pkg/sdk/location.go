package sdk

import (
	"context"
	"github.com/sirmick/wash/pkg/wire"
	"time"
	"unicode/utf8"
)

// OpenLocation waits for target acceptance, not rendering. Call off dispatch.
func OpenLocation(ctx context.Context, b *Bus, req wire.OpenLocationRequest) (wire.OpenLocationResult, error) {
	var out wire.OpenLocationResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !utf8.ValidString(req.Path) || !utf8.ValidString(req.Root) {
		return out, Err{Code: "unsupported", Msg: "native paths require UTF-8"}
	}
	nativeContext := b.Conn().Session().NativeContext
	if nativeContext == "" || (req.NativeContext != "" && req.NativeContext != nativeContext) {
		return out, Err{Code: "host_unavailable", Msg: "wrong or unavailable native context"}
	}
	req.NativeContext = nativeContext
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reqID, err := mintReqID()
	if err != nil {
		return out, err
	}
	b.mu.Lock()
	if b.nativePending == nil {
		b.nativePending = map[string]bool{}
	}
	b.nativePending[reqID] = true
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.nativePending, reqID); b.mu.Unlock() }()
	ch := b.pending.register(reqID)
	defer b.pending.cancel(reqID)
	payload, err := envelope("open.location", "", req)
	if err != nil {
		return out, err
	}
	payload["req_id"] = reqID
	if err = b.conn.SendAppMsgTo(wire.Recipient{AppID: "com.wash.router"}, payload); err != nil {
		return out, err
	}
	select {
	case <-b.conn.Done():
		return out, Err{Code: "host_unavailable", Msg: "native connection disconnected; navigation outcome unknown"}
	case <-ctx.Done():
		_ = b.EmitTo(wire.Recipient{AppID: "com.wash.router"}, "open.location_cancel", map[string]string{"req_id": reqID})
		return out, ctx.Err()
	case m := <-ch:
		if m["kind"] == "open.location_err" {
			code, _ := m["code"].(string)
			msg, _ := m["msg"].(string)
			return out, Err{Code: code, Msg: msg}
		}
		if m["kind"] != "open.location_ok" {
			return out, Err{Code: "unsupported", Msg: "native protocol mismatch"}
		}
		err = decodeInto(m, &out)
		return out, err
	}
}

// HandleNativeLocation accepts only router-attested navigation and explicitly
// acknowledges refusal as well as acceptance. It does not claim render completion.
func HandleNativeLocation(b *Bus, fn func(wire.NativeLocation) error) {
	HandleFromVoid(b, "native.location", func(c *Conn, _ string, req wire.NativeLocation, from wire.Sender) error {
		if from.AppID != "com.wash.router" || from.InstanceID != "" {
			return nil
		}
		out := map[string]any{"token": req.Token}
		if err := fn(req); err != nil {
			out["code"] = codeOf(err)
			out["msg"] = msgOf(err)
		}
		return b.EmitTo(wire.Recipient{AppID: "com.wash.router"}, "native.location_ack", out)
	})
}
