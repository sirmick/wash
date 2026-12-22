// Package history reads immutable objects through system Git, without changing a checkout.
package history

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/sirmick/wash/codeindex/model"
)

// Provider is stateless and safe for concurrent requests.
type Provider struct{}

// New constructs a system-Git history reader.
func New() *Provider { return &Provider{} }

var _ model.HistoryProvider = (*Provider)(nil)

func failure(code model.ErrorCode, s string) error { return &model.APIError{Code: code, Message: s} }
func mapped(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return failure(model.Canceled, "Git operation canceled")
	}
	var api *model.APIError
	if errors.As(err, &api) {
		return err
	}
	for _, resource := range []error{syscall.ENOSPC, syscall.EDQUOT, syscall.ENOMEM, syscall.EMFILE, syscall.ENFILE, syscall.EFBIG} {
		if errors.Is(err, resource) {
			return failure(model.ResourceExhausted, "Git operation exhausted local resources")
		}
	}
	return failure(model.IOFailure, "Git object operation failed")
}
func rootOK(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return failure(model.InvalidArgument, "root must be a clean absolute checkout path")
	}
	return nil
}
func command(ctx context.Context, root string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "-C", root, "-c", "core.quotePath=false", "-c", "diff.renames=false", "-c", "protocol.allow=never"}, args...)...)
	// Do not inherit repository redirects, injected config, alternate object stores, or lazy network fetch.
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			c.Env = append(c.Env, e)
		}
	}
	c.Env = append(c.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_GRAFT_FILE=/dev/null", "LC_ALL=C")
	return c
}

// Keep the buffer named: embedding it would promote ReadFrom and allow io.Copy
// in os/exec to bypass Write and its allocation guard.
type capped struct {
	buffer bytes.Buffer
	max    int
	err    error
}

func (b *capped) Write(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(p) > b.max-b.buffer.Len() {
		b.err = failure(model.ResourceExhausted, "Git output exceeds collection resource limit")
		return 0, b.err
	}
	return b.buffer.Write(p)
}
func run(ctx context.Context, root string, args ...string) ([]byte, error) {
	return runLimited(ctx, root, 64<<20, args...)
}
func runLimited(ctx context.Context, root string, limit int, args ...string) ([]byte, error) {
	b := &capped{max: limit}
	c := command(ctx, root, args...)
	c.Stdout = b
	err := c.Run()
	// Wait may prefer a child exit/SIGPIPE over the stdout copy error. Preserve
	// the resource classification; mapped still gives cancellation precedence.
	if b.err != nil {
		return nil, mapped(ctx, b.err)
	}
	if err != nil {
		return nil, mapped(ctx, err)
	}
	return b.buffer.Bytes(), nil
}

// A batch process stays open for the complete collection; framing uses exact sizes.
type batch struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func startBatch(ctx context.Context, root string) (*batch, error) {
	c := command(ctx, root, "cat-file", "--batch")
	in, e := c.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := c.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, e
	}
	if e = c.Start(); e != nil {
		in.Close()
		return nil, e
	}
	return &batch{c, in, bufio.NewReader(out)}, nil
}
func (b *batch) close() { b.in.Close(); b.cmd.Process.Kill(); b.cmd.Wait() }
func (b *batch) object(id string, consume func(string, int64, io.Reader) error) error {
	if _, e := io.WriteString(b.in, id+"\n"); e != nil {
		return e
	}
	line, e := b.out.ReadString('\n')
	if e != nil {
		return e
	}
	f := strings.Fields(line)
	if len(f) == 2 && f[1] == "missing" {
		return failure(model.NotFound, "Git object missing")
	}
	if len(f) != 3 || f[0] != id {
		return fmt.Errorf("invalid batch header")
	}
	size, e := strconv.ParseInt(f[2], 10, 64)
	if e != nil || size < 0 {
		return fmt.Errorf("invalid object size")
	}
	r := &io.LimitedReader{R: b.out, N: size}
	if e = consume(f[1], size, r); e != nil {
		return e
	}
	if r.N != 0 {
		return io.ErrUnexpectedEOF
	}
	v, e := b.out.ReadByte()
	if e != nil || v != '\n' {
		return io.ErrUnexpectedEOF
	}
	return nil
}
func (b *batch) small(id string) (string, []byte, error) {
	return b.smallLimited(id, 16<<20)
}
func (b *batch) smallLimited(id string, limit int) (string, []byte, error) {
	var typ string
	var data []byte
	e := b.object(id, func(t string, n int64, r io.Reader) error {
		typ = t
		if n > int64(limit) {
			return failure(model.ResourceExhausted, "commit exceeds resource limit")
		}
		var e error
		data, e = io.ReadAll(r)
		return e
	})
	return typ, data, e
}
func missing(e error) bool {
	var a *model.APIError
	return errors.As(e, &a) && a.Code == model.NotFound
}
