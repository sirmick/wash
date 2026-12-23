// Package cli provides injectable, engine-independent command adapters.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/sirmick/wash/codeindex/model"
)

var Names = []string{"scan", "status", "overview", "inspect", "search", "related", "history", "open"}

func Request(name string) any {
	switch name {
	case "scan":
		return &model.ScanRequest{}
	case "status":
		return &model.StatusRequest{}
	case "overview":
		return &model.OverviewRequest{}
	case "inspect":
		return &model.InspectRequest{}
	case "search":
		return &model.SearchRequest{}
	case "related":
		return &model.RelatedRequest{}
	case "history":
		return &model.HistoryRequest{}
	case "open":
		return &model.OpenRequest{}
	}
	return nil
}
func invalid(message string) error {
	return &model.APIError{Code: model.InvalidArgument, Message: message}
}

// Error preserves shared errors and maps transport/implementation failures consistently.
func Error(err error) *model.APIError {
	var api *model.APIError
	if errors.As(err, &api) {
		return api
	}
	code := model.Internal
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = model.Canceled
	}
	return &model.APIError{Code: code, Message: err.Error()}
}

// RootSelector lets an attached host route a request within its grant.
// Standalone engines and workers always require the exact bound root.
type RootSelector interface{ SelectRoot(string) (string, error) }

// Execute is the single strict JSON ingress for CLI and MCP. Root is an explicit
// adapter binding; callers cannot redirect a request to another checkout.
func Execute(ctx context.Context, ops model.Operations, root, name string, raw []byte, readOnly bool) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, invalid("JSON must be valid UTF-8; use tagged base64 for raw bytes")
	}
	req := Request(name)
	if req == nil {
		return nil, invalid("unknown operation: " + name)
	}
	if readOnly && (name == "scan" || name == "open") {
		return nil, &model.APIError{Code: model.UnsupportedOperation, Message: "operation disabled in read-only mode"}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	if bytes.TrimSpace(raw)[0] != '{' {
		return nil, invalid("request must be an object")
	}
	if err := checkJSON(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return nil, invalid(err.Error())
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, invalid(err.Error())
	}
	if err := checkFields(object, reflect.TypeOf(req)); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(req); err != nil {
		return nil, invalid(err.Error())
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, invalid("expected one JSON request")
	}
	v := reflect.ValueOf(req).Elem()
	r := v.FieldByName("Root")
	bound, err := filepath.Abs(root)
	if err != nil {
		return nil, invalid(err.Error())
	}
	if selector, ok := ops.(RootSelector); ok {
		bound, err = selector.SelectRoot(r.String())
		if err != nil {
			return nil, err
		}
	} else if r.String() != "" {
		supplied, e := filepath.Abs(r.String())
		if e != nil || supplied != bound {
			return nil, invalid("request root differs from adapter binding")
		}
	}
	r.SetString(bound)
	if p := v.FieldByName("PageRequest"); p.IsValid() {
		limit := p.FieldByName("Limit").Int()
		if limit < 0 || limit > 500 {
			return nil, invalid("limit must be 0..500")
		}
		if p.FieldByName("Cursor").String() != "" && v.FieldByName("Revision").String() == "" {
			return nil, invalid("cursor requires revision")
		}
	}
	if x, ok := req.(interface{ Validate() error }); ok {
		if err := x.Validate(); err != nil {
			return nil, err
		}
	}
	if ops == nil {
		return nil, &model.APIError{Code: model.Internal, Message: "operations unavailable"}
	}
	switch r := req.(type) {
	case *model.ScanRequest:
		if r.Workers < 0 {
			return nil, invalid("workers must be nonnegative")
		}
		return ops.Scan(ctx, *r)
	case *model.StatusRequest:
		return ops.Status(ctx, *r)
	case *model.OverviewRequest:
		return ops.Overview(ctx, *r)
	case *model.InspectRequest:
		return ops.Inspect(ctx, *r)
	case *model.SearchRequest:
		if r.Corpus != "" && r.Corpus != model.CurrentSource && r.Corpus != model.HistoryMessages {
			return nil, invalid("invalid corpus")
		}
		return ops.Search(ctx, *r)
	case *model.RelatedRequest:
		if r.ID == "" || r.Depth < 0 || r.Depth > model.MaxRelatedDepth {
			return nil, invalid("related requires id and depth within the shared traversal limit")
		}
		if r.Direction != "" && r.Direction != model.Incoming && r.Direction != model.Outgoing && r.Direction != model.Both {
			return nil, invalid("invalid direction")
		}
		return ops.Related(ctx, *r)
	case *model.HistoryRequest:
		if readOnly && r.Enrich {
			return nil, &model.APIError{Code: model.UnsupportedOperation, Message: "history enrichment disabled in read-only mode"}
		}
		return ops.History(ctx, *r)
	case *model.OpenRequest:
		if err := r.Validate(); err != nil {
			return nil, err
		}
		return ops.Open(ctx, *r)
	}
	panic("unreachable")
}

