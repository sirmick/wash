package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/sirmick/wash/pkg/wire"
)

// RawMessageLimit bounds an opt-in bus envelope before frame wrapping. The
// final frame is checked against wire.MaxPayload as well.
const RawMessageLimit = wire.MaxPayload - 1024
const rawRequestPrefix = "raw-"
const rawRoutingFieldLimit = 256
const rawRequestKindLimit = rawRoutingFieldLimit - len("_err")

type rawEnvelopeInfo struct {
	kind, id, reqID string
	kinds, requests []string
	fields          map[string]json.RawMessage
	duplicate       bool
}
type rawHandler struct {
	void bool
	from bool
	fn   func(*Conn, string, json.RawMessage, *wire.Sender) (json.RawMessage, error)
}
type rawExpected struct {
	recipient wire.Recipient
	kind, id  string
}
type rawReply struct {
	data json.RawMessage
	err  error
}

// parseRawEnvelope reads only top-level routing fields. Domain values stay raw;
// nested duplicate keys reach domain validators unchanged. Duplicate routing
// keys are always rejected, including escaped spellings of those keys.
func parseRawEnvelope(raw json.RawMessage) (rawEnvelopeInfo, error) {
	e := rawEnvelopeInfo{fields: map[string]json.RawMessage{}}

	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return e, Errf(ErrBadRequest, "raw envelope must be an object")
	}
	var routingErr error
	for d.More() {
		keyToken, err := d.Token()
		if err != nil {
			return e, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return e, Errf(ErrBadRequest, "invalid object key")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return e, err
		}
		_, duplicate := e.fields[key]
		if duplicate {
			e.duplicate = true
		}
		e.fields[key] = value
		if key != "kind" && key != "id" && key != "req_id" {
			continue
		}
		var s string
		stringErr := json.Unmarshal(value, &s)
		if duplicate || bytes.Equal(value, []byte("null")) || stringErr != nil || len(s) > rawRoutingFieldLimit {
			routingErr = Errf(ErrBadRequest, "invalid or duplicate routing field %s", key)
		}
		switch key {
		case "kind":
			e.kind = s
			e.kinds = append(e.kinds, s)
		case "id":
			e.id = s
		case "req_id":
			e.reqID = s
			e.requests = append(e.requests, s)
		}
	}
	if _, err = d.Token(); err != nil {
		return e, err
	}
	var trailing json.RawMessage
	if err = d.Decode(&trailing); err != io.EOF {
		return e, Errf(ErrBadRequest, "trailing JSON")
	}
	if len(raw) > RawMessageLimit {
		return e, Errf(ErrBadRequest, "raw envelope exceeds size limit")
	}
	if !utf8.Valid(raw) {
		return e, Errf(ErrBadRequest, "raw envelope requires valid UTF-8")
	}
	if routingErr != nil {
		return e, routingErr
	}
	return e, nil
}

// composeRaw never passes domain values through interface{} or float64. The
// caller may supply matching kind/id; req_id belongs exclusively to the SDK.
// Duplicate top-level output fields are rejected rather than normalized.
func composeRaw(kind, id, reqID string, payload json.RawMessage) (json.RawMessage, error) {
	if kind == "" || len(kind) > rawRoutingFieldLimit || !utf8.ValidString(kind) || len(id) > rawRoutingFieldLimit || !utf8.ValidString(id) {
		return nil, Errf(ErrBadRequest, "invalid routing fields")
	}
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	if len(payload) > RawMessageLimit || !utf8.Valid(payload) {
		return nil, Errf(ErrBadRequest, "invalid UTF-8 or oversized raw envelope")
	}
	e, err := parseRawEnvelope(payload)
	if err != nil {
		return nil, err
	}
	if e.duplicate {
		return nil, Errf(ErrBadRequest, "duplicate output field")
	}
	if _, ok := e.fields["req_id"]; ok {
		return nil, Errf(ErrBadRequest, "req_id is SDK-owned")
	}
	if _, ok := e.fields["kind"]; ok && e.kind != kind {
		return nil, Errf(ErrBadRequest, "kind collision")
	}
	if _, ok := e.fields["id"]; ok && id != "" && e.id != id {
		return nil, Errf(ErrBadRequest, "id collision")
	}
	e.fields["kind"], _ = json.Marshal(kind)
	if id != "" {
		e.fields["id"], _ = json.Marshal(id)
	}
	if reqID != "" {
		e.fields["req_id"], _ = json.Marshal(reqID)
	}
	out, err := json.Marshal(e.fields)
	if err != nil {
		return nil, err
	}
	if len(out) > RawMessageLimit {
		return nil, Errf(ErrBadRequest, "raw envelope exceeds size limit")
	}
	return out, nil
}

// HandleRaw registers an opt-in own-FE handler. raw is the complete original
// Data envelope, including routing fields; the application validates its domain
// fields before decoding them. Return an object for the <kind>_ok payload.
func HandleRaw(b *Bus, kind string, fn func(*Conn, string, json.RawMessage) (json.RawMessage, error)) {
	b.registerRaw(kind, rawHandler{fn: func(c *Conn, id string, raw json.RawMessage, _ *wire.Sender) (json.RawMessage, error) {
		return fn(c, id, raw)
	}})
}

