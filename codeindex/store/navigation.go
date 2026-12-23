package store

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sirmick/wash/codeindex/model"
)

func declaration(source []byte, d model.Definition, pkg string) (string, string) {
	a, b := d.Range.Start.Byte, d.Range.End.Byte
	if a < 0 || a >= b || b > int64(len(source)) {
		return "", d.Name
	}
	header, _, _ := bytes.Cut(source[a:min(b, a+512)], []byte{'\n'})
	name := d.Name
	line := strings.TrimSpace(string(header))
	// Go receiver types distinguish methods of the same name in one package.
	if d.Kind == "method" && strings.HasPrefix(line, "func (") {
		if receiver, _, ok := strings.Cut(line[6:], ")"); ok {
			fields := strings.Fields(receiver)
			if len(fields) > 0 {
				name = strings.TrimPrefix(fields[len(fields)-1], "*") + "." + name
			}
		}
	}
	if pkg != "" {
		name = pkg + "." + name
	}
	return strings.ToValidUTF8(line, "�"), name
}

func ident(ch rune) bool {
	return ch == '_' || ch == '$' || unicode.IsLetter(ch) || unicode.IsDigit(ch)
}

// Older index facts describe the whole declaration. Limit the clickable
// region to the name in its header, never its body or an arbitrary substring.
func nameSpan(src []byte, d model.Definition) (int64, int64, bool) {
	a, b := d.Range.Start.Byte, d.Range.End.Byte
	if a < 0 || a >= b || b > int64(len(src)) || d.Name == "" {
		return 0, 0, false
	}
	region := src[a:min(b, a+1024)]
	if d.Kind == "method" && bytes.HasPrefix(region, []byte("func (")) {
		if idx := bytes.IndexByte(region, ')'); idx >= 0 {
			region = region[idx+1:]
			a += int64(idx + 1)
		}
	}
	if idx := bytes.IndexAny(region, "{\n"); idx >= 0 {
		region = region[:idx]
	}
	for len(region) > 0 {
		k := bytes.Index(region, []byte(d.Name))
		if k < 0 {
			break
		}
		end := k + len(d.Name)
		before, _ := utf8.DecodeLastRune(region[:k])
		after, _ := utf8.DecodeRune(region[end:])
		if !ident(before) && !ident(after) {
			return a + int64(k), a + int64(end), true
		}
		region = region[end:]
		a += int64(end)
	}
	return 0, 0, false
}

func (s *snapshot) sourceLinks(ctx context.Context, f *model.FileFacts, src []byte, left, right int64) ([]model.SourceLink, error) {
	const maxLinks = 512
	var links []model.SourceLink
	for _, d := range f.Definitions {
		if d.Range.End.Byte <= left || d.Range.Start.Byte >= right {
			continue
		}
		a, b, ok := nameSpan(src, d)
		if !ok || a < left || b > right {
			continue
		}
		sig, _ := declaration(src, d, "")
		links = append(links, model.SourceLink{Start: a, End: b, Name: d.Name, Kind: d.Kind, Signature: sig, State: model.Confirmed,
			Targets: []model.RelatedNode{{ID: d.ID, Name: d.Name, Kind: d.Kind, Path: f.File.Path}}})
		if len(links) >= maxLinks {
			break
		}
	}
	refs := map[string]int{}
	parents := map[string]bool{}
	for _, r := range f.References {
		if len(links) >= maxLinks {
			break
		}
		if r.Kind != model.Calls || r.Range.Start.Byte < left || r.Range.End.Byte > right {
			continue
		}
		// Match the identifier at the end of a plain call expression (e.g. sdk.Call).
		// A dynamic expression such as table[key]() has no single name to link.
		a, b := r.Range.Start.Byte, r.Range.End.Byte
		if a < 0 || b <= a || b > int64(len(src)) {
			continue
		}
		name := strings.TrimSpace(r.WrittenTarget)
		if i := strings.LastIndexAny(name, ".:"); i >= 0 {
			name = name[i+1:]
		}
		if name == "" || len(name) > 512 || strings.IndexFunc(name, func(c rune) bool { return !ident(c) }) >= 0 || !bytes.HasSuffix(src[a:b], []byte(name)) {
			continue
		}
		parent := r.Container
		if parent == "" {
			parent = f.File.ID
		}
		parents[string(parent)] = true
		refs[string(r.ID)] = len(links)
		links = append(links, model.SourceLink{Start: b - int64(len(name)), End: b, Name: name, Kind: "call", State: model.Unresolved})
	}
	if len(refs) > 0 {
		// Constrain the traversal to the indexed callers first, then match each
		// reference by its evidence ID. Spelling alone never establishes a target.
		raw, err := json.Marshal(parents)
		if err != nil {
			return nil, err
		}
		rows, err := s.tx.QueryContext(ctx, `SELECT x.id,d.id,d.name,d.decl,f.path,b.package,e.state
 FROM edges e JOIN fact_index x ON x.nid=e.ev JOIN fact_index d ON d.nid=e.dst
 JOIN files f ON f.fid=d.fid JOIN bodies b ON b.fid=d.fid
 WHERE e.kind='calls' AND e.src IN (SELECT nid FROM fact_index WHERE id IN (SELECT unhex(key) FROM json_each(?)))
 ORDER BY x.id,f.path,d.id`, string(raw))
		if err != nil {
			return nil, classifyContext(ctx, err)
		}
		defer rows.Close()
		for rows.Next() {
			var ev, id, path []byte
			var node model.RelatedNode
			var state model.EdgeState
			if err = rows.Scan(&ev, &id, &node.Name, &node.Kind, &path, &node.Package, &state); err != nil {
				return nil, classify(err)
			}
			i, ok := refs[string(publicID(ev))]
			if !ok {
				continue
			}
			link := &links[i]
			if len(link.Targets) >= 16 {
				link.Partial = true
				continue
			}
			node.ID = publicID(id)
			node.Path = model.Path(path)
			link.State = state
			link.Targets = append(link.Targets, node)
		}
		if err = rows.Err(); err != nil {
			return nil, classifyContext(ctx, err)
		}
	}
	sort.Slice(links, func(i, j int) bool { return links[i].Start < links[j].Start })
	return links, nil
}
