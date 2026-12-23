package sdk

import (
	"context"
	"sync"

	"github.com/sirmick/wash/pkg/wire"
)

// writeFrame gives every SDK writer the same admission gate. RawCall can then
// cancel while waiting without starting a transport write or disturbing the
// unrelated writer holding the connection. StreamTransport's internal mutex
// alone cannot offer context-aware admission.
func (c *Conn) writeFrame(f wire.Frame) error { return c.writeFrameContext(context.Background(), f) }

func (c *Conn) writeFrameContext(ctx context.Context, f wire.Frame) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writeGateOnce.Do(func() { c.writeGate = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return ErrConnClosed
	case c.writeGate <- struct{}{}:
	}
	defer func() { <-c.writeGate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-c.done:
		return ErrConnClosed
	default:
	}
	if ctx.Done() == nil {
		return c.transport.WriteFrame(f)
	}

	// The calling goroutine performs the write itself; it cannot return with a
	// stranded writer. Cancellation closes the owned connection to interrupt
	// an in-flight write, including a partial frame, then the callback is joined.
	// The transport supplied to ConnectWith must release I/O on Close.
	var mu sync.Mutex
	started, finished := false, false
	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		if started && !finished {
			_ = c.Close()
		}
		mu.Unlock()
		close(canceled)
	})
	join := func() {
		if !stop() {
			<-canceled
		}
	}
	mu.Lock()
	if err := ctx.Err(); err != nil {
		finished = true
		mu.Unlock()
		join()
		return err
	}
	started = true
	mu.Unlock()
	err := c.transport.WriteFrame(f)
	mu.Lock()
	finished = true
	mu.Unlock()
	join()
	if cancelErr := ctx.Err(); cancelErr != nil {
		return cancelErr
	}
	return err
}
