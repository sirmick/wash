package hostproto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestFrames(t *testing.T) {
	for _, f := range []Frame{Hello(), {V: 1, Type: "call", ID: "r", Operation: "open", Arguments: json.RawMessage(`{"directory":"."}`)}, {V: 1, Type: "cancel", ID: "r"}, {V: 1, Type: "result", ID: "r", Result: json.RawMessage(`{"revision":"exact","path":{"base64":"/w=="}}`)}, {V: 1, Type: "result", ID: "r", Error: &APIError{Code: "stale_revision", Message: "changed", CurrentRevision: "next"}}, {V: 1, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`{"id":"root"}`), Path: json.RawMessage(`"."`), Kind: "directory", IndexedText: false}}, {V: 1, Type: "host_result", CallbackID: "c", State: "opened"}} {
		var b bytes.Buffer
		if e := WriteFrame(&b, f); e != nil {
			t.Fatal(e)
		}
		got, e := ReadFrame(bufio.NewReader(&b))
		if e != nil {
			t.Fatal(e)
		}
		a, _ := json.Marshal(f)
		z, _ := json.Marshal(got)
		if !bytes.Equal(a, z) {
			t.Fatalf("roundtrip %s != %s", a, z)
		}
	}
	if e := Hello().ValidateHello(); e != nil {
		t.Fatal(e)
	}
	f := Hello()
	f.SchemaHash = "wrong"
	if f.ValidateHello() == nil {
		t.Fatal("accepted incompatible schema")
	}
}
func TestRejectFrames(t *testing.T) {
	for _, s := range []string{`{"v":1,"type":"result","id":"r"}`, `{"v":1,"type":"result","id":"r","result":{},"error":{"code":"busy"}}`, `{"v":1,"type":"cancel","id":"r","operation":"scan"}`, `{"v":1,"type":"cancel","id":"r","extra":1}`, `{"v":1,"type":"cancel","id":"r","id":"s"}`, `{"v":1,"type":"cancel","id":null}`, `{"v":2,"type":"cancel","id":"r"}`} {
		if _, e := DecodeFrame([]byte(s)); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if _, e := ReadFrame(bufio.NewReader(strings.NewReader(strings.Repeat("x", MaxFrameBytes+2)))); e == nil {
		t.Fatal("accepted oversized frame")
	}
}

func TestProvisionPolicyRoundTrip(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		in := SDKRequest{Kind: "source_binding_provision", ID: "request", Provision: &ProvisionRequest{Root: "/checkout", OwnerSession: "hosted-before-acp", ReadOnly: readOnly}}
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
		var provision map[string]json.RawMessage
		if err = json.Unmarshal(fields["provision"], &provision); err != nil {
			t.Fatal(err)
		}
		want := []byte("false")
		if readOnly {
			want = []byte("true")
		}
		if !bytes.Equal(provision["read_only"], want) {
			t.Fatalf("policy omitted or changed: %s", b)
		}
		var out SDKRequest
		if err = json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		if out.Provision == nil || *out.Provision != *in.Provision {
			t.Fatalf("provision changed: %+v", out.Provision)
		}
	}
	binding := Binding{NativeContext: json.RawMessage(`"router-lifetime-context"`)}
	b, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	var out Binding
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.NativeContext, binding.NativeContext) {
		t.Fatalf("native context changed: %s", b)
	}
}
