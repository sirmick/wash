package sourceclient

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func executableFile(t *testing.T, path string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte("fixture executable"), 0700); e != nil {
		t.Fatal(e)
	}
}
func resolverLayout(t *testing.T) (self, sibling, parent, pathDir string) {
	t.Helper()
	base := t.TempDir()
	self = filepath.Join(base, "out", "single", "wash")
	sibling = filepath.Join(filepath.Dir(self), "codeindex")
	parent = filepath.Join(filepath.Dir(filepath.Dir(self)), "codeindex")
	pathDir = filepath.Join(base, "later PATH with spaces")
	executableFile(t, self)
	executableFile(t, filepath.Join(pathDir, "codeindex"))
	return
}
func TestExplicitExecutableSelection(t *testing.T) {
	if _, e := ResolveExecutable("relative-codeindex"); e == nil {
		t.Fatal("relative override accepted")
	}
	missing := filepath.Join(t.TempDir(), "missing-codeindex")
	if _, e := ResolveExecutable(missing); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing override did not fail", e)
	}
	valid := filepath.Join(t.TempDir(), "worker with spaces $literal")
	executableFile(t, valid)
	if got, e := ResolveExecutable(valid); e != nil || got != valid {
		t.Fatal(got, e)
	}
	if e := os.Chmod(valid, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ResolveExecutable(valid); e == nil {
		t.Fatal("bad override accepted")
	}
}
func TestAbsentCandidatesAndOrderedSelection(t *testing.T) {
	self, sibling, parent, pathDir := resolverLayout(t)
	check := func(want string) {
		t.Helper()
		got, e := resolveExecutableFrom(self, pathDir, localExecutableFS)
		if e != nil || got != want {
			t.Fatalf("got %q %v, want %q", got, e, want)
		}
	}
	check(filepath.Join(pathDir, "codeindex"))
	executableFile(t, parent)
	check(parent)
	executableFile(t, sibling)
	check(sibling)
}
func TestExistingBadCandidateNeverFallsThrough(t *testing.T) {
	for _, position := range []string{"sibling", "parent", "first PATH"} {
		for _, kind := range []string{"nonexecutable", "directory", "dangling symlink", "symlink to directory", "fifo", "lstat permission", "stat permission", "stat failure"} {
			t.Run(position+"/"+kind, func(t *testing.T) {
				self, sibling, parent, pathDir := resolverLayout(t)
				candidate := sibling
				switch position {
				case "parent":
					candidate = parent
				case "first PATH":
					first := filepath.Join(t.TempDir(), "first PATH")
					if e := os.Mkdir(first, 0700); e != nil {
						t.Fatal(e)
					}
					candidate = filepath.Join(first, "codeindex")
					pathDir = first + string(os.PathListSeparator) + pathDir
				}
				fs := localExecutableFS
				switch kind {
				case "nonexecutable":
					if e := os.WriteFile(candidate, []byte("bad"), 0600); e != nil {
						t.Fatal(e)
					}
				case "directory":
					if e := os.Mkdir(candidate, 0700); e != nil {
						t.Fatal(e)
					}
				case "dangling symlink":
					if e := os.Symlink(filepath.Join(t.TempDir(), "absent"), candidate); e != nil {
						t.Fatal(e)
					}
				case "symlink to directory":
					if e := os.Symlink(t.TempDir(), candidate); e != nil {
						t.Fatal(e)
					}
				case "fifo":
					if e := syscall.Mkfifo(candidate, 0700); e != nil {
						t.Fatal(e)
					}
				default:
					executableFile(t, candidate)
					if kind == "lstat permission" {
						fs.lstat = func(path string) (os.FileInfo, error) {
							if path == candidate {
								return nil, os.ErrPermission
							}
							return os.Lstat(path)
						}
					} else {
						fs.stat = func(path string) (os.FileInfo, error) {
							if path == candidate {
								if kind == "stat permission" {
									return nil, os.ErrPermission
								}
								return nil, syscall.EIO
							}
							return os.Stat(path)
						}
					}
				}
				got, e := resolveExecutableFrom(self, pathDir, fs)
				if e == nil || got != "" || !strings.Contains(e.Error(), candidate) {
					t.Fatalf("bad candidate fell through: %q %v", got, e)
				}
			})
		}
	}
}
func TestValidSymlinkAndRelativePATH(t *testing.T) {
	self, sibling, _, pathDir := resolverLayout(t)
	target := filepath.Join(pathDir, "codeindex")
	if e := os.Symlink(target, sibling); e != nil {
		t.Fatal(e)
	}
	if got, e := resolveExecutableFrom(self, pathDir, localExecutableFS); e != nil || got != sibling {
		t.Fatal(got, e)
	}
	if e := os.Remove(sibling); e != nil {
		t.Fatal(e)
	}
	cwd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	relative, e := filepath.Rel(cwd, pathDir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = resolveExecutableFrom(self, relative, localExecutableFS); !errors.Is(e, exec.ErrDot) {
		t.Fatal("relative PATH lost ErrDot protection", e)
	}
}
