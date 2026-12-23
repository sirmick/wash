package sourcegraphd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	p "github.com/sirmick/wash/internal/sourceproto"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type pendingCall struct {
	operation string
	result    chan p.Frame
	callbacks map[string]bool
}
type child struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[string]*pendingCall
	done    chan struct{}
	once    sync.Once
	binding p.Binding
	open    func(context.Context, p.Binding, p.Location) (string, *p.APIError)
}

// ResolveWorker chooses one executable. A chosen binary failing startup is final.
func ResolveWorker(override string) (string, error) {
	if override != "" {
		if !filepath.IsAbs(override) {
			return "", fmt.Errorf("worker override must be absolute")
		}
		return override, nil
	}
	self, e := os.Executable()
	if e != nil {
		return "", e
	}
	self, e = filepath.EvalSymlinks(self)
	if e != nil {
		return "", e
	}
	dir := filepath.Dir(self)
	for _, path := range []string{filepath.Join(dir, "codeindex"), filepath.Join(filepath.Dir(dir), "codeindex")} {
		st, e := os.Stat(path)
		if e == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return path, nil
		}
	}
	return exec.LookPath("codeindex")
}
func (m *Manager) childFor(b p.Binding, w *workerSlot) (*child, error) {
	w.init.Lock()
	defer w.init.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("service closed")
	}
	c := w.child
	m.mu.Unlock()
	if c != nil {
		return c, nil
	}
	path, e := ResolveWorker(m.opts.WorkerPath)
	if e != nil {
		return nil, e
	}
	c, e = startChild(path, b, func(ctx context.Context, b p.Binding, l p.Location) (string, *p.APIError) {
		if m.opts.NativeOpen == nil {
			return "", api("host_unavailable", "native adapter unavailable")
		}
		return m.opts.NativeOpen(ctx, m.opts.Bus, b, l)
	})
	if e != nil {
		return nil, e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		c.Close()
		return nil, fmt.Errorf("service closed")
	}
	w.child = c
	return c, nil
}
func startChild(path string, b p.Binding, open func(context.Context, p.Binding, p.Location) (string, *p.APIError)) (*child, error) {
	args := []string{"serve", "--worker", "--root", b.Root, "--index", b.Index}
	args = append(args, "--read-only="+strconv.FormatBool(b.ReadOnly))
	cmd := exec.Command(path, args...)
	cmd.Env = workerEnvironment(os.Environ())
	input, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	output, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	stderr, e := cmd.StderrPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	c := &child{cmd: cmd, input: input, pending: map[string]*pendingCall{}, done: make(chan struct{}), binding: b, open: open}
	// Drain diagnostics without retaining or logging potentially sensitive source.
	go func() { _, _ = io.Copy(io.Discard, stderr) }()
	reader := bufio.NewReader(output)
	hello := make(chan error, 1)
	go func() {
		e := c.send(p.Hello())
		if e == nil {
			var f p.Frame
			f, e = p.ReadFrame(reader)
			if e == nil {
				e = f.ValidateHello()
			}
		}
		hello <- e
	}()
	select {
	case e = <-hello:
	case <-time.After(5 * time.Second):
		e = fmt.Errorf("worker handshake timeout")
	}
	if e != nil {
		c.Close()
		_ = cmd.Wait()
		return nil, e
	}
	go c.read(reader)
	go func() { _ = cmd.Wait(); c.fail() }()
	return c, nil
}
func workerEnvironment(env []string) []string {
	out := make([]string, 0, len(env))
	for _, s := range env {
		if len(s) >= 12 && s[:12] == "WASH_SOURCE_" {
			continue
		}
		out = append(out, s)
	}
	return out
}
func (c *child) send(f p.Frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return p.WriteFrame(c.input, f)
}
func (c *child) fail() {
	c.once.Do(func() {
		close(c.done)
		_ = c.input.Close()
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	})
}
func (c *child) Close() {
	if c != nil {
		c.fail()
	}
}
func (c *child) read(r *bufio.Reader) {
	defer c.fail()
	for {
		f, e := p.ReadFrame(r)
		if e != nil {
			return
		}
		c.mu.Lock()
		pending := c.pending[f.ID]
		if pending == nil {
			c.mu.Unlock()
			return
		}
		switch f.Type {
		case "result":
			delete(c.pending, f.ID)
			pending.result <- f
			c.mu.Unlock()
		case "host_open":
			if pending.operation != "open" || f.Location == nil || pending.callbacks[f.CallbackID] {
				c.mu.Unlock()
				return
			}
			pending.callbacks[f.CallbackID] = true
			c.mu.Unlock()
			go c.callback(f)
		default:
			c.mu.Unlock()
			return
		}
	}
}
func (c *child) callback(f p.Frame) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, e := c.open(ctx, c.binding, *f.Location)
	if err := c.send(p.Frame{V: p.Version, Type: "host_result", CallbackID: f.CallbackID, State: state, Error: e}); err != nil {
		c.fail()
	}
}
func (c *child) Call(ctx context.Context, id, op string, args json.RawMessage) (json.RawMessage, *p.APIError, error) {
	pending := &pendingCall{operation: op, result: make(chan p.Frame, 1), callbacks: map[string]bool{}}
	c.mu.Lock()
	c.pending[id] = pending
	c.mu.Unlock()
	if e := c.send(p.Frame{V: p.Version, Type: "call", ID: id, Operation: op, Arguments: args}); e != nil {
		c.fail()
		return nil, nil, e
	}
	cancelled := ctx.Done()
	for {
		select {
		case f := <-pending.result:
			return f.Result, f.Error, nil
		case <-cancelled:
			cancelled = nil
			if e := c.send(p.Frame{V: p.Version, Type: "cancel", ID: id}); e != nil {
				c.fail()
			}
		case <-c.done:
			select {
			case f := <-pending.result:
				return f.Result, f.Error, nil
			default:
				return nil, nil, fmt.Errorf("worker disconnected")
			}
		}
	}
}
