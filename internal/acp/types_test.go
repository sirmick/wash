package acp

import (
	"encoding/json"
	"testing"
)

func TestTerminalFailure(t *testing.T) {
	for _, tc := range []struct{ name, result, want string }{
		{"ordinary", `{"stopReason":"end_turn"}`, ""},
		{"refusal", `{"stopReason":"refusal"}`, "The agent refused the request."},
		{"cancel", `{"stopReason":"cancelled"}`, ""},
		{"warning", `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"version":1,"sessionFailure":{"severity":"warning","title":"Reconnecting"}}}}}`, ""},
		{"unknown version", `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"version":2,"sessionFailure":{"severity":"error","title":"unknown"}}}}}`, ""},
		{"untitled", `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"version":1,"sessionFailure":{"severity":"error"}}}}}`, "The adapter reported a terminal session failure."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r PromptResponse
			if err := json.Unmarshal([]byte(tc.result), &r); err != nil {
				t.Fatal(err)
			}
			if got := r.TerminalFailure(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
