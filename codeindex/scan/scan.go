// Package scan acquires a complete, root-relative inventory without following links.
package scan

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sirmick/wash/codeindex/model"
)

type Options struct {
	Previous            []model.FileRecord
	TrustCachedLanguage bool // caller has checked detector version and override configuration
	Versions            model.Versions
	DetectLanguage      func(model.Path, []byte) string
}
type Scanner struct{ options Options }

func New(o Options) *Scanner                      { return &Scanner{o} }
func fail(code model.ErrorCode, msg string) error { return &model.APIError{Code: code, Message: msg} }
func stat(i fs.FileInfo) model.Stat {
	s := model.Stat{Mode: uint32(i.Mode()), Size: i.Size(), MTimeNS: i.ModTime().UnixNano()}
	if v, ok := i.Sys().(*syscall.Stat_t); ok {
		s.IdentityKnown = true
		s.Device = uint64(v.Dev)
		s.Inode = v.Ino
		s.CTimeNS = v.Ctim.Sec*1e9 + v.Ctim.Nsec
	}
	return s
}
func equal(a, b model.Stat) bool {
	return a.IdentityKnown && b.IdentityKnown && a.Mode == b.Mode && a.Size == b.Size && a.MTimeNS == b.MTimeNS && a.CTimeNS == b.CTimeNS && a.Device == b.Device && a.Inode == b.Inode
}
func validatePattern(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == ".." {
			return false
		}
		if c != "**" {
			if _, e := path.Match(c, ""); e != nil {
				return false
			}
		}
	}
	return true
}
func glob(p, s []string) bool {
	if len(p) == 0 {
		return len(s) == 0
	}
	if p[0] == "**" {
		return glob(p[1:], s) || (len(s) > 0 && glob(p, s[1:]))
	}
	if len(s) == 0 {
		return false
	}
	ok, _ := path.Match(p[0], s[0])
	return ok && glob(p[1:], s[1:])
}
func excluded(pattern, name string) bool {
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	return glob(strings.Split(pattern, "/"), strings.Split(name, "/"))
}
func language(p model.Path) string {
	return map[string]string{".go": "go", ".py": "python", ".rs": "rust", ".c": "c", ".h": "c", ".cpp": "cpp", ".hpp": "cpp", ".js": "javascript", ".mjs": "javascript", ".ts": "typescript", ".tsx": "tsx", ".sh": "bash", ".ex": "elixir", ".exs": "elixir", ".erl": "erlang", ".java": "java", ".rb": "ruby", ".lua": "lua", ".json": "json", ".md": "markdown"}[strings.ToLower(path.Ext(string(p)))]
}
func (s *Scanner) Scan(ctx context.Context, r model.ScanRequest, emit func(model.FileInput) error) (inv model.ScanInventory, err error) {
	if !filepath.IsAbs(r.Root) || filepath.Clean(r.Root) != r.Root || emit == nil {
		return inv, fail(model.InvalidArgument, "absolute clean root and callback required")
	}
	rootInfo, rootErr := os.Lstat(r.Root)
	if rootErr != nil || !rootInfo.IsDir() {
		return inv, fail(model.InvalidArgument, "root must be an existing directory, not a symlink")
	}
	for _, p := range r.Exclusions {
		if !validatePattern(p) {
			return inv, fail(model.InvalidArgument, "invalid exclusion pattern")
		}
	}
	gitFiles, e := ignoredInventory(ctx, r.Root)
	if e != nil {
		if ctx.Err() != nil {
			return inv, fail(model.Canceled, "scan canceled")
		}
		return inv, fail(model.IOFailure, e.Error())
	}
	prior := map[model.Path]model.FileRecord{}
	for _, f := range s.options.Previous {
		prior[f.Path] = f
	}
	err = filepath.WalkDir(r.Root, func(full string, d fs.DirEntry, walkErr error) (result error) {
		if ctx.Err() != nil {
			return fail(model.Canceled, "scan canceled")
		}
		if walkErr != nil {
			return fail(model.IOFailure, "source traversal failed")
		}
		if full == r.Root {
			return nil
		}
		rel, e := filepath.Rel(r.Root, full)
		if e != nil {
			return e
		}
		p := model.Path(filepath.ToSlash(rel))
		// Git administrative data is outside the source inventory.
		if p == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if !gitFiles.dirs[string(p)] {
				return filepath.SkipDir
			}
			return nil
		}
		if !gitFiles.files[string(p)] {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return fail(model.IOFailure, "source stat failed")
		}
		a := stat(info)
		f := model.FileRecord{ID: model.FileID(p), Path: p, Kind: model.Regular, Source: model.WorkingTree, Size: info.Size(), Stat: a, Language: language(p), Disposition: model.DispositionUnsupported, Reason: "parser capability determined by extractor"}
		if v, ok := r.LanguageOverrides[string(p)]; ok {
			f.Language = v
		}
		recorded := false
		defer func() {
			if result != nil && !recorded {
				f.Disposition = model.DispositionError
				f.Reason = result.Error()
				inv.Files = append(inv.Files, f)
				inv.Diagnostics = append(inv.Diagnostics, model.Diagnostic{Code: "source_read", Severity: model.Error, Message: "source acquisition failed", Path: p})
			}
		}()
		var content []byte
		for _, pat := range r.Exclusions {
			if excluded(pat, string(p)) {
				f.Disposition = model.DispositionSkipped
				f.Reason = "excluded: " + pat
				f.ExclusionReason = f.Reason
				break
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			f.Kind = model.Symlink
			t, e := os.Readlink(full)
			if e != nil {
				return fail(model.IOFailure, "read link failed")
			}
			f.LinkTarget = []byte(t)
			f.Content = model.HashContent(f.LinkTarget)
			f.Disposition = model.DispositionSkipped
			if f.Reason == "parser capability determined by extractor" {
				f.Reason = "symlink not followed"
			}
		} else if !info.Mode().IsRegular() {
			f.Disposition = model.DispositionSkipped
			f.Reason = "nonregular file"
		} else if f.Disposition != model.DispositionSkipped {
			old, ok := prior[p]
			if ok && !r.Verify && !old.Stat.RacyClean && equal(a, old.Stat) && a.MTimeNS < old.Stat.ValidationWatermarkNS && a.CTimeNS < old.Stat.ValidationWatermarkNS && (s.options.TrustCachedLanguage || old.Language == f.Language) {
				f = old
				f.Stat = a
				f.Stat.ValidationWatermarkNS = old.Stat.ValidationWatermarkNS
			} else {
				start := time.Now().UnixNano()
				file, e := os.Open(full)
				if e != nil {
					return fail(model.IOFailure, "source open failed")
				}
				before, e := file.Stat()
				if e != nil {
					file.Close()
					return fail(model.IOFailure, "source stat failed")
				}
				if !equal(a, stat(before)) {
					file.Close()
					return fail(model.IOFailure, "source changed before read")
				}
				content, e = readContent(ctx, file)
				after, e2 := file.Stat()
				file.Close()
				live, e3 := os.Lstat(full)
				if ctx.Err() != nil {
					return fail(model.Canceled, "scan canceled")
				}
				if e != nil || e2 != nil || e3 != nil {
					return fail(model.IOFailure, "source read failed")
				}
				if !equal(a, stat(after)) || !equal(a, stat(live)) || int64(len(content)) != a.Size {
					return fail(model.IOFailure, "source changed during read")
				}
				if content == nil {
					content = []byte{}
				}
				f.Content = model.HashContent(content)
				f.Stat.ValidationWatermarkNS = start
				// A full one-second window conservatively covers coarse timestamp filesystems.
				f.Stat.RacyClean = a.MTimeNS >= start-int64(time.Second) || a.CTimeNS >= start-int64(time.Second)
				if bytes.IndexByte(content, 0) >= 0 {
					f.Disposition = model.DispositionBinary
					f.Reason = "NUL byte in content"
				} else if s.options.DetectLanguage != nil {
					f.Language = s.options.DetectLanguage(p, content)
					if v, ok := r.LanguageOverrides[string(p)]; ok {
						f.Language = v
					}
				}
			}
		}
		inv.Files = append(inv.Files, f)
		recorded = true
		if e := emit(model.FileInput{File: f, Content: content, Versions: s.options.Versions}); e != nil {
			if ctx.Err() != nil {
				return fail(model.Canceled, "scan canceled")
			}
			return e
		}
		if ctx.Err() != nil {
			return fail(model.Canceled, "scan canceled")
		}
		return nil
	})
	if ctx.Err() != nil {
		err = fail(model.Canceled, "scan canceled")
	}
	inv.Complete = err == nil
	return
}

func readContent(ctx context.Context, r io.Reader) ([]byte, error) {
	out := make([]byte, 0)
	buf := make([]byte, 64*1024)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		n, e := r.Read(buf)
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
	}
}
