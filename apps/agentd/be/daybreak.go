package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
)

// ACP lists models but drops Codex's account-specific access programs.
// Read only the model discovery cache. The launcher refreshes every sweep,
// so reparse only on replacement or modification. Codex authorizes the turn.
var blueCache struct {
	sync.Mutex
	info   os.FileInfo
	models []string
}

func blueModels() []string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(user, ".codex")
	}
	path := filepath.Join(home, "models_cache.json")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil
	}
	blueCache.Lock()
	defer blueCache.Unlock()
	if old := blueCache.info; old != nil && os.SameFile(old, info) && old.ModTime() == info.ModTime() && old.Size() == info.Size() {
		return blueCache.models
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cache struct {
		Models []struct {
			Slug     string
			Programs struct {
				Cyber        []string
				Availability string `json:"daybreak_availability"`
			} `json:"available_access_programs"`
		}
	}
	if json.Unmarshal(raw, &cache) != nil {
		return nil
	}
	var models []string
	for _, m := range cache.Models {
		if m.Slug != "" && m.Programs.Availability == "available" && slices.Contains(m.Programs.Cyber, "daybreak_blue") {
			models = append(models, m.Slug)
		}
	}
	blueCache.info, blueCache.models = info, models
	return models
}

// codexLaunchEnv merges into the effective codex-acp config. Preserve
// unrelated settings verbatim and never include config contents in errors.
func codexLaunchEnv(env []string, tokens int, blue string) ([]string, error) {
	if tokens == 0 && blue == "" {
		return env, nil
	}
	if tokens < 0 {
		return nil, errors.New("Codex context length cannot be negative")
	}
	raw := os.Getenv("CODEX_CONFIG")
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "CODEX_CONFIG="); ok {
			raw = value
		}
	}
	config := make(map[string]json.RawMessage)
	if raw != "" && (json.Unmarshal([]byte(raw), &config) != nil || config == nil) {
		return nil, errors.New("cannot configure Codex: CODEX_CONFIG must be a JSON object")
	}
	if tokens != 0 {
		config["model_context_window"] = json.RawMessage(fmt.Sprint(tokens))
	}
	if blue != "" {
		config["daybreak"] = json.RawMessage("true")
		config["model"], _ = json.Marshal(blue)
	}
	merged, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return append(env, "CODEX_CONFIG="+string(merged)), nil
}

type codexDriver struct{}

func (codexDriver) Options() []agentproto.LaunchOption {
	models := blueModels()
	if len(models) == 0 {
		return nil
	}
	return []agentproto.LaunchOption{{
		ID: "access_program", Name: "Access program", Models: models,
		Values: []agentproto.ConfigValue{{
			Value: "daybreak_blue", Name: "Daybreak Blue",
			Description: "Request Daybreak Blue for this agent. The model stays fixed while Blue is on.",
		}},
	}}
}

func (codexDriver) Prepare(env []string, pol agentpolicy.Policy, sel *agentproto.LaunchSelection) ([]string, error) {
	tokens := 0
	if pol.Launch != nil {
		tokens = pol.Launch.CodexContextLength
	}
	model := ""
	if sel != nil && sel.Values["access_program"] == "daybreak_blue" {
		model = sel.Model
	}
	return codexLaunchEnv(env, tokens, model)
}

func (codexDriver) Decorate(sel agentproto.LaunchSelection, configs []agentproto.Config) {
	for i := range configs {
		c := &configs[i]
		if c.Category == "model" {
			c.Name += " · Daybreak Blue"
			c.Values = []agentproto.ConfigValue{{Value: sel.Model, Name: sel.Model + " · Blue"}}
		}
	}
}

func (codexDriver) Verify(sel agentproto.LaunchSelection, options []acp.ConfigOption) error {
	// Catalog models are normally advisory. A Blue request cannot fall
	// back to a different model when the adapter rejects this one.
	model := sel.Model
	for _, o := range options {
		if o.Category == "model" && o.CurrentValue == model {
			return nil
		}
	}
	return fmt.Errorf("Daybreak Blue requested for %q but Codex did not select it. Restore that model or turn off Daybreak Blue", model)
}
