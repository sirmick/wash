package agentd

import (
	"reflect"
	"testing"

	"github.com/sirmick/wash/internal/agentproto"
)

func TestLaunchChoicesScopedToModelAndConnection(t *testing.T) {
	opts := []agentproto.LaunchOption{
		{ID: "runtime", Connection: "remote", Values: []agentproto.ConfigValue{{Value: "x"}, {Value: "y"}}},
		{ID: "cache", Connection: "remote", Models: []string{"large"}, Values: []agentproto.ConfigValue{{Value: "warm"}}},
	}
	both := map[string]string{"runtime": "y", "cache": "warm"}
	if err := validateOptions(opts, "remote", "large", both); err != nil {
		t.Fatal(err)
	}
	if err := validateOptions(opts, "remote", "small", map[string]string{"runtime": "x"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{{"runtime": "z"}, {"other": "x"}, {"cache": "warm"}} {
		if err := validateOptions(opts, "remote", "small", bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if err := validateOptions(opts, "", "large", both); err == nil {
		t.Fatal("accepted on another connection")
	}
}

func TestLaunchChoicesSurviveHistoryAndTranscriptFallback(t *testing.T) {
	withStateDir(t)
	withState(t, 1)
	resetHistory()
	defer resetHistory()
	sel := &agentproto.LaunchSelection{Model: "resolved", Values: map[string]string{"runtime": "y"}}
	rec := launchRecord{Agent: "example", Catalog: "example-pro", Model: "coding", Connection: "remote", Selection: sel}
	dir := t.TempDir()
	rememberSession(rec, "choice", dir, "", t0)
	bindTranscript("acp:choice", "choice", rec, dir, t0)
	waitForTranscriptWrites()
	saveHistory()
	resetHistory()
	loadHistory()
	if len(history) != 1 || !reflect.DeepEqual(history[0].Selection, sel) {
		t.Fatalf("restored history: %+v", history)
	}
	resetHistory()
	got, ok := resolveResumeTarget("choice")
	if !ok || got.Model != "coding" || !reflect.DeepEqual(got.Selection, sel) {
		t.Fatalf("transcript fallback: %+v", got)
	}
}
