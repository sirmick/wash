package scan

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Git owns ignore semantics (including nested negations and tracked exceptions).
// Only eligible paths enter the inventory; ignored directories are not walked.
type gitInventory struct {
	files map[string]bool
	dirs  map[string]bool
}

func gitEnvironment() []string {
	out := []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			out = append(out, e)
		}
	}
	return out
}

func ignoredInventory(ctx context.Context, root string) (*gitInventory, error) {
	command := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir, c.Env = root, gitEnvironment()
		return c
	}
	probe := command("rev-parse", "--is-inside-work-tree")
	var probeError bytes.Buffer
	probe.Stderr = &probeError
	b, err := probe.Output()
	args := []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", "."}
	if err != nil || strings.TrimSpace(string(b)) != "true" {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && !strings.Contains(probeError.String(), "not a git repository") {
			return nil, fmt.Errorf("Git source discovery failed: %w", err)
		}
		// Non-repository folders still honor .gitignore, without initializing
		// or modifying the source folder itself.
		dir, e := os.MkdirTemp("", "codeindex-ignore-")
		if e != nil {
			return nil, e
		}
		defer os.RemoveAll(dir)
		if e = command("init", "--bare", "--quiet", dir).Run(); e != nil {
			return nil, fmt.Errorf("initialize Git ignore matcher: %w", e)
		}
		args = []string{"--git-dir=" + dir, "--work-tree=" + root, "ls-files", "--others", "--exclude-standard", "-z"}
		if rel, e := filepath.Rel(root, dir); e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			args = append(args, "--exclude=/"+filepath.ToSlash(rel)+"/")
		}
		args = append(args, "--", ".")
	}
	c := command(args...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	pipe, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = c.Start(); err != nil {
		return nil, err
	}
	inv := &gitInventory{files: map[string]bool{}, dirs: map[string]bool{}}
	r := bufio.NewReader(pipe)
	for {
		name, e := r.ReadString(0)
		if e == io.EOF {
			break
		}
		if e != nil {
			_ = c.Process.Kill()
			_ = c.Wait()
			return nil, e
		}
		name = strings.TrimSuffix(name, "\x00")
		// Git reports untracked nested repositories as directory boundaries.
		// They are separate checkouts, not source belonging to this root.
		if strings.HasSuffix(name, "/") {
			continue
		}
		if name == "" || filepath.IsAbs(name) || filepath.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
			_ = c.Process.Kill()
			_ = c.Wait()
			return nil, fmt.Errorf("Git returned invalid source path")
		}
		inv.files[name] = true
		for d := filepath.Dir(name); d != "."; d = filepath.Dir(d) {
			inv.dirs[d] = true
		}
	}
	if err = c.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Git source inventory failed: %w", err)
	}
	return inv, nil
}
