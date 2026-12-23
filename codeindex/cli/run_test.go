package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/cli/clitest"
	"github.com/sirmick/wash/codeindex/model"
)

func TestCLIOrderAndFactory(t *testing.T) {
	for _, args := range [][]string{{"search", "foo.bar fmt::runtime", "--root", "/repo", "--index", "/indexes/repo"}, {"--root", "/repo", "search", "--index=/indexes/repo", "foo.bar fmt::runtime", "--json"}} {
		var out, stderr bytes.Buffer
		closed := false
		factory := func(c context.Context, cfg cli.Config) (model.Operations, func() error, error) {
			if cfg.Root != "/repo" || cfg.Index != "/indexes/repo" {
				t.Fatal(cfg)
			}
			return &clitest.Fake{Call: func(_ context.Context, n string, r any) (any, error) {
				s := r.(model.SearchRequest)
				if n != "search" || s.Text != "foo.bar fmt::runtime" || s.Root != "/repo" || s.Limit != 0 {
					t.Fatal(r)
				}
				return model.SearchResult{Hits: []model.SearchHit{{Excerpt: model.Text("readable")}, {Excerpt: model.Text{255}}}}, nil
			}}, func() error { closed = true; return nil }, nil
		}
		if code := cli.Run(context.Background(), args, strings.NewReader(""), &out, &stderr, factory); code != 0 {
			t.Fatal(code, stderr.String())
		}
		if !closed {
			t.Fatal("not closed")
		}
		if !strings.Contains(out.String(), `"excerpt":"readable"`) || !strings.Contains(out.String(), `"base64":"/w=="`) {
			t.Fatal(out.String())
		}
	}
}
func TestStrictIngress(t *testing.T) {
	fake := &clitest.Fake{Call: func(context.Context, string, any) (any, error) {
		t.Fatal("invalid request reached operations")
		return nil, nil
	}}
	cases := []struct {
		name, raw string
		ro        bool
	}{
		{"search", `{"unknown":1}`, false}, {"search", `{"Text":"x"}`, false}, {"search", `{"text":null}`, false}, {"search", `{"text":"x","text":"y"}`, false}, {"search", `{} {}`, false}, {"search", `[]`, false},
		{"search", `{"root":"/other"}`, false}, {"search", `{"limit":501}`, false}, {"search", `{"limit":-1}`, false}, {"search", `{"cursor":"abc"}`, false}, {"search", `{"path_prefix":{"base64":"!"}}`, false},
		{"inspect", `{"id":"x","max_bytes":1048577}`, false}, {"inspect", `{"id":"x","context_lines":1001}`, false}, {"inspect", `{}`, false}, {"related", `{"id":"x","depth":-1}`, false},
		{"history", `{"enrich":true}`, true}, {"scan", `{}`, true}, {"open", `{"id":"x"}`, true}, {"explain", `{}`, false},
	}
	for _, c := range cases {
		t.Run(c.name+c.raw, func(t *testing.T) {
			if _, err := cli.Execute(context.Background(), fake, "/repo", c.name, []byte(c.raw), c.ro); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
func TestExactHistoricalAndErrors(t *testing.T) {
	raw := `{"historical":{"commit":"` + strings.Repeat("a", 40) + `","blob":"` + strings.Repeat("b", 40) + `","parent_ordinal":-1,"side":"after","path":{"base64":"/w=="},"start_byte":7},"revision":"exact","max_bytes":100}`
	fake := &clitest.Fake{Call: func(_ context.Context, _ string, r any) (any, error) {
		q := r.(model.InspectRequest)
		if q.Historical.Path != model.Path(string([]byte{255})) || q.Historical.StartByte != 7 || q.Revision != "exact" || q.Root != "/repo" {
			t.Fatal(q)
		}
		result := clitest.Inspect(model.Text("normal UTF8 λ"))
		result.Historical = q.Historical
		return result, nil
	}}
	var out, stderr bytes.Buffer
	factory := func(context.Context, cli.Config) (model.Operations, func() error, error) { return fake, nil, nil }
	if cli.Run(context.Background(), []string{"inspect", "--root=/repo", "--request=-"}, strings.NewReader(raw), &out, &stderr, factory) != 0 {
		t.Fatal(stderr.String())
	}
	var result model.InspectResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Historical == nil {
		t.Fatal(err, out.String())
	}
	api := &model.APIError{Code: model.StaleRevision, Message: "stale", CurrentRevision: "new"}
	if cli.Error(api) != api || cli.Error(context.Canceled).Code != model.Canceled || cli.Error(errors.New("oops")).Code != model.Internal {
		t.Fatal("error mapping")
	}
}

func TestCLICancellationAndHostUnavailable(t *testing.T) {
	for _, operationError := range []error{context.Canceled, &model.APIError{Code: model.HostUnavailable, Message: "host unavailable"}} {
		fake := &clitest.Fake{Call: func(context.Context, string, any) (any, error) { return nil, operationError }}
		var out, stderr bytes.Buffer
		code := cli.Run(context.Background(), []string{"open", "file", "--root=/repo"}, strings.NewReader(""), &out, &stderr, func(context.Context, cli.Config) (model.Operations, func() error, error) { return fake, nil, nil })
		if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), string(cli.Error(operationError).Code)) {
			t.Fatal(code, out.String(), stderr.String())
		}
	}
}

func TestSharedRelatedDepth(t *testing.T) {
	calls := 0
	fake := &clitest.Fake{Call: func(_ context.Context, _ string, r any) (any, error) {
		calls++
		if r.(model.RelatedRequest).Depth > model.MaxRelatedDepth {
			t.Fatal(r)
		}
		return model.RelatedResult{}, nil
	}}
	for _, depth := range []int{0, 1, model.MaxRelatedDepth, model.MaxRelatedDepth + 1} {
		_, err := cli.Execute(context.Background(), fake, "/repo", "related", []byte(fmt.Sprintf(`{"id":"node","depth":%d}`, depth)), false)
		if (err != nil) != (depth > model.MaxRelatedDepth) {
			t.Fatalf("depth=%d err=%v", depth, err)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	depth := cli.Schema(&model.RelatedRequest{})["properties"].(map[string]any)["depth"].(map[string]any)
	if depth["minimum"] != 0 || depth["maximum"] != model.MaxRelatedDepth {
		t.Fatal(depth)
	}
}

func TestScanFolder(t *testing.T) {
	factory := func(_ context.Context, c cli.Config) (model.Operations, func() error, error) {
		if c.Root != "/repo" {
			t.Fatal(c)
		}
		return &clitest.Fake{Call: func(_ context.Context, n string, r any) (any, error) {
			if n != "scan" || r.(model.ScanRequest).Root != "/repo" {
				t.Fatal(n, r)
			}
			return model.ScanResult{}, nil
		}}, nil, nil
	}
	var out bytes.Buffer
	if cli.Run(context.Background(), []string{"scan", "/repo", "--verify"}, nil, &out, &out, factory) != 0 {
		t.Fatal(out.String())
	}
}