// HandleFromRaw is the cross-app form. Sender is router-attested and separate
// from raw, which remains unmodified for the application's strict validation.
func HandleFromRaw(b *Bus, kind string, fn func(*Conn, string, json.RawMessage, wire.Sender) (json.RawMessage, error)) {
	b.registerRaw(kind, rawHandler{from: true, fn: func(c *Conn, id string, raw json.RawMessage, from *wire.Sender) (json.RawMessage, error) {
		return fn(c, id, raw, *from)
	}})
}

// HandleRawVoid handles an own-FE raw event without an automatic reply. For
// asynchronous requests, return promptly and explicitly EmitRaw the eventual
// correlated result. Spawn a goroutine before calling RawCall from a callback.
// Handler errors are logged, matching HandleVoid.
func HandleRawVoid(b *Bus, kind string, fn func(*Conn, string, json.RawMessage) error) {
	b.registerRaw(kind, rawHandler{void: true, fn: func(c *Conn, id string, raw json.RawMessage, _ *wire.Sender) (json.RawMessage, error) {
		return nil, fn(c, id, raw)
	}})
}

// HandleFromRawVoid handles a router-attested cross-app raw event without an
// automatic acknowledgement. Original data and sender remain separate. Spawn
// a goroutine before RawCall; blocking the SDK read loop prevents its reply.
func HandleFromRawVoid(b *Bus, kind string, fn func(*Conn, string, json.RawMessage, wire.Sender) error) {
	b.registerRaw(kind, rawHandler{from: true, void: true, fn: func(c *Conn, id string, raw json.RawMessage, from *wire.Sender) (json.RawMessage, error) {
		return nil, fn(c, id, raw, *from)
	}})
}

func (b *Bus) registerRaw(kind string, h rawHandler) {
	if !h.void && len(kind) > rawRequestKindLimit {
		panic("sdk.Bus: raw request kind leaves no room for reply suffix")
	}
	if kind == "" || len(kind) > rawRoutingFieldLimit || !utf8.ValidString(kind) {
		panic("sdk.Bus: invalid raw handler kind")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.rawHandlers[kind]; ok {
		panic("sdk.Bus: raw kind already registered")
	}
	if _, ok := b.handlers[kind]; ok {
		panic("sdk.Bus: kind already registered")
	}
	b.rawEnabled = true
	b.rawHandlers[kind] = h
}

// EmitRaw sends an unsolicited own-FE envelope without decoding domain JSON.
func (b *Bus) EmitRaw(kind string, payload json.RawMessage) error {
	raw, err := composeRaw(kind, "", "", payload)
	if err != nil {
		return err
	}
	return b.shipRaw(raw, nil, classifyKind(kind))
}

// EmitRawTo sends an unsolicited envelope to a specific app or instance.
func (b *Bus) EmitRawTo(to wire.Recipient, kind string, payload json.RawMessage) error {
	if err := rawRecipientValid(to); err != nil {
		return err
	}
	raw, err := composeRaw(kind, "", "", payload)
	if err != nil {
		return err
	}
	return b.shipRaw(raw, &to, classifyKind(kind))
}
func (b *Bus) shipRaw(raw json.RawMessage, to *wire.Recipient, class wire.Class) error {
	return b.shipRawContext(context.Background(), raw, to, class)
}
func (b *Bus) shipRawContext(ctx context.Context, raw json.RawMessage, to *wire.Recipient, class wire.Class) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) || !utf8.Valid(trimmed) {
		return Errf(ErrBadRequest, "raw frame requires an object")
	}
	msg := wire.EvtAppMsg{T: wire.TEvtAppMsg, Win: b.conn.windowID, Data: raw, To: to}
	frame, err := wire.EncodeEvt(msg)
	if err != nil {
		return err
	}
	if len(frame) > wire.MaxPayload {
		return Errf(ErrBadRequest, "raw frame exceeds size limit")
	}
	return b.conn.writeFrameContext(ctx, wire.Frame{Channel: channelEvent, Flags: wire.FlagEnd, Payload: frame}.WithClass(class))
}
func rawRecipientValid(to wire.Recipient) error {
	if (to.AppID == "") == (to.InstanceID == "") || !utf8.ValidString(to.AppID) || !utf8.ValidString(to.InstanceID) {
		return Errf(ErrBadRequest, "exactly one recipient identity is required")
	}
	return nil
}
func rawSenderMatches(to wire.Recipient, from *wire.Sender) bool {
	if from == nil {
		return false
	}
	if to.InstanceID != "" {
		return from.InstanceID == to.InstanceID
	}
	return from.AppID == to.AppID && (from.InstanceID != "" || to.AppID == "com.wash.router")
}

