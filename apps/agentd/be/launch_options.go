package agentd

import (
	"fmt"
	"maps"
	"slices"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/agentpolicy"
	"github.com/sirmick/wash/internal/agentproto"
)

// launchDriver owns settings that must reach the adapter before ACP initialize.
// Options are non-secret IDs, never environment keys or arbitrary config.
// An empty selection leaves the adapter's usual defaults intact.
type launchDriver interface {
	Options() []agentproto.LaunchOption
	Prepare([]string, agentpolicy.Policy, *agentproto.LaunchSelection) ([]string, error)
	Verify(agentproto.LaunchSelection, []acp.ConfigOption) error
	Decorate(agentproto.LaunchSelection, []agentproto.Config)
}

func (a adapterDef) launchOptions() []agentproto.LaunchOption {
	if a.driver == nil {
		return nil
	}
	return a.driver.Options()
}

func selectLaunch(agent, connection, model string, values map[string]string) (*agentproto.LaunchSelection, error) {
	if len(values) == 0 {
		return nil, nil
	}
	a, _ := adapterByID(agent)
	if err := validateOptions(a.launchOptions(), connection, model, values); err != nil {
		return nil, err
	}
	return &agentproto.LaunchSelection{Model: model, Values: maps.Clone(values)}, nil
}

func validateOptions(options []agentproto.LaunchOption, connection, model string, values map[string]string) error {
	for key, value := range values {
		valid := slices.ContainsFunc(options, func(o agentproto.LaunchOption) bool {
			return o.ID == key && o.Connection == connection && (len(o.Models) == 0 || slices.Contains(o.Models, model)) &&
				slices.ContainsFunc(o.Values, func(v agentproto.ConfigValue) bool { return v.Value == value && value != "" })
		})
		if !valid {
			return fmt.Errorf("launch option %q unavailable for model %q on this connection. Check access or clear the option", key, model)
		}
	}
	return nil
}

func (h *hosted) verifyLaunch() error {
	if h.selection == nil {
		return nil
	}
	a, _ := adapterByID(h.agent)
	if a.driver == nil {
		return fmt.Errorf("%s no longer supports launch options", h.agent)
	}
	return a.driver.Verify(*h.selection, h.configsSnapshot())
}

func launchOptionCatalog() map[string][]agentproto.LaunchOption {
	out := map[string][]agentproto.LaunchOption{}
	for _, a := range adapters {
		if opts := a.launchOptions(); len(opts) > 0 {
			out[a.ID] = opts
		}
	}
	return out
}
