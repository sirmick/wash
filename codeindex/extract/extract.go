// Package extract produces deterministic syntax facts without compiler-resolution claims.
package extract

import (
	"context"
	"fmt"
	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
	"strings"
	"sync/atomic"
)

const Version = "tags-scopes-v1"
const GrammarVersion = "gotreesitter-da7c6cf2afe6"
const ResolverVersion = "conservative-v1"

type Extractor struct{}

func New() *Extractor { return &Extractor{} }

var _ model.Extractor = (*Extractor)(nil)

func (e *Extractor) Capabilities(language string) model.Capabilities {
	no := model.Capability{Support: model.Unsupported, Reason: "no validated language pack", Version: Version}
	c := model.Capabilities{Text: model.Capability{Support: model.Supported, Version: Version}, Parse: no, Definitions: no, Calls: no, Imports: no, Resolution: model.Capability{Support: model.Partial, Reason: "syntax containment only; calls remain unresolved", Version: ResolverVersion}}
	if ent := grammars.DetectLanguageByName(strings.ToLower(language)); ent != nil {
		c.Parse = model.Capability{Support: model.Partial, Reason: "grammar recovery; see per-file diagnostics", Version: GrammarVersion}
		if q := grammars.ResolveTagsQuery(*ent); q != "" {
			c.Definitions = model.Capability{Support: model.Partial, Reason: "registry resolved tag query coverage", Version: Version}
			if strings.Contains(q, "reference.call") {
				c.Calls = model.Capability{Support: model.Partial, Reason: "registry call captures only", Version: Version}
			}
		}
	}
	if hasPack(strings.ToLower(language)) {
		c.Calls = model.Capability{Support: model.Partial, Reason: "explicit syntax pack; no dispatch resolution", Version: Version}
		c.Imports = model.Capability{Support: model.Partial, Reason: "written import statements only", Version: Version}
	}
	return c
}
func (e *Extractor) Extract(ctx context.Context, in model.FileInput) (model.FileFacts, error) {
	f := model.FileFacts{File: in.File, Versions: in.Versions}
	if err := ctx.Err(); err != nil {
		return f, err
	}
	if err := in.File.Path.Validate(); err != nil {
		return f, err
	}
	f.File.ID = model.FileID(f.File.Path)
	f.File.Content = model.HashContent(in.Content)
	f.File.Size = int64(len(in.Content))
	f.File.LinkTarget = append([]byte(nil), in.File.LinkTarget...)
	f.Versions.Extractor = Version
	f.Versions.Grammar = GrammarVersion
	f.Versions.Resolver = ResolverVersion
	ent := grammars.DetectLanguageByName(strings.ToLower(in.File.Language))
	if in.File.Language == "" {
		ent = grammars.DetectLanguage(string(in.File.Path))
		if ent == nil {
			line, _, _ := strings.Cut(string(in.Content), "\n")
			ent = grammars.DetectLanguageByShebang(line)
		}
	}
	if ent != nil {
		f.File.Language = ent.Name
	}
	f.Capabilities = e.Capabilities(f.File.Language)
	// Every byte is owned by one chunk, including malformed and unknown-language text.
	for start := 0; start < len(in.Content); {
		end := start + 8192
		if end > len(in.Content) {
			end = len(in.Content)
		}
		for end < len(in.Content) && in.Content[end]&0xc0 == 0x80 {
			end++
		}
		r, _ := model.RangeFor(in.Content, int64(start), int64(end))
		f.Chunks = append(f.Chunks, model.TextChunk{ID: model.ChunkID(f.File.Path, f.File.Content, Version, r), Range: r, Text: append([]byte(nil), in.Content[start:end]...)})
		start = end
	}
	if ent == nil {
		f.File.Disposition = model.DispositionTextOnly
		f.File.Reason = "no registered grammar"
		return f, nil
	}
	f.File.Disposition = model.DispositionIndexed
	lang := ent.Language()
	p := gts.NewParser(lang)
	var cancel uint32
	p.SetCancellationFlag(&cancel)
	stop := context.AfterFunc(ctx, func() { atomic.StoreUint32(&cancel, 1) })
	defer stop()
	var tree *gts.Tree
	var err error
	if ent.TokenSourceFactory != nil {
		tree, err = p.ParseWithTokenSource(in.Content, ent.TokenSourceFactory(in.Content, lang))
	} else {
		tree, err = p.Parse(in.Content)
	}
	if err != nil {
		return f, fmt.Errorf("parse %s: %w", f.File.Path, err)
	}
	if tree == nil {
		return f, fmt.Errorf("nil parse tree: %s", f.File.Path)
	}
	defer tree.Release()
	if err := ctx.Err(); err != nil {
		return f, err
	}
	if tree.ParseStoppedEarly() {
		return f, fmt.Errorf("parse stopped early for %s: %v", f.File.Path, tree.ParseStopReason())
	}
	if err = ctx.Err(); err != nil {
		return f, err
	}
	root := tree.RootNode()
	if root.HasError() {
		r, _ := model.RangeFor(in.Content, 0, int64(len(in.Content)))
		f.Diagnostics = append(f.Diagnostics, model.Diagnostic{Code: "parse_error", Severity: model.Warning, Message: "grammar recovered syntax errors; extracted facts may be incomplete", Path: f.File.Path, Range: &r})
	}
	query := grammars.ResolveTagsQuery(*ent)
	if query == "" {
		return f, nil
	}
	q, err := gts.NewQuery(query, lang)
	if err != nil {
		f.Capabilities.Definitions = model.Capability{Support: model.Unsupported, Reason: err.Error(), Version: Version}
		f.Capabilities.Calls = f.Capabilities.Definitions
		f.Diagnostics = append(f.Diagnostics, model.Diagnostic{Code: "query_unsupported", Severity: model.Warning, Message: err.Error(), Path: f.File.Path})
		return f, nil
	}
	seen := map[model.ID]bool{}
	for _, m := range q.ExecuteNode(root, lang, in.Content) {
		if err = ctx.Err(); err != nil {
			return f, err
		}
		name := ""
		for _, c := range m.Captures {
			if c.Name == "name" {
				name = c.Node.Text(in.Content)
			}
		}
		if name == "" {
			continue
		}
		for _, c := range m.Captures {
			r, er := model.RangeFor(in.Content, int64(c.Node.StartByte()), int64(c.Node.EndByte()))
			if er != nil {
				return f, er
			}
			if strings.HasPrefix(c.Name, "definition.") {
				kind := strings.TrimPrefix(c.Name, "definition.")
				id := model.DefinitionID(f.File.Path, f.File.Content, Version, name, kind, r)
				if !seen[id] {
					f.Definitions = append(f.Definitions, model.Definition{ID: id, File: f.File.ID, Name: name, Kind: kind, Range: r})
					seen[id] = true
				}
			}
			if c.Name == "reference.call" {
				id := model.ReferenceID(f.File.Path, f.File.Content, Version, string(model.Calls), name, r)
				if !seen[id] {
					f.References = append(f.References, model.Reference{ID: id, File: f.File.ID, Kind: model.Calls, WrittenTarget: name, Range: r})
					seen[id] = true
				}
			}
		}
	}
	if err := syntaxPack(ctx, &f, root, lang, in.Content); err != nil {
		return f, err
	}
	// Definition extents establish conservative lexical containers; no name lookup is inferred.
	whole, _ := model.RangeFor(in.Content, 0, int64(len(in.Content)))
	fileScope := model.ScopeID(f.File.Path, f.File.Content, Version, "file", "", whole)
	f.Scopes = append(f.Scopes, model.Scope{ID: fileScope, File: f.File.ID, Kind: "file", Range: whole})
	for _, d := range f.Definitions {
		f.Scopes = append(f.Scopes, model.Scope{ID: model.ScopeID(f.File.Path, f.File.Content, Version, d.Kind, d.Name, d.Range), File: f.File.ID, Kind: d.Kind, Name: d.Name, Range: d.Range})
	}
	parent := func(r model.Range) (model.ID, model.ID) {
		sid := fileScope
		var did model.ID
		size := int64(len(in.Content)) + 1
		for i, d := range f.Definitions {
			if d.Range.Start.Byte <= r.Start.Byte && d.Range.End.Byte >= r.End.Byte && (d.Range.Start.Byte != r.Start.Byte || d.Range.End.Byte != r.End.Byte) {
				n := d.Range.End.Byte - d.Range.Start.Byte
				if n < size {
					size = n
					sid = f.Scopes[i+1].ID
					did = d.ID
				}
			}
		}
		return sid, did
	}
	for i := range f.Definitions {
		f.Definitions[i].Scope, _ = parent(f.Definitions[i].Range)
		f.Scopes[i+1].Parent = f.Definitions[i].Scope
	}
	for i := range f.References {
		f.References[i].Scope, f.References[i].Container = parent(f.References[i].Range)
	}
	sort.Slice(f.Definitions, func(i, j int) bool { return f.Definitions[i].ID < f.Definitions[j].ID })
	sort.Slice(f.References, func(i, j int) bool { return f.References[i].ID < f.References[j].ID })
	sort.Slice(f.Scopes, func(i, j int) bool { return f.Scopes[i].ID < f.Scopes[j].ID })
	return f, nil
}
