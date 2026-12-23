package sourcegraph

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"unicode/utf8"

	"github.com/sirmick/wash/internal/sourceproto"
)

// validateWindowNumbers checks the raw browser request before any numeric
// decoding. Source domain request numbers are integers; unsafe browser values
// must fail rather than become rounded authority at a native/open boundary.
// Domain payloads remain raw and their schema/duplicate validation stays core-owned.
func validateWindowNumbers(raw json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	limit := big.NewInt(9007199254740991)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		number, ok := token.(json.Number)
		if !ok {
			continue
		}
		if len(number) > 64 {
			return fmt.Errorf("request number exceeds safe integer range")
		}
		exact, ok := new(big.Rat).SetString(string(number))
		if !ok || !exact.IsInt() || new(big.Int).Abs(exact.Num()).Cmp(limit) > 0 {
			return fmt.Errorf("request numbers must be safe integers")
		}
	}
}

// rawFields rejects duplicate transport/control fields before decoding. Nested
// values stay byte-for-byte RawMessage for the canonical service validator.
func rawFields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if len(raw) > sourceproto.MaxFrameBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("invalid Source JSON frame")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("Source control must be an object")
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		token, err = d.Token()
		if err != nil {
			return nil, err
		}
		key := token.(string)
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate control field: %s", key)
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err = d.Token(); err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing Source JSON")
	}
	return fields, nil
}
func decodeWindowRequest(raw json.RawMessage, out any) error {
	if _, err := rawFields(raw); err != nil {
		return err
	}
	if err := validateWindowNumbers(raw); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(out)
}
func decodeResponse(raw json.RawMessage) (sourceproto.SDKResponse, error) {
	var response sourceproto.SDKResponse
	fields, err := rawFields(raw)
	if err != nil {
		return response, err
	}
	// req_id is SDK-owned and already verified by RawCall; it is not a domain field.
	delete(fields, "req_id")
	raw, err = json.Marshal(fields)
	if err != nil {
		return response, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	err = d.Decode(&response)
	return response, err
}
