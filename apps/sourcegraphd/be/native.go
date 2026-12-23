package sourcegraphd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

// OpenNative is the source worker's native callback boundary. The service must
// correlate the callback to an authorized live open job before calling this
// function with its sealed binding and genuine SDK bus. It does not mutate the
// indexed Location (in particular its byte Range), or select a display.
func OpenNative(ctx context.Context, bus *sdk.Bus, binding sourceproto.Binding, location sourceproto.Location) (string, *sourceproto.APIError) {
	if binding.ReadOnly {
		return "", nativeError("unsupported", "native Open is unavailable for a read-only binding")
	}
	if bus == nil {
		return "", nativeError("host_unavailable", "native connection unavailable")
	}
	req, apiErr := nativeRequest(binding, location, bus.Conn().Session().NativeContext)
	if apiErr != nil {
		return "", apiErr
	}
	result, err := sdk.OpenLocation(ctx, bus, req)
	if err != nil {
		var se sdk.Err
		if errors.As(err, &se) && se.Code == "missing_target" {
			return "missing_target", nil
		}
		return "", nativeCallError(err)
	}
	if result.Limitation != "" {
		return "", nativeError("unsupported", result.Limitation)
	}
	if result.State != "opened" && result.State != "opened_stale" {
		return "", nativeError("host_unavailable", "invalid native acknowledgement")
	}
	return result.State, nil
}

// nativeRequest decodes only the location fields needed by native navigation.
// Domain request/query validation remains exclusively in codeindex.
func nativeRequest(binding sourceproto.Binding, location sourceproto.Location, actualContext string) (wire.OpenLocationRequest, *sourceproto.APIError) {
	var req wire.OpenLocationRequest
	fail := func(code, msg string) (wire.OpenLocationRequest, *sourceproto.APIError) {
		return req, nativeError(code, msg)
	}
	if binding.ReadOnly {
		return fail("unsupported", "native Open is unavailable for a read-only binding")
	}
	if binding.NativeContext == "" || actualContext == "" || binding.NativeContext != actualContext {
		return fail("host_unavailable", "wrong or expired native context")
	}
	if !utf8.ValidString(binding.Root) {
		return fail("unsupported", "native root requires UTF-8")
	}
	if !filepath.IsAbs(binding.Root) || filepath.Clean(binding.Root) != binding.Root {
		return fail("invalid_argument", "binding root must be canonical and absolute")
	}
	if location.GitObject != "" {
		return fail("unsupported", "historical source cannot open current native contents")
	}
	if len(location.Root) > 64<<10 || len(location.Path) > 64<<10 || len(location.Range) > 4096 {
		return fail("resource_exhausted", "native location fields exceed bounds")
	}
	var root struct {
		AbsolutePath string `json:"absolute_path"`
	}
	if !utf8.Valid(location.Root) || json.Unmarshal(location.Root, &root) != nil || root.AbsolutePath != binding.Root {
		return fail("invalid_argument", "location root differs from bound root")
	}
	path, err := nativePath(location.Path)
	if err != nil {
		return fail("invalid_argument", err.Error())
	}
	if !utf8.ValidString(path) {
		return fail("unsupported", "native paths require UTF-8")
	}
	kind := location.Kind
	if kind == "" {
		kind = "regular"
	}
	if kind != "regular" && kind != "directory" {
		return fail("unsupported", "unsupported native target kind")
	}
	if path == "" || strings.ContainsRune(path, 0) || filepath.IsAbs(path) || (path == "." && kind != "directory") {
		return fail("invalid_argument", "invalid native relative path")
	}
	if path != "." {
		for _, part := range strings.Split(path, "/") {
			if part == "" || part == "." || part == ".." {
				return fail("invalid_argument", "noncanonical native relative path")
			}
		}
	}
	req = wire.OpenLocationRequest{Root: binding.Root, Path: filepath.Join(binding.Root, path), NativeContext: actualContext, TargetKind: kind, IndexedText: location.IndexedText, ContentHash: location.Content}
	if len(location.Range) != 0 && !bytes.Equal(bytes.TrimSpace(location.Range), []byte("null")) {
		if kind == "directory" || location.Content == "" {
			return fail("unsupported", "position requires a regular file with indexed content hash")
		}
		var span struct {
			Start struct {
				Byte *int64 `json:"byte"`
			} `json:"start"`
			End struct {
				Byte *int64 `json:"byte"`
			} `json:"end"`
		}
		if json.Unmarshal(location.Range, &span) != nil || span.Start.Byte == nil || span.End.Byte == nil || *span.Start.Byte < 0 || *span.End.Byte < *span.Start.Byte {
			return fail("invalid_argument", "invalid native byte range")
		}
		req.ByteOffset = span.Start.Byte
	}
	return req, nil
}

// nativePath preserves tagged bytes before checking native representability.
// It never lets encoding/json replace a raw invalid UTF-8 pathname.
func nativePath(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || !utf8.Valid(raw) {
		return "", fmt.Errorf("invalid native path JSON")
	}
	if raw[0] == '"' {
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	}
	var tag map[string]json.RawMessage
	if json.Unmarshal(raw, &tag) != nil || len(tag) != 1 {
		return "", fmt.Errorf("expected path string or base64 tag")
	}
	encodedRaw, ok := tag["base64"]
	if !ok || bytes.Equal(bytes.TrimSpace(encodedRaw), []byte("null")) {
		return "", fmt.Errorf("invalid path tag")
	}
	var encoded string
	if json.Unmarshal(encodedRaw, &encoded) != nil {
		return "", fmt.Errorf("invalid base64 path")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(data) != encoded {
		return "", fmt.Errorf("noncanonical base64 path")
	}
	return string(data), nil
}
func nativeError(code, msg string) *sourceproto.APIError {
	return &sourceproto.APIError{Code: code, Message: msg}
}
func nativeCallError(err error) *sourceproto.APIError {
	if errors.Is(err, context.Canceled) {
		return nativeError("canceled", "native Open canceled; navigation may already have been accepted")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nativeError("host_unavailable", "native Open acknowledgement timed out; navigation outcome unknown")
	}
	var se sdk.Err
	if errors.As(err, &se) {
		switch se.Code {
		case "invalid_argument", "unsupported", "host_unavailable", "resource_exhausted", "io_failure":
			return nativeError(se.Code, se.Msg)
		case "busy":
			return &sourceproto.APIError{Code: "busy", Message: se.Msg, Retryable: true}
		}
	}
	return nativeError("host_unavailable", fmt.Sprintf("native Open failed; navigation outcome unknown: %v", err))
}
