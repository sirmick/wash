package hostproto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"reflect"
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
	binding := Binding{NativeContext: "router-lifetime-context"}
	b, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	var out Binding
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.NativeContext != binding.NativeContext {
		t.Fatalf("native context changed: %s", b)
	}
}

func TestNestedEnvelopeRejections(t *testing.T) {
	errors := []string{
		`{}`, `{"code":"busy","message":"x"}`, `{"code":"busy","code":"internal","message":"x","retryable":false}`,
		`{"code":null,"message":null,"retryable":null}`, `{"code":"busy","message":"x","retryable":null}`,
		`{"code":"busy","message":"x","retryable":false,"current_revision":null}`,
		`{"code":"busy","message":"x","retryable":false,"extra":1}`,
		`{"Code":"busy","message":"x","retryable":false}`,
		`{"code":"","message":"x","retryable":false}`, `{"code":"busy","message":"","retryable":false}`,
	}
	for _, raw := range errors {
		for _, prefix := range []string{`{"v":1,"type":"result","id":"r","error":`, `{"v":1,"type":"host_result","callback_id":"c","error":`} {
			if _, err := DecodeFrame([]byte(prefix + raw + `}`)); err == nil {
				t.Errorf("accepted nested error %s", raw)
			}
		}
	}
	for _, raw := range []string{
		`{}`, `{"root":null,"path":null}`, `{"root":{},"path":null}`, `{"root":null,"path":"a"}`,
		`{"root":{}}`, `{"path":"a"}`, `{"root":{},"path":"a","path":"b"}`,
		`{"root":{},"path":"a","extra":true}`, `{"root":{},"path":"a","indexed_text":null}`,
		`{"root":{},"path":"a","range":null}`, `{"root":{},"path":"a","kind":"symlink"}`,
		`{"root":{},"path":".","kind":"directory","indexed_text":true}`,
		`{"root":{},"path":".","kind":"directory","content":"hash"}`,
	} {
		if _, err := DecodeFrame([]byte(`{"v":1,"type":"host_open","id":"r","callback_id":"c","location":` + raw + `}`)); err == nil {
			t.Errorf("accepted location %s", raw)
		}
	}
}

func TestTypedWriterValidation(t *testing.T) {
	for _, f := range []Frame{
		{V: 1, Type: "result", ID: "r", Error: &APIError{}},
		{V: 1, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{}},
		{V: 1, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`null`), Path: json.RawMessage(`"a"`)}},
		{V: 1, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`{}`), Path: json.RawMessage(`null`)}},
		{V: 1, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`{}`), Path: json.RawMessage(`"."`), Kind: "directory", IndexedText: true}},
	} {
		if err := f.Validate(); err == nil {
			t.Errorf("Validate accepted %+v", f)
		}
		var b bytes.Buffer
		if err := WriteFrame(&b, f); err == nil || b.Len() != 0 {
			t.Fatalf("writer emitted malformed frame: %s, %v", b.Bytes(), err)
		}
	}
}

func TestOpaquePayloadValues(t *testing.T) {
	raw := json.RawMessage(`{ "coverage": null, "nested": {"nil": null}, "source": "<x> literal {\\\"code\\\":null}", "path": {"base64":"/w=="}, "n": 1e0 }`)
	for _, f := range []Frame{{V: 1, Type: "result", ID: "r", Result: raw}, {V: 1, Type: "call", ID: "r", Operation: "search", Arguments: raw}} {
		if err := f.Validate(); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := WriteFrame(&b, f); err != nil {
			t.Fatal(err)
		}
		got, err := ReadFrame(bufio.NewReader(&b))
		if err != nil {
			t.Fatal(err)
		}
		payload := got.Result
		if f.Type == "call" {
			payload = got.Arguments
		}
		var wantValue, gotValue any
		if err = json.Unmarshal(raw, &wantValue); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(payload, &gotValue); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(wantValue, gotValue) {
			t.Fatalf("JSON values changed: %s -> %s", raw, payload)
		}
	}
	for _, raw := range []string{
		`{"v":1,"type":"result","id":"r","error":{"code":"stale_revision","message":"changed","retryable":false,"current_revision":"rev"}}`,
		`{"v":1,"type":"host_open","id":"r","callback_id":"c","location":{"root":{"id":"physical","host":"local","absolute_path":"/checkout"},"path":".","kind":"directory"}}`,
	} {
		f, err := DecodeFrame([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err = WriteFrame(&b, f); err != nil {
			t.Fatal(err)
		}
		got, err := ReadFrame(bufio.NewReader(&b))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f, got) {
			t.Fatalf("typed roundtrip changed: %+v", got)
		}
	}
}

func TestInvalidUTF8NeverEmitted(t *testing.T) {
	badString := json.RawMessage{'"', 0xff, '"'}
	badObject := append([]byte(`{"source":`), badString...)
	badObject = append(badObject, '}')
	cases := map[string]Frame{
		"result":         {V: Version, Type: "result", ID: "r", Result: badObject},
		"arguments":      {V: Version, Type: "call", ID: "r", Operation: "search", Arguments: badObject},
		"location root":  {V: Version, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: badObject, Path: json.RawMessage(`"a.go"`)}},
		"location path":  {V: Version, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`{}`), Path: badString}},
		"location range": {V: Version, Type: "host_open", ID: "r", CallbackID: "c", Location: &Location{Root: json.RawMessage(`{}`), Path: json.RawMessage(`"a.go"`), Range: badObject}},
	}
	for name, frame := range cases {
		t.Run(name, func(t *testing.T) {
			if err := frame.Validate(); err == nil {
				t.Fatal("Validate accepted invalid UTF-8")
			}
			var output bytes.Buffer
			if err := WriteFrame(&output, frame); err == nil || output.Len() != 0 {
				t.Fatalf("invalid frame emitted: err=%v bytes=%q", err, output.Bytes())
			}
		})
	}
	valid := Frame{V: Version, Type: "result", ID: "r", Result: json.RawMessage(`{"source":{"base64":"/w=="},"rows":null,"text":"λ"}`)}
	var output bytes.Buffer
	if err := WriteFrame(&output, valid); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeFrame(bytes.TrimSuffix(output.Bytes(), []byte{'\n'}))
	if err != nil {
		t.Fatal(err)
	}
	var before, after any
	if err := json.Unmarshal(valid.Result, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got.Result, &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("lossless tagged bytes or opaque null changed")
	}
}
