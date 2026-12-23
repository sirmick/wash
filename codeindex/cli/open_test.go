package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/cli/clitest"
	"github.com/sirmick/wash/codeindex/model"
)

func TestDirectoryFlags(t *testing.T) {
	for _, p := range []string{".", "src/sub", "raw\xff"} {
		called := false
		factory := func(context.Context, cli.Config) (model.Operations, func() error, error) {
			return &clitest.Fake{Call: func(_ context.Context, n string, v any) (any, error) {
				called = true
				r := v.(model.OpenRequest)
				if n != "open" || r.Directory == nil || string(*r.Directory) != p {
					t.Fatalf("lost selector: %+v", r)
				}
				return model.OpenResult{Location: model.Location{Path: *r.Directory, Kind: model.Directory}}, nil
			}}, nil, nil
		}
		var out, err bytes.Buffer
		if code := cli.Run(context.Background(), []string{"open", "--root=/repo", "--directory", p}, strings.NewReader(""), &out, &err, factory); code != 0 || !called {
			t.Fatalf("%d %s", code, err.String())
		}
	}
}
func TestDirectoryIngressAndSchema(t *testing.T) {
	fake := &clitest.Fake{Call: func(context.Context, string, any) (any, error) {
		t.Fatal("invalid selector dispatched")
		return nil, nil
	}}
	for _, raw := range []string{`{"id":"x","directory":"."}`, `{"id":"","directory":"."}`, `{"directory":null}`, `{"directory":"./src"}`, `{"directory":".","unknown":1}`, `{"directory":".","directory":"src"}`} {
		if _, e := cli.Execute(context.Background(), fake, "/repo", "open", []byte(raw), false); e == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	s := cli.Schema(model.OpenRequest{})
	if len(s["oneOf"].([]any)) != 2 {
		t.Fatal(s)
	}
	props := s["properties"].(map[string]any)
	b, e := json.Marshal(props["directory"])
	if e != nil || !bytes.Contains(b, []byte(`"base64"`)) || !bytes.Contains(b, []byte(`"string"`)) {
		t.Fatalf("lossy schema %s %v", b, e)
	}
}