// Schema describes the actual JSON wire types, including lossless tagged bytes.
// Required/conditional semantic selectors are checked by Execute and the core.
func Schema(value any) map[string]any {
	t := reflect.TypeOf(value)
	result := schema(t)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(model.RelatedRequest{}) {
		result["properties"].(map[string]any)["depth"] = map[string]any{"type": "integer", "minimum": 0, "maximum": model.MaxRelatedDepth, "description": "0 selects the default depth of 1"}
	}
	if t == reflect.TypeOf(model.HistoryRequest{}) {
		properties := result["properties"].(map[string]any)
		properties["mode"] = map[string]any{"type": "string", "enum": []string{"", "merge", "replace"}, "description": "Ingestion only: empty defaults to merge; replacement must be explicit"}
		properties["max_commits"] = map[string]any{"type": "integer", "minimum": 0, "description": "Ingestion only: 0 means unlimited collection, independent of page limit"}
	}
	if t == reflect.TypeOf(model.OpenRequest{}) {
		result["properties"].(map[string]any)["id"].(map[string]any)["minLength"] = 1
		result["oneOf"] = []any{map[string]any{"required": []string{"id"}, "not": map[string]any{"required": []string{"directory"}}}, map[string]any{"required": []string{"directory"}, "not": map[string]any{"required": []string{"id"}}}}
		result["properties"].(map[string]any)["directory"].(map[string]any)["description"] = "Canonical root-relative directory; literal . explicitly selects the root"
	}
	return result
}
func schema(t reflect.Type) map[string]any {
	if t.Kind() == reflect.Pointer {
		return schema(t.Elem())
	}
	if t == reflect.TypeOf(model.Path("")) || t == reflect.TypeOf(model.RefName("")) || t == reflect.TypeOf(model.Text(nil)) {
		return map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "object", "properties": map[string]any{"base64": map[string]any{"type": "string"}}, "required": []string{"base64"}, "additionalProperties": false}}}
	}
	switch t.Kind() {
	case reflect.Struct:
		p := map[string]any{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous {
				for k, v := range schema(f.Type)["properties"].(map[string]any) {
					p[k] = v
				}
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name != "" && name != "-" {
				p[name] = schema(f.Type)
			}
		}
		return map[string]any{"type": "object", "properties": p, "additionalProperties": false}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schema(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schema(t.Elem())}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float64:
		return map[string]any{"type": "number"}
	default:
		return map[string]any{"type": "string"}
	}
}

// Reject duplicate keys and nulls rather than silently accepting ambiguous selectors.
func checkJSON(d *json.Decoder) error {
	t, err := d.Token()
	if err != nil {
		return err
	}
	if t == nil {
		return invalid("null request fields are not supported")
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	if delim == '{' {
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			k := key.(string)
			if seen[k] {
				return invalid("duplicate field: " + k)
			}
			seen[k] = true
			if err := checkJSON(d); err != nil {
				return err
			}
		}
	} else if delim == '[' {
		for d.More() {
			if err := checkJSON(d); err != nil {
				return err
			}
		}
	} else {
		return invalid("unexpected delimiter")
	}
	_, err = d.Token()
	return err
}

func checkFields(object map[string]json.RawMessage, t reflect.Type) error {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	fields := map[string]reflect.Type{}
	var collect func(reflect.Type)
	collect = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous {
				collect(f.Type)
			} else {
				fields[strings.Split(f.Tag.Get("json"), ",")[0]] = f.Type
			}
		}
	}
	collect(t)
	for k, raw := range object {
		ft, ok := fields[k]
		if !ok {
			return invalid("unknown field: " + k)
		}
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			var child map[string]json.RawMessage
			if err := json.Unmarshal(raw, &child); err != nil {
				return invalid(err.Error())
			}
			if err := checkFields(child, ft); err != nil {
				return err
			}
		}
	}
	return nil
}
