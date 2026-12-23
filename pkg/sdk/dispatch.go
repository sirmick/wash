package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/sirmick/wash/pkg/wire"
)

// Run is the Tier-2 event loop: reads frames from the router and
// dispatches them to AppDef callbacks. Returns when the transport
// closes (ErrConnClosed) or ctx cancels.
func (c *Conn) Run(ctx context.Context) error {
	defer c.Close()
	err := wire.ReadLoop(ctx, c.transport, c.dispatch)
	if err == nil {
		return ErrConnClosed
	}
	return err
}

func (c *Conn) dispatch(f wire.Frame) error {
	switch f.Channel {
	case channelControl:
		return c.dispatchCtrl(f.Payload)
	case channelEvent:
		return c.dispatchEvt(f.Payload)
	}
	// Channel ≥ 2: raw bytes for a dynamic channel.
	rc := c.lookupChannel(f.Channel)
	if rc == nil {
		// Bytes for a channel we no longer track — drop. Happens
		// briefly between local Close and the router's ChannelClosed,
		// so log only the first drop per channel id.
		c.droppedMu.Lock()
		if c.droppedChans == nil {
			c.droppedChans = map[uint32]bool{}
		}
		first := !c.droppedChans[f.Channel]
		c.droppedChans[f.Channel] = true
		c.droppedMu.Unlock()
		if first {
			log.Printf("sdk: dropping bytes for untracked channel %d (len=%d)", f.Channel, len(f.Payload))
		}
		return nil
	}
	// Copy the payload — the frame's buffer may be reused on the
	// next read.
	b := make([]byte, len(f.Payload))
	copy(b, f.Payload)
	rc.deliver(b)
	return nil
}

func (c *Conn) dispatchCtrl(payload []byte) error {
	msg, err := wire.DecodeCtrl(payload)
	if err != nil {
		return fmt.Errorf("ctrl decode: %w", err)
	}
	switch m := msg.(type) {
	case wire.ChannelOpened:
		rc := newRawChannel(m.ChannelID, c)
		c.registerChannel(rc)
		if !c.resolveOpen(m.ReqID, openResult{ch: rc}) {
			// Open was abandoned (ctx cancelled). Release the id.
			c.removeChannel(m.ChannelID)
			_ = c.writeCtrl(wire.NewChannelClose(m.ChannelID))
		}
		return nil
	case wire.ChannelOpenErr:
		c.resolveOpen(m.ReqID, openResult{err: channelOpenErrFromMsg(m)})
		return nil
	case wire.ChannelClosed:
		rc := c.lookupChannel(m.ChannelID)
		if rc != nil {
			c.removeChannel(m.ChannelID)
			rc.teardown(fmt.Errorf("router closed channel: %s", m.Reason))
		}
		return nil
	case wire.Error:
		return fmt.Errorf("router error: %s (%s)", m.Msg, m.Code)
	}
	// Anything else on app-side channel 0 post-handshake is a
	// surprise; ignore to keep forward compat with additive changes.
	return nil
}

