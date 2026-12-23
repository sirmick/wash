package sourceproto

import (
	"path/filepath"
	"strings"
)

// WithinRoot checks the canonical request spelling. sourcegraphd also
// resolves the physical directory before choosing a worker and index.
func WithinRoot(base, root string) bool {
	rel, err := filepath.Rel(base, root)
	return err == nil && filepath.IsAbs(root) && filepath.Clean(root) == root && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
