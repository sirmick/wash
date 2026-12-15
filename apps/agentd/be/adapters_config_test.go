package agentd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
)

// A configured command replaces the built-in name AND skips the npx
// fallback. Someone who named a binary meant that binary; quietly running
// a package from the registry instead is the opposite of what they asked.
func TestLaunchWithHonoursAConfiguredCommand(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "my-codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := adapterDef{ID: "codex", Command: "codex-acp", Package: "@x/codex-acp", Args: []string{"--acp"}}

	cmd, args, note, ok := a.launchWith(agentpolicy.AgentConfig{Command: bin})
	if !ok || cmd != bin {
		t.Fatalf("cmd=%q ok=%v note=%q", cmd, ok, note)
	}
	// The adapter's OWN args survive: they are what makes it speak ACP.
	if !reflect.DeepEqual(args, []string{"--acp"}) {
		t.Errorf("args = %v", args)
	}

	// A command that is not there is a refusal naming the file, not a
	// silent fall back to npx.
	if _, _, note, ok = a.launchWith(agentpolicy.AgentConfig{Command: filepath.Join(dir, "nope")}); ok {
		t.Error("a missing configured command was accepted")
	} else if !strings.Contains(note, "agents.json") {
		t.Errorf("note = %q, want it to name where the command came from", note)
	}
}

func TestCodexFallbackUsesTheInstalledCodex(t *testing.T) {
	t.Setenv("CODEX_PATH", "") // Exercise discovery even when the parent has an override.
	dir := t.TempDir()
	for _, name := range []string{"npx", "codex"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	a := adapters[0]
	cfg := agentpolicy.AgentConfig{}
	cmd, args, note, ok := a.launchWith(cfg)
	if !ok || cmd != filepath.Join(dir, "npx") || note != "via npx @agentclientprotocol/codex-acp" {
		t.Fatalf("launch: cmd=%q args=%v note=%q ok=%v", cmd, args, note, ok)
	}
	want := []string{"CODEX_PATH=" + filepath.Join(dir, "codex")}
	if got := a.builtinEnv(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("builtin env = %v, want %v", got, want)
	}

	// A configured adapter may be a wrapper with different semantics. Do not
	// inject an implementation detail from the built-in codex-acp path.
	if got := a.builtinEnv(agentpolicy.AgentConfig{Command: filepath.Join(dir, "codex")}); got != nil {
		t.Fatalf("configured adapter inherited built-in env: %v", got)
	}
	t.Setenv("CODEX_PATH", "/chosen/codex")
	if got := a.builtinEnv(agentpolicy.AgentConfig{}); got != nil {
		t.Fatalf("inherited CODEX_PATH was overridden: %v", got)
	}
}

// OpenCode edits and runs commands in its folder without asking unless told
// otherwise, so wash always tells it to ask, whatever command launches it.
func TestOpenCodeIsToldToAskForPermission(t *testing.T) {
	a, ok := adapterByID("opencode")
	if !ok {
		t.Fatal("no opencode adapter")
	}
	want := []string{"OPENCODE_CONFIG_CONTENT=" + opencodePermissions}
	for _, cfg := range []agentpolicy.AgentConfig{{}, {Command: "my-opencode"}} {
		if got := a.builtinEnv(cfg); !reflect.DeepEqual(got, want) {
			t.Errorf("builtin env with %+v = %v, want %v", cfg, got, want)
		}
	}
	// agents.json's env is appended after the built-in one, so a person who
	// sets their own OPENCODE_CONFIG_CONTENT still wins.
	p := agentpolicy.Policy{Agents: map[string]agentpolicy.AgentConfig{"opencode": {Env: map[string]string{"OPENCODE_CONFIG_CONTENT": "{}"}}}}
	env := append(a.builtinEnv(agentpolicy.AgentConfig{}), p.Merge("opencode", agentpolicy.Launch{}).Env...)
	if env[len(env)-1] != "OPENCODE_CONFIG_CONTENT={}" {
		t.Errorf("user env does not come last: %v", env)
	}
}

// A reviewer's OpenCode configuration removes every tool that writes, runs,
// fetches or delegates, and denies them too.
func TestOpenCodeReviewerHasNoWriteTools(t *testing.T) {
	var c struct {
		Permission map[string]string `json:"permission"`
		Tools      map[string]bool   `json:"tools"`
	}
	if err := json.Unmarshal([]byte(opencodeReviewer), &c); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"write", "edit", "patch", "bash", "task", "webfetch", "skill"} {
		if on, ok := c.Tools[tool]; !ok || on {
			t.Errorf("tool %s not removed", tool)
		}
	}
	for _, p := range []string{"edit", "bash", "webfetch", "external_directory", "task"} {
		if c.Permission[p] != "deny" {
			t.Errorf("permission %s = %q, want deny", p, c.Permission[p])
		}
	}
}

// wash's config shape (env as a map, because a person writes it) becomes
// ACP's (name/value objects), in a stable order.
func TestACPMCPServersConversion(t *testing.T) {
	got := acpMCPServers([]agentpolicy.MCPServer{
		{Name: "repo", Command: "mcp-repo", Args: []string{"--fast"}, Env: map[string]string{"B": "2", "A": "1"}},
	})
	want := []acp.McpServer{{
		Name: "repo", Command: "mcp-repo", Args: []string{"--fast"},
		Env: []acp.EnvVar{{Name: "A", Value: "1"}, {Name: "B", Value: "2"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Nothing configured stays nil, which the client turns into the `[]`
	// the spec requires.
	if acpMCPServers(nil) != nil {
		t.Error("an empty list became something")
	}
}

func TestCodexContextEnv(t *testing.T) {
	t.Setenv("CODEX_CONFIG", `{"inherited":true}`)
	env, err := codexLaunchEnv(nil, 128000, "")
	if err != nil || len(env) != 1 || env[0] != `CODEX_CONFIG={"inherited":true,"model_context_window":128000}` {
		t.Fatalf("inherited config: %v, %v", env, err)
	}
	env, err = codexLaunchEnv([]string{"CODEX_CONFIG={}", `CODEX_CONFIG={"model_context_window":123,"other":{"id":9007199254740993}}`}, 256000, "")
	if err != nil || env[len(env)-1] != `CODEX_CONFIG={"model_context_window":256000,"other":{"id":9007199254740993}}` {
		t.Fatalf("explicit config: %v, %v", env, err)
	}
	t.Setenv("CODEX_CONFIG", "secret-invalid-config")
	if env, err := codexLaunchEnv(nil, 0, ""); err != nil || env != nil {
		t.Fatal("unset preference changed the environment")
	}
	if _, err := codexLaunchEnv(nil, 100, ""); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected a redacted config error, got %v", err)
	}
}
