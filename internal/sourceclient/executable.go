// Package sourceclient contains small shared Source host transport helpers.
package sourceclient

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// ResolveExecutable chooses one codeindex executable. A chosen binary failing startup is final.
func ResolveExecutable(override string) (string, error) {
	if override != "" {
		if !filepath.IsAbs(override) {
			return "", fmt.Errorf("worker override must be absolute")
		}
		return override, nil
	}
	self, e := os.Executable()
	if e != nil {
		return "", e
	}
	self, e = filepath.EvalSymlinks(self)
	if e != nil {
		return "", e
	}
	dir := filepath.Dir(self)
	for _, path := range []string{filepath.Join(dir, "codeindex"), filepath.Join(filepath.Dir(dir), "codeindex")} {
		st, e := os.Stat(path)
		if e == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return path, nil
		}
	}
	return exec.LookPath("codeindex")
}