func (c *Conn) dispatchEvt(payload []byte) error {
	t, err := wire.PeekEvtType(payload)
	if err != nil {
		return fmt.Errorf("evt peek: %w", err)
	}
	switch t {
	case wire.TEvtWindowMapped:
		var m wire.EvtWindowMapped
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnMapped != nil {
			c.def.OnMapped(c, m.Win)
		}
	case wire.TEvtWindowFocus:
		var m wire.EvtWindowFocus
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnFocus != nil {
			c.def.OnFocus(c, m.Win)
		}
	case wire.TEvtWindowUnfocus:
		var m wire.EvtWindowUnfocus
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnUnfocus != nil {
			c.def.OnUnfocus(c, m.Win)
		}
	case wire.TEvtWindowResize:
		var m wire.EvtWindowResize
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnResize != nil {
			c.def.OnResize(c, m.Win, m.W, m.H)
		}
	case wire.TEvtWindowState:
		var m wire.EvtWindowState
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnState != nil {
			c.def.OnState(c, m.Win, m.State)
		}
	case wire.TEvtWindowCloseRequested:
		var m wire.EvtWindowCloseRequested
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		allow := true
		if c.def.OnCloseRequested != nil {
			allow = c.def.OnCloseRequested(c, m.Win)
		}
		return c.ConfirmClose(m.Win, allow)
	case wire.TEvtWindowCreated:
		var m wire.EvtWindowCreated
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveWindowCreate(m.ReqID, m.Win, nil)
	case wire.TEvtWindowCreateErr:
		var m wire.EvtWindowCreateErr
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveWindowCreate(m.ReqID, 0, windowCreateErrFromMsg(m))
	case wire.TEvtAppMsg:
		var m wire.EvtAppMsg
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.rawAppMsg != nil && c.rawAppMsg(c, m.Win, m.Data, m.From) {
			return nil
		}
		// Decode the opaque payload into a generic Go value. For app
		// messages whose data is a JSON object this is map[string]any
		// — the natural shape every Bus / OnAppMsg consumer expects.
		// Bare arrays / scalars come through as []any / string / etc.
		var data any
		if len(m.Data) > 0 {
			if err := json.Unmarshal(m.Data, &data); err != nil {
				return fmt.Errorf("app_msg data decode: %w", err)
			}
		}
		// Intercept wash-priv replies that belong to an in-flight
		// PrivRunInlineSync. Other priv messages and all non-priv
		// senders fall through to the user's callbacks.
		if m.From != nil && m.From.AppID == "com.wash.priv" {
			if c.tryConsumePrivReply(data) {
				return nil
			}
		}
		if m.From != nil && c.def.OnAppMsgFrom != nil {
			c.def.OnAppMsgFrom(c, m.Win, data, *m.From)
		} else if c.def.OnAppMsg != nil {
			c.def.OnAppMsg(c, m.Win, data)
		}
	case wire.TEvtInstanceGone:
		var m wire.EvtInstanceGone
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnInstanceGone != nil {
			c.def.OnInstanceGone(c, m.AppID, m.InstanceID)
		}
	case wire.TEvtSpawnOk:
		var m wire.EvtSpawnOk
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		// Prepared spawn replies carry AttachToken; normal spawn
		// replies don't. Dispatch by presence so each capability
		// stays plumbed to its own callback.
		if m.AttachToken != "" {
			if c.def.OnPrepareSpawnResult != nil {
				c.def.OnPrepareSpawnResult(c, m.ReqID, m.InstanceID, m.AttachToken, m.Binary, nil)
			}
		} else if m.Tag != 0 && c.def.OnTaggedSpawnResult != nil {
			c.def.OnTaggedSpawnResult(c, m.Tag, m.AppID, m.InstanceID, nil)
		} else if c.def.OnSpawnResult != nil {
			c.def.OnSpawnResult(c, m.AppID, m.InstanceID, nil)
		}
	case wire.TEvtSpawnErr:
		var m wire.EvtSpawnErr
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		// ReqID non-zero ⇒ this was a prepared-spawn rejection;
		// route to the same callback that handles its Ok variant.
		if m.ReqID != 0 {
			if c.def.OnPrepareSpawnResult != nil {
				c.def.OnPrepareSpawnResult(c, m.ReqID, "", "", "", fmt.Errorf("%s: %s", m.Code, m.Msg))
			}
		} else if m.Tag != 0 && c.def.OnTaggedSpawnResult != nil {
			c.def.OnTaggedSpawnResult(c, m.Tag, m.AppID, "", fmt.Errorf("%s: %s", m.Code, m.Msg))
		} else if c.def.OnSpawnResult != nil {
			c.def.OnSpawnResult(c, m.AppID, "", fmt.Errorf("%s: %s", m.Code, m.Msg))
		}
	case wire.TEvtClipboardData:
		var m wire.EvtClipboardData
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.pendingClipboardGet.resolve(m.ReqID, clipboardResult{mime: m.Mime, data: m.Data})
	case wire.TEvtObserveRequest:
		var m wire.EvtObserveRequest
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.answerObserve(m)
	case wire.TEvtObserveResult:
		var m wire.EvtObserveResult
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.pendingObserve.resolve(m.ReqID, observeResult{obs: m.Observation})
	case wire.TEvtObserveGetErr:
		var m wire.EvtObserveGetErr
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		// One error shape answers both observe.get and observe.roster.
		if !c.pendingObserve.resolve(m.ReqID, observeResult{err: Err{Code: m.Code, Msg: m.Msg}}) {
			c.pendingRoster.resolve(m.ReqID, rosterResult{err: Err{Code: m.Code, Msg: m.Msg}})
		}
	case wire.TEvtObserveRosterResult:
		var m wire.EvtObserveRosterResult
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.pendingRoster.resolve(m.ReqID, rosterResult{roster: Roster{Shells: m.Shells, Instances: m.Instances}})
	case wire.TEvtClipboardChanged:
		var m wire.EvtClipboardChanged
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		if c.def.OnClipboardChanged != nil {
			c.def.OnClipboardChanged(c, m.Mime)
		}
	case wire.TEvtIngressPublished:
		var m wire.EvtIngressPublished
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveIngress(m.ReqID, ingressResult{path: m.Path})
	case wire.TEvtIngressErr:
		var m wire.EvtIngressErr
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveIngress(m.ReqID, ingressResult{err: fmt.Errorf("%s: %s", m.Code, m.Msg)})
	case wire.TEvtAppRestartOk:
		var m wire.EvtAppRestartOk
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveRestart(m.ReqID, restartResult{instanceID: m.InstanceID})
	case wire.TEvtAppRestartErr:
		var m wire.EvtAppRestartErr
		if err := json.Unmarshal(payload, &m); err != nil {
			return err
		}
		c.resolveRestart(m.ReqID, restartResult{err: fmt.Errorf("%s: %s", m.Code, m.Msg)})
	}
	// Unknown event types: ignore for forward compat.
	return nil
}

// resolveRestart hands a result to the RestartApp call waiting on
// reqID, if any. No-op for an unknown/already-resolved req_id.
func (c *Conn) resolveRestart(reqID uint64, r restartResult) {
	c.pendingRestart.resolve(reqID, r)
}

// resolveIngress hands a result to the PublishIngress call waiting on
// reqID, if any. No-op for an unknown/already-resolved req_id.
func (c *Conn) resolveIngress(reqID uint64, r ingressResult) {
	c.pendingIngress.resolve(reqID, r)
}
