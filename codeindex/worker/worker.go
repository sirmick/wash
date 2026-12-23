// Package worker runs the private, fixed-binding Source pipe executor.
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/engine"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
)

type Options struct {
	Root, Index string
	ReadOnly    bool
}
type callKey struct{}
type pending struct {
	id     string
	result chan hostproto.Frame
}
type server struct {
	ctx       context.Context
	cancel    context.CancelFunc
	out       io.Writer
	writes    sync.Mutex
	mu        sync.Mutex
	calls     map[string]context.CancelFunc
	callbacks map[string]pending
	reads     int
	writer    bool
	next      atomic.Uint64
	wg        sync.WaitGroup
}

// Serve owns the pipes and closes them on EOF, cancellation or protocol failure.
// The caller must supply closable pipes, not an uninterruptible generic reader.
func Serve(ctx context.Context, in io.ReadCloser, out io.WriteCloser, o Options) error {
	return serve(ctx, in, out, o, func(host model.HostOpener) (model.Operations, func() error, error) {
		e, err := engine.New(engine.Options{Root: o.Root, Index: o.Index, Host: host})
		if err != nil {
			return nil, nil, err
		}
		return e, e.Close, nil
	})
}
func serve(ctx context.Context, in io.ReadCloser, out io.WriteCloser, o Options, factory func(model.HostOpener) (model.Operations, func() error, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{ctx: ctx, cancel: cancel, out: out, calls: map[string]context.CancelFunc{}, callbacks: map[string]pending{}}
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-ctx.Done():
			in.Close()
			out.Close()
		case <-closed:
		}
	}()
	defer func() { cancel(); in.Close(); out.Close(); s.wg.Wait() }()
	if err := s.send(hostproto.Hello()); err != nil {
		return err
	}
	reader := bufio.NewReader(in)
	hello, err := hostproto.ReadFrame(reader)
	if err != nil {
		return err
	}
	if err = hello.ValidateHello(); err != nil {
		return err
	}
	e, closeEngine, err := factory(s)
	if err != nil {
		return err
	}
	defer func() { cancel(); s.wg.Wait(); closeEngine() }()
	// Keep the input loop responsive to EOF/cancel even when the host stops
	// draining busy replies. At most one rejected-call reply may wait in memory.
	rejections := make(chan hostproto.Frame, 1)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-rejections:
				if s.send(f) != nil {
					s.cancel()
					return
				}
			}
		}
	}()

	for {
		f, err := hostproto.ReadFrame(reader)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch f.Type {
		case "call":
			mutation := f.Operation == "scan"
			if f.Operation == "history" {
				var r struct {
					Enrich bool `json:"enrich"`
				}
				_ = json.Unmarshal(f.Arguments, &r)
				mutation = r.Enrich
			}
			s.mu.Lock()
			if _, exists := s.calls[f.ID]; exists {
				s.mu.Unlock()
				return fmt.Errorf("duplicate active call id")
			}
			if (mutation && s.writer) || (!mutation && s.reads >= 2) {
				s.mu.Unlock()
				select {
				case rejections <- hostproto.Frame{V: 1, Type: "result", ID: f.ID, Error: &hostproto.APIError{Code: "busy", Message: "worker admission limit", Retryable: true}}:
				default:
					return fmt.Errorf("worker reply backpressure limit")
				}
				continue
			}
			if mutation {
				s.writer = true
			} else {
				s.reads++
			}
			callctx, stop := context.WithCancel(context.WithValue(ctx, callKey{}, f.ID))
			s.calls[f.ID] = stop
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer stop()
				callctx = model.WithProgress(callctx, func(p model.Progress) {
					if b, e := json.Marshal(p); e == nil {
						if s.send(hostproto.Frame{V: 1, Type: "progress", ID: f.ID, Result: b}) != nil {
							s.cancel()
						}
					}
				})
				result, err := cli.Execute(callctx, e, o.Root, f.Operation, f.Arguments, o.ReadOnly)
				reply := hostproto.Frame{V: 1, Type: "result", ID: f.ID}
				if err == nil {
					reply.Result, err = json.Marshal(result)
				}
				if err != nil {
					api := cli.Error(err)
					reply.Error = &hostproto.APIError{Code: string(api.Code), Message: api.Message, Retryable: api.Retryable, CurrentRevision: string(api.CurrentRevision)}
				}
				// Reserve the output pipe before releasing admission, so a
				// blocked reader cannot accumulate unbounded waiting replies.
				// Retire the ID before the host can observe the result.
				s.writes.Lock()
				defer s.writes.Unlock()
				s.mu.Lock()
				delete(s.calls, f.ID)
				if mutation {
					s.writer = false
				} else {
					s.reads--
				}
				s.mu.Unlock()
				if err = s.sendLocked(reply); err != nil {
					s.cancel()
				}
			}()
		case "cancel":
			s.mu.Lock()
			stop := s.calls[f.ID]
			s.mu.Unlock()
			if stop != nil {
				stop()
			}
		case "host_result":
			s.mu.Lock()
			p, ok := s.callbacks[f.CallbackID]
			if ok {
				delete(s.callbacks, f.CallbackID)
			}
			_, active := s.calls[p.id]
			s.mu.Unlock()
			if !ok || !active {
				return fmt.Errorf("unsolicited or stale host result")
			}
			p.result <- f
		default:
			return fmt.Errorf("unexpected worker input frame: %s", f.Type)
		}
	}
}
func (s *server) send(f hostproto.Frame) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	return s.sendLocked(f)
}
func (s *server) sendLocked(f hostproto.Frame) error {
	err := hostproto.WriteFrame(s.out, f)
	// Oversized successful payloads become explicit errors; never truncate JSON.
	if err != nil && f.Type == "result" && f.Error == nil {
		b, e := json.Marshal(f)
		if e == nil && len(b) > hostproto.MaxFrameBytes {
			return hostproto.WriteFrame(s.out, hostproto.Frame{V: 1, Type: "result", ID: f.ID, Error: &hostproto.APIError{Code: "resource_exhausted", Message: "operation result exceeds frame limit"}})
		}
	}
	return err
}
func (s *server) Open(ctx context.Context, l model.Location) (model.OpenState, error) {
	id, ok := ctx.Value(callKey{}).(string)
	if !ok {
		return "", &model.APIError{Code: model.HostUnavailable, Message: "open has no authorized call"}
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	var loc hostproto.Location
	if err = json.Unmarshal(raw, &loc); err != nil {
		return "", err
	}
	callback := fmt.Sprintf("o%d", s.next.Add(1))
	p := pending{id: id, result: make(chan hostproto.Frame, 1)}
	s.mu.Lock()
	s.callbacks[callback] = p
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.callbacks, callback); s.mu.Unlock() }()
	if err = s.send(hostproto.Frame{V: 1, Type: "host_open", ID: id, CallbackID: callback, Location: &loc}); err != nil {
		s.cancel()
		return "", err
	}
	select {
	case f := <-p.result:
		if f.Error != nil {
			return "", &model.APIError{Code: model.ErrorCode(f.Error.Code), Message: f.Error.Message, Retryable: f.Error.Retryable, CurrentRevision: model.Revision(f.Error.CurrentRevision)}
		}
		return model.OpenState(f.State), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
