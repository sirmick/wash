package extract

import (
	"bytes"
	"context"
	"sort"

	"github.com/sirmick/wash/codeindex/model"
)

type Tag struct {
	Name, Kind string
	Line       int64
}

// The CLI reports a line, not a byte column. Do not match a short tag
// inside a type or keyword earlier on that line (e.g. i in int).
func tagOffset(line []byte, name string) int {
	ident := func(b byte) bool {
		return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 128
	}
	for i := 0; i < len(line); {
		n := bytes.Index(line[i:], []byte(name))
		if n < 0 {
			break
		}
		i += n
		end := i + len(name)
		if (i == 0 || !ident(line[i-1])) && (end == len(line) || !ident(line[end])) {
			return i
		}
		i++
	}
	return -1
}

// Supplement after scope and link extraction. A tag is a name location,
// not evidence for a new lexical scope or call target.
func Supplement(ctx context.Context, f *model.FileFacts, src []byte, tags []Tag) error {
	if len(tags) == 0 || f.File.Disposition != model.DispositionIndexed {
		return nil
	}
	lines, err := indexLines(ctx, src)
	if err != nil {
		return err
	}
	type key struct {
		name string
		line int64
	}
	seen := map[key]bool{}
	for _, d := range f.Definitions {
		seen[key{d.Name, d.Range.Start.Line}] = true
		// The syntax node may start on the preceding return type or annotation.
		if d.Range.End.Line > d.Range.Start.Line {
			body := src[d.Range.Start.Byte:d.Range.End.Byte]
			if n := tagOffset(body, d.Name); n >= 0 {
				seen[key{d.Name, d.Range.Start.Line + int64(bytes.Count(body[:n], []byte{'\n'}))}] = true
			}
		}
	}
	for _, t := range tags {
		line := t.Line - 1
		k := key{t.Name, line}
		if line < 0 || line >= int64(len(lines.starts)) || seen[k] || t.Name == "" || t.Kind == "" {
			continue
		}
		start, end := lines.starts[line], lines.size
		if line+1 < int64(len(lines.starts)) {
			end = lines.starts[line+1] - 1
		}
		n := tagOffset(src[start:end], t.Name)
		if n < 0 {
			continue
		}
		start += int64(n)
		r, err := lines.span(start, start+int64(len(t.Name)))
		if err != nil {
			return err
		}
		id := model.DefinitionID(f.File.Path, f.File.Content, f.Versions.Extractor, t.Name, t.Kind, r)
		f.Definitions = append(f.Definitions, model.Definition{ID: id, File: f.File.ID, Name: t.Name, Kind: t.Kind, Range: r, Extractor: "ctags"})
		f.File.CtagsSymbols++
		seen[k] = true
	}
	if f.File.CtagsSymbols > 0 {
		f.Capabilities.Definitions = model.Capability{Support: model.Partial, Reason: "Supplemented with Universal Ctags", Version: Version}
		sort.Slice(f.Definitions, func(i, j int) bool { return f.Definitions[i].ID < f.Definitions[j].ID })
	}
	return nil
}
