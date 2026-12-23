package sourcegraphd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// State artifacts are private regular leaves. O_NOFOLLOW rejects link swaps;
// O_NONBLOCK permits rejecting FIFOs without waiting for another process.
func openStateRegular(path string, flags int) (*os.File, error) {
	f, e := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		f.Close()
		if e != nil {
			return nil, e
		}
		return nil, fmt.Errorf("state artifact %q must be a regular file", path)
	}
	return f, nil
}
func readState(path string) ([]byte, error) {
	f, e := openStateRegular(path, os.O_RDONLY)
	if e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(f)
	return raw, errors.Join(e, f.Close())
}
func checkStateLeaf(path string) error {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("state artifact %q must be a regular file", path)
	}
	return nil
}

// replaceState writes only to a unique O_EXCL temporary file in the private
// directory. The rename argument permits deterministic pre-publication failure
// testing without weakening production permissions or following existing links.
func replaceState(dir string, raw []byte, rename func(string, string) error) (err error) {
	path := filepath.Join(dir, "jobs.json")
	if e := checkStateLeaf(path); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".jobs-*.tmp")
	if e != nil {
		return e
	}
	temp := f.Name()
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, f.Close())
		}
		if e := os.Remove(temp); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, e)
		}
	}()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	n, e := f.Write(raw)
	if e != nil {
		return e
	}
	if n != len(raw) {
		return io.ErrShortWrite
	}
	if e = f.Sync(); e != nil {
		return e
	}
	e = f.Close()
	closed = true
	if e != nil {
		return e
	}
	if e = checkStateLeaf(path); e != nil {
		return e
	}
	if e = rename(temp, path); e != nil {
		return e
	}
	// After rename, directory-sync failure is an uncertain durability outcome,
	// not a claim that the previous state remains. The caller receives the error.
	parent, e := os.Open(dir)
	if e != nil {
		return e
	}
	return errors.Join(parent.Sync(), parent.Close())
}
