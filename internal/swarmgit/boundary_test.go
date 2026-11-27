package swarmgit

import (
	"os/exec"
	"strings"
	"testing"
)

// The swarm core imports nothing from the desktop (docs/AGENTS_DESIGN.md,
// D19): it is built in Wash for now, behind a boundary that lets it leave
// whole when there is a second user, a second frontend, or agent hosts on
// other machines. A desktop import added to any core package fails here.
func TestSwarmCoreImportsNothingFromTheDesktop(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go toolchain")
	}
	core := []string{"./internal/swarm", "./internal/swarmgit"}
	allowed := map[string]bool{
		"github.com/sirmick/wash/internal/swarm":       true,
		"github.com/sirmick/wash/internal/swarmgit":    true,
		"github.com/sirmick/wash/internal/agentpolicy": true,
	}
	cmd := exec.Command("go", append([]string{"list", "-deps", "-f", "{{.ImportPath}}"}, core...)...)
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/sirmick/wash/") && !allowed[dep] {
			t.Errorf("the swarm core depends on %s; keep desktop code out of it (or add a core package to the list here)", dep)
		}
	}
}
