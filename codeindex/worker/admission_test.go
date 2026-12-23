package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/sirmick/wash/codeindex/cli/clitest"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
)

func TestWriterAdmissionAndEOF(t *testing.T) {
	in, client := io.Pipe()
	reader, out := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered := make(chan struct{})
	released := make(chan struct{})
	closed := make(chan struct{})
	done := make(chan error, 1)
	fake := &clitest.Fake{Call: func(ctx context.Context, name string, _ any) (any, error) {
		if name == "scan" {
			close(entered)
			select {
			case <-released:
				return model.ScanResult{}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return model.StatusResult{}, nil
	}}
	go func() {
		done <- serve(ctx, in, out, Options{Root: "/root"}, func(model.HostOpener) (model.Operations, func() error, error) {
			return fake, func() error { close(closed); return nil }, nil
		})
	}()
	defer reader.Close()
	defer client.Close()
	r := bufio.NewReader(reader)
	read := func() hostproto.Frame {
		t.Helper()
		f, e := hostproto.ReadFrame(r)
		if e != nil {
			t.Fatal(e)
		}
		return f
	}
	send := func(f hostproto.Frame) {
		t.Helper()
		if e := hostproto.WriteFrame(client, f); e != nil {
			t.Fatal(e)
		}
	}
	if err := read().ValidateHello(); err != nil {
		t.Fatal(err)
	}
	send(hostproto.Hello())
	send(hostproto.Frame{V: 1, Type: "call", ID: "first", Operation: "scan", Arguments: json.RawMessage(`{}`)})
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	send(hostproto.Frame{V: 1, Type: "call", ID: "second", Operation: "scan", Arguments: json.RawMessage(`{}`)})
	f := read()
	if f.ID != "second" || f.Error == nil || f.Error.Code != "busy" {
		t.Fatal(f)
	}
	close(released)
	f = read()
	if f.ID != "first" || f.Error != nil {
		t.Fatal(f)
	}
	client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("worker did not exit")
	}
	select {
	case <-closed:
	default:
		t.Fatal("engine not closed")
	}
}
