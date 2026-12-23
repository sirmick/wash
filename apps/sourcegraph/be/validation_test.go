package sourcegraph

import "testing"

func TestWindowNumbersAreExact(t *testing.T) {
	for _, number := range []string{"9007199254740992", "9007199254740993", "9007199254740991.1", "1e16", "1.5", "-9007199254740992"} {
		if validateWindowNumbers([]byte(`{"arguments":{"max_bytes":`+number+`}}`)) == nil {
			t.Errorf("accepted unsafe number %s", number)
		}
	}
	for _, number := range []string{"9007199254740991", "1e3", "0", "-9007199254740991"} {
		if err := validateWindowNumbers([]byte(`{"arguments":{"max_bytes":` + number + `}}`)); err != nil {
			t.Errorf("rejected safe integer %s: %v", number, err)
		}
	}
}
