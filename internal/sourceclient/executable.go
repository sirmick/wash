// Package sourceclient contains small shared Source host transport helpers.
package sourceclient

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type executableFS struct {
	lstat func(string) (os.FileInfo, error)
	stat  func(string) (os.FileInfo, error)
}

var localExecutableFS = executableFS{lstat: os.Lstat, stat: os.Stat}

// ResolveExecutable chooses one codeindex executable without invoking a shell.
// An explicit absolute override is the sole candidate, even if absent. Otherwise
// only absent sibling, parent or PATH candidates allow lookup to continue. An
// existing invalid candidate and a selected binary's startup/handshake failure
// are final; callers must never retry lookup to find another implementation.
func ResolveExecutable(override string) (string, error) {
	if override != "" {
		if !filepath.IsAbs(override) {
			return "", fmt.Errorf("worker override must be absolute")
		}
		found, e := executableCandidate(override, localExecutableFS)
		if e != nil {
			return "", e
		}
		if !found {
			return "", fmt.Errorf("configured worker %q: %w", override, os.ErrNotExist)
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
	return resolveExecutableFrom(self, os.Getenv("PATH"), localExecutableFS)
}
func resolveExecutableFrom(realExecutable, pathEnv string, fs executableFS) (string, error) {
	dir := filepath.Dir(realExecutable)
	for _, candidate := range []string{filepath.Join(dir, "codeindex"), filepath.Join(filepath.Dir(dir), "codeindex")} {
		found, e := executableCandidate(candidate, fs)
		if e != nil {
			return "", e
		}
		if found {
			return candidate, nil
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, "codeindex")
		found, e := executableCandidate(candidate, fs)
		if e != nil {
			return "", e
		}
		if !found {
			continue
		}
		// Preserve Go's protection against implicitly executing from a relative PATH.
		if !filepath.IsAbs(candidate) {
			return "", fmt.Errorf("worker %q: %w", candidate, exec.ErrDot)
		}
		return candidate, nil
	}
	return "", fmt.Errorf("codeindex: %w", exec.ErrNotFound)
}
func executableCandidate(path string, fs executableFS) (bool, error) {
	_, e := fs.lstat(path)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, fmt.Errorf("inspect worker candidate %q: %w", path, e)
	}
	// Lstat established existence: even ENOENT from following a dangling symlink
	// now fails rather than treating this candidate as absent.
	info, e := fs.stat(path)
	if e != nil {
		return false, fmt.Errorf("resolve worker candidate %q: %w", path, e)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("worker candidate %q is not a regular file", path)
	}
	if info.Mode().Perm()&0111 == 0 {
		return false, fmt.Errorf("worker candidate %q is not executable", path)
	}
	return true, nil
}
