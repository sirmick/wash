// Package pathlink resolves the file references an agent writes in its
// transcript — `apps/edit/be/app.go:42`, `./run.sh`, `/abs/x.go:7:3`,
// `docs/`, `a.c:146-148`, `x.go#L42` — to
// a file on disk within the configured filesystem root.
//
// The frontend finds the path-shaped tokens; this decides which of them
// are real. Both the Agent window and wash-edit's agent tabs answer their
// FE's probes with it, and resolve a clicked token again with it rather
// than trusting the path the FE sends back.
package pathlink

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	wfs "github.com/sirmick/wash/internal/fs"
)

// MaxProbe caps one probe. A transcript renders a message at a time, and a
// message with more distinct file references than this is a listing nobody
// is going to click through.
const MaxProbe = 64

// Hit is a token that names a file: the absolute path, and the position
// the token carried (zero when it had none).
type Hit struct {
	Token string `json:"token"`
	Path  string `json:"path"`
	Line  int    `json:"line,omitempty"`
	Col   int    `json:"col,omitempty"`
	// Dir marks a folder: it opens in the file manager, not the editor.
	Dir bool `json:"dir,omitempty"`
	// Artifact selects special handling only for sandbox: links in agent output.
	Artifact string `json:"artifact,omitempty"`
}

// The positions a token may end with besides :line and :line:col: a
// :first-last range (the first line is where it opens) and a forge-style
// #L42, #L42C7 or #L42-L60 anchor. web/lib/src/path-links.tsx reads the
// same shapes.
var (
	rangeRE  = regexp.MustCompile(`:([1-9]\d*)-\d+$`)
	anchorRE = regexp.MustCompile(`#L([1-9]\d*)(?:C([1-9]\d*))?(?:-L?\d+(?:C\d+)?)?$`)
)

// Split separates a trailing position from a token: `:line`, `:line:col`,
// `:first-last` or `#L42`-style.
func Split(tok string) (path string, line, col int) {
	if m := anchorRE.FindStringSubmatchIndex(tok); m != nil && m[0] > 0 {
		line, _ = strconv.Atoi(tok[m[2]:m[3]])
		if m[4] >= 0 {
			col, _ = strconv.Atoi(tok[m[4]:m[5]])
		}
		return tok[:m[0]], line, col
	}
	if m := rangeRE.FindStringSubmatchIndex(tok); m != nil && m[0] > 0 {
		line, _ = strconv.Atoi(tok[m[2]:m[3]])
		return tok[:m[0]], line, 0
	}
	path = tok
	if i := strings.LastIndexByte(path, ':'); i > 0 {
		if n, err := strconv.Atoi(path[i+1:]); err == nil && n > 0 {
			path, line = path[:i], n
			if j := strings.LastIndexByte(path, ':'); j > 0 {
				if m, err := strconv.Atoi(path[j+1:]); err == nil && m > 0 {
					path, line, col = path[:j], m, n
				}
			}
		}
	}
	return path, line, col
}

// Resolve uses the conversation folder as a starting point. Only the
// configured filesystem root limits where a user can follow a link.
func Resolve(fs *wfs.FS, base, tok string) (Hit, bool) {
	if tok == "" {
		return Hit{}, false
	}
	return resolve(fs, base, tok, true)
}

// A literal filename wins. Only open the document to locate a heading
// when following a link, never during a transcript probe.
func resolve(fs *wfs.FS, base, tok string, follow bool) (Hit, bool) {
	if h, ok := resolveFile(fs, base, tok); ok {
		return h, true
	}
	name, fragment, found := strings.Cut(tok, "#")
	if !found || fragment == "" {
		return Hit{}, false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdx":
	default:
		return Hit{}, false
	}
	h, ok := resolveFile(fs, base, name)
	if !ok || h.Dir {
		return Hit{}, false
	}
	h.Token = tok
	if follow {
		h.Line = headingLine(h.Path, fragment)
	}
	return h, true
}

func resolveFile(fs *wfs.FS, base, tok string) (Hit, bool) {
	p, line, col := Split(tok)
	sandbox := len(p) >= 8 && strings.EqualFold(p[:8], "sandbox:")
	if sandbox || len(p) >= 5 && strings.EqualFold(p[:5], "file:") {
		u, err := url.Parse(p)
		if err != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !filepath.IsAbs(u.Path) {
			return Hit{}, false
		}
		// A sandbox link always names an absolute path on this host.
		// Reject authorities, opaque references and queries, even empty ones.
		if sandbox && (u.Host != "" || u.ForceQuery || !strings.HasPrefix(p[8:], "/") || strings.HasPrefix(u.Path, "//")) {
			return Hit{}, false
		}
		p = u.Path
	}
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return Hit{}, false
		}
		p = filepath.Join(home, p[1:])
	case !filepath.IsAbs(p):
		if !filepath.IsAbs(base) {
			return Hit{}, false
		}
		p = filepath.Join(base, p)
	}
	p, err := fs.Confine(p)
	if err != nil {
		return Hit{}, false
	}
	if fs.Root() != "" {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			return Hit{}, false
		}
		root, err := filepath.EvalSymlinks(fs.Root())
		if err != nil || !Inside(root, real) {
			return Hit{}, false
		}
	}
	info, err := os.Stat(p)
	if err != nil || !(info.Mode().IsRegular() || info.IsDir()) {
		return Hit{}, false
	}
	hit := Hit{Token: tok, Path: p, Line: line, Col: col, Dir: info.IsDir()}
	if sandbox && !hit.Dir {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".bmp", ".ico", ".svg", ".tiff", ".tif":
			hit.Artifact = "image"
		case ".html", ".htm":
			hit.Artifact = "html"
		}
	}
	return hit, true
}

// ArtifactPath rechecks the original token at read time, including symlink
// confinement. Never turn a transcript probe into a general file server.
func ArtifactPath(fs *wfs.FS) func(string) (string, error) {
	return func(token string) (string, error) {
		h, ok := resolve(fs, "", token, false)
		if !ok || h.Artifact == "" {
			return "", errors.New("missing or inaccessible agent artifact")
		}
		return h.Path, nil
	}
}

// UseFiles samples only on click. A probe over a long transcript should
// never read the contents of every file mentioned in it.
func (h Hit) UseFiles() bool {
	if h.Dir {
		return true
	}
	switch strings.ToLower(filepath.Ext(h.Path)) {
	case ".pdf", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".zip", ".gz", ".xz", ".tar", ".7z", ".rar", ".mp3", ".mp4", ".wav", ".ogg", ".webm", ".docx", ".xlsx", ".pptx":
		return true
	}
	f, err := os.Open(h.Path)
	if err != nil {
		return true
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() > wfs.EditorReadLimit {
		return true
	}
	var buf [8192]byte
	n, err := io.ReadFull(f, buf[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return true
	}
	b := buf[:n]
	if wfs.LooksBinary(b) {
		return true
	}
	// The sample may end part way through a UTF-8 character.
	for len(b) > 0 {
		if n == len(buf) && !utf8.FullRune(b) {
			break
		}
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			return true
		}
		b = b[size:]
	}
	return false
}

// Probe resolves up to MaxProbe tokens and returns the ones that are files.
func Probe(fs *wfs.FS, base string, toks []string) []Hit {
	hits := []Hit{}
	for i, tok := range toks {
		if i >= MaxProbe {
			break
		}
		if h, ok := resolve(fs, base, tok, false); ok {
			hits = append(hits, h)
		}
	}
	return hits
}

// Inside reports whether p is base or below it; both are clean and absolute.
func Inside(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
