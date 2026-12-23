package sourcegraph

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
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
