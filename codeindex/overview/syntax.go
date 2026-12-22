package overview

import (
	"github.com/BurntSushi/toml"
	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/sirmick/wash/codeindex/model"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type cargoManifest struct {
	Package   map[string]any
	Workspace map[string]any
	Lib       map[string]any
	Bin       []struct{ Name, Path string }
}

func cargo(src []byte) (cargoManifest, bool) {
	var c cargoManifest
	_, err := toml.Decode(string(src), &c)
	return c, err == nil
}
func source(f model.FileFacts) []byte {
	var b []byte
	chunks := append([]model.TextChunk(nil), f.Chunks...)
	sort.Slice(chunks, func(i, j int) bool { return chunks[i].Range.Start.Byte < chunks[j].Range.Start.Byte })
	for _, c := range chunks {
		b = append(b, c.Text...)
	}
	return b
}

// Only manifest-backed Rust bin paths are executable candidates. Cargo's
// default src/main.rs is recognized unless autobins is explicitly disabled.
func rustTargets(files []model.FileFacts) map[string][]model.ID {
	out := map[string][]model.ID{}
	for _, f := range files {
		if path.Base(string(f.File.Path)) != "Cargo.toml" {
			continue
		}
		c, ok := cargo(source(f))
		if !ok {
			continue
		}
		dir := path.Dir(string(f.File.Path))
		for _, bin := range c.Bin {
			if bin.Path != "" {
				target := path.Join(dir, bin.Path)
				out[target] = append(out[target], f.File.ID)
			}
		}
		if c.Package != nil && c.Package["autobins"] != false {
			target := path.Join(dir, "src/main.rs")
			out[target] = append(out[target], f.File.ID)
		}
	}
	for target, ids := range out {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		unique := ids[:0]
		for _, id := range ids {
			if len(unique) == 0 || unique[len(unique)-1] != id {
				unique = append(unique, id)
			}
		}
		out[target] = unique
	}
	return out
}

var innerNoMain = regexp.MustCompile(`^#!\s*\[\s*no_main\s*\]$`)

func rustSyntax(src []byte) (bool, map[int64]bool) {
	entries := map[int64]bool{}
	e := grammars.DetectLanguageByName("rust")
	p := gts.NewParser(e.Language())
	tree, err := p.Parse(src)
	if err != nil || tree == nil {
		return false, entries
	}
	defer tree.Release()
	if tree.ParseStoppedEarly() || tree.RootNode().HasError() {
		return false, entries
	}
	noMain := false
	root := tree.RootNode()
	for i := 0; i < root.NamedChildCount(); i++ {
		n := root.NamedChild(i)
		switch n.Type(tree.Language()) {
		case "inner_attribute_item":
			if innerNoMain.MatchString(n.Text(src)) {
				noMain = true
			}
		case "function_item":
			entries[int64(n.StartByte())] = true
		}
	}
	return noMain, entries
}
func goSyntax(src []byte) (map[int64]bool, string, bool) {
	entries := map[int64]bool{}
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, "source.go", src, parser.ParseComments)
	if err != nil || f.Name.Name != "main" {
		return entries, "", false
	}
	conditions, err := effectiveGoConstraints(src)
	if err != nil {
		return entries, "", false
	}

	dispatch := false
	argv0 := false
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 {
			if fn, ok := call.Fun.(*ast.SelectorExpr); ok && fn.Sel.Name == "Base" {
				if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Name == "filepath" {
					if idx, ok := call.Args[0].(*ast.IndexExpr); ok {
						if arg, ok := idx.X.(*ast.SelectorExpr); ok && arg.Sel.Name == "Args" {
							if pkg, ok := arg.X.(*ast.Ident); ok && pkg.Name == "os" {
								if v, ok := idx.Index.(*ast.BasicLit); ok && v.Value == "0" {
									argv0 = true
								}
							}
						}
					}
				}
			}
		}

		if sw, ok := n.(*ast.SwitchStmt); ok {
			if id, ok := sw.Tag.(*ast.Ident); ok && id.Name == "name" {
				dispatch = true
			}
		}
		return true
	})
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "main" {
			entries[int64(set.Position(fn.Pos()).Offset)] = true
		}
	}
	return entries, strings.Join(conditions, "; "), dispatch && argv0
}
func moduleName(src []byte) string {
	if strings.Contains(string(src), "/*") || strings.ContainsRune(string(src), '`') {
		return ""
	} // go.mod module directives are one physical line; reject uncertain forms.
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//") {
			continue
		}
		line, _, _ = strings.Cut(line, "//")
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			name := fields[1]
			if strings.HasPrefix(name, "\"") {
				v, e := strconv.Unquote(name)
				if e != nil {
					return ""
				}
				name = v
			}
			return name
		}
	}
	return ""
}