// RawCall is Call for an opt-in raw JSON endpoint. It returns the full original
// *_ok envelope, including structured domain errors inside it. Only SDK *_err
// replies become Go errors. Replies require the expected attested recipient,
// kind and req_id. Invoke outside SDK callbacks, with a bounded context.
// Cancellation while waiting for write admission leaves the connection intact.
// During an in-flight write it may close the shared connection, joining that
// write before returning; the remote operation outcome may be unknown.
func RawCall(ctx context.Context, b *Bus, to wire.Recipient, kind string, payload json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(kind) > rawRequestKindLimit {
		return nil, Errf(ErrBadRequest, "raw request kind leaves no room for reply suffix")
	}
	if err := rawRecipientValid(to); err != nil {
		return nil, err
	}
	id, err := mintReqID()
	if err != nil {
		return nil, err
	}
	id = rawRequestPrefix + id
	raw, err := composeRaw(kind, "", id, payload)
	if err != nil {
		return nil, err
	}
	e, err := parseRawEnvelope(raw)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.rawEnabled = true
	b.rawExpected[id] = rawExpected{to, kind, e.id}
	b.mu.Unlock()
	ch := b.rawPending.register(id)
	defer func() { b.rawPending.cancel(id); b.mu.Lock(); delete(b.rawExpected, id); b.mu.Unlock() }()
	if err = b.shipRawContext(ctx, raw, &to, wire.ClassInteractive); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.conn.Done():
		return nil, ErrConnClosed
	case reply := <-ch:
		return reply.data, reply.err
	}
}

// dispatchRaw returns true only for selected raw handlers/replies. Legacy
// routes retain their existing any/map behavior. Late raw replies are dropped
// using the reserved request prefix without accumulating tombstones.
func (b *Bus) dispatchRaw(c *Conn, win uint32, raw json.RawMessage, from *wire.Sender) bool {
	b.mu.RLock()
	enabled := b.rawEnabled
	b.mu.RUnlock()
	if !enabled {
		return false
	}
	e, err := parseRawEnvelope(raw)
	b.mu.RLock()
	selected := false
	for _, kind := range e.kinds {
		if _, ok := b.rawHandlers[kind]; ok {
			selected = true
		}
	}
	for _, id := range e.requests {
		if strings.HasPrefix(id, rawRequestPrefix) {
			selected = true
		}
	}
	h, handled := b.rawHandlers[e.kind]
	expected, pending := b.rawExpected[e.reqID]
	b.mu.RUnlock()
	if !selected {
		return false
	}
	if err != nil {
		log.Printf("sdk: rejected raw routing envelope: %v", err)
		return true
	}
	if strings.HasPrefix(e.reqID, rawRequestPrefix) && !pending && (!handled || strings.HasSuffix(e.kind, "_ok") || strings.HasSuffix(e.kind, "_err")) {
		return true
	}
	if pending {
		if !rawSenderMatches(expected.recipient, from) {
			return true
		}
		reply := rawReply{data: append(json.RawMessage(nil), raw...)}
		if (e.kind != expected.kind+"_ok" && e.kind != expected.kind+"_err") || e.id != expected.id {
			reply.err = Errf(ErrBadRequest, "raw reply correlation mismatch")
		}
		if reply.err == nil && e.kind == expected.kind+"_err" {
			var code, msg string
			if e.duplicate || json.Unmarshal(e.fields["code"], &code) != nil || code == "" || json.Unmarshal(e.fields["msg"], &msg) != nil {
				reply.err = Errf(ErrBadRequest, "invalid raw transport error")
			} else {
				reply.err = Err{Code: code, Msg: msg}
			}
		}
		b.rawPending.resolve(e.reqID, reply)
		return true
	}
	if !handled {
		return false
	}
	if h.from != (from != nil) {
		return true
	}
	response, callErr := h.fn(c, e.id, append(json.RawMessage(nil), raw...), from)
	if h.void {
		if callErr != nil {
			log.Printf("sdk: raw void handler %s failed: %v", e.kind, callErr)
		}
		return true
	}
	replyKind := e.kind + "_ok"
	if callErr != nil {
		replyKind = e.kind + "_err"
		response, _ = json.Marshal(map[string]string{"code": codeOf(callErr), "msg": msgOf(callErr)})
	}
	out, encodeErr := composeRaw(replyKind, e.id, e.reqID, response)
	if encodeErr == nil {
		replyInfo, parseErr := parseRawEnvelope(out)
		if parseErr != nil || replyInfo.id != e.id {
			encodeErr = Errf(ErrBadRequest, "reply id collision")
		}
	}
	if encodeErr != nil {
		out, encodeErr = composeRaw(e.kind+"_err", e.id, e.reqID, json.RawMessage(`{"code":"internal","msg":"invalid raw handler response"}`))
		if encodeErr != nil {
			log.Printf("sdk: raw fallback reply composition failed: %v", encodeErr)
			return true
		}
	}
	var to *wire.Recipient
	if from != nil {
		if from.InstanceID != "" {
			to = &wire.Recipient{InstanceID: from.InstanceID}
		} else {
			to = &wire.Recipient{AppID: from.AppID}
		}
	}
	if err = b.shipRaw(out, to, wire.ClassInteractive); err != nil {
		log.Printf("sdk: raw reply delivery failed: %v", err)
	}
	return true
}
