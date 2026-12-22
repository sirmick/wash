package model

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Text retains exact bytes while exposing readable UTF-8 JSON whenever possible.
// Invalid UTF-8 uses {"base64":"..."}; a JSON string is always literal text.
// Nil and empty Text both encode as "".
type Text []byte

func (t Text) MarshalJSON() ([]byte, error) { return marshalText(t) }
func (t *Text) UnmarshalJSON(b []byte) error {
	raw, err := unmarshalText(b)
	if err != nil {
		return err
	}
	*t = Text(raw)
	return nil
}
func marshalText(raw []byte) ([]byte, error) {
	if utf8.Valid(raw) {
		return json.Marshal(string(raw))
	}
	return json.Marshal(struct {
		Base64 string `json:"base64"`
	}{base64.StdEncoding.EncodeToString(raw)})
}
func unmarshalText(b []byte) ([]byte, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || !utf8.Valid(b) {
		return nil, fmt.Errorf("invalid text JSON")
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, err
		}
		return []byte(s), nil
	}
	// A map permits explicit rejection of missing/unknown tag fields and null.
	var tag map[string]json.RawMessage
	if err := json.Unmarshal(b, &tag); err != nil {
		return nil, err
	}
	value, ok := tag["base64"]
	if !ok || len(tag) != 1 || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return nil, fmt.Errorf("expected text string or base64 object")
	}
	var encoded string
	if err := json.Unmarshal(value, &encoded); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	// DecodeString accepts CR/LF; reject them and other noncanonical spellings.
	if base64.StdEncoding.EncodeToString(raw) != encoded {
		return nil, fmt.Errorf("noncanonical base64")
	}
	return raw, nil
}
