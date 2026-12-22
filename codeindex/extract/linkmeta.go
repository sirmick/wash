package extract

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/sirmick/wash/codeindex/model"
)

// linkInfo is the v1 encoding in Reference.ImportContext and the file Scope.Name.
// Unknown/missing encodings are deliberately not resolved.
type linkInfo struct {
	V           int        `json:"v"`
	Form        string     `json:"form,omitempty"`
	Path        string     `json:"path,omitempty"`
	Alias       string     `json:"alias,omitempty"`
	Package     string     `json:"package,omitempty"`
	Definitions []model.ID `json:"definitions,omitempty"`
}

func encodeLink(m linkInfo) string { m.V = 1; b, _ := json.Marshal(m); return string(b) }
func decodeLink(s string) linkInfo {
	var m linkInfo
	if json.Unmarshal([]byte(s), &m) != nil || m.V != 1 {
		return linkInfo{}
	}
	return m
}
func definitionAt(f *model.FileFacts, name string, start, end int64) model.ID {
	for _, d := range f.Definitions {
		if d.Name == name && d.Range.Start.Byte >= start && d.Range.End.Byte <= end {
			return d.ID
		}
	}
	return ""
}
func fileMeta(f *model.FileFacts, m linkInfo) {
	for i := range f.Scopes {
		if f.Scopes[i].Kind == "file" {
			f.Scopes[i].Name = encodeLink(m)
		}
	}
}
func linkMetadata(f *model.FileFacts, src []byte, root *gts.Node, lang *gts.Language) {
	if len(f.Diagnostics) > 0 {
		return
	}
	if f.File.Language == "go" {
		goMetadata(f, src)
		return
	}
	switch f.File.Language {
	case "javascript", "typescript", "tsx":
		jsMetadata(f, src, root, lang)
	}
}
func goMetadata(f *model.FileFacts, src []byte) {
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, "", src, 0)
	if err != nil {
		return
	}
	offset := func(p token.Pos) int64 { return int64(fs.Position(p).Offset) }
	funcs := map[*ast.Object]model.ID{}
	exports := []model.ID{}
	for _, decl := range tree.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Recv == nil {
			id := definitionAt(f, d.Name.Name, offset(d.Pos()), offset(d.End()))
			if id != "" {
				funcs[d.Name.Obj] = id
				if ast.IsExported(d.Name.Name) {
					exports = append(exports, id)
				}
			}
		}
	}
	fileMeta(f, linkInfo{Form: "go-file", Package: tree.Name.Name, Definitions: exports})
	imports := map[int64]linkInfo{}
	for _, im := range tree.Imports {
		p, e := strconv.Unquote(im.Path.Value)
		if e != nil {
			continue
		}
		alias := ""
		if im.Name != nil {
			alias = im.Name.Name
		}
		imports[offset(im.Pos())] = linkInfo{Form: "go-import", Path: p, Alias: alias}
	}
	calls := map[int64]linkInfo{}
	ast.Inspect(tree, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		m := linkInfo{Form: "blocked"}
		switch x := c.Fun.(type) {
		case *ast.Ident:
			if id := funcs[x.Obj]; id != "" {
				m = linkInfo{Form: "lexical", Definitions: []model.ID{id}}
			}
		case *ast.SelectorExpr:
			if x.X != nil {
				if id, ok := x.X.(*ast.Ident); ok && id.Obj == nil && ast.IsExported(x.Sel.Name) {
					m = linkInfo{Form: "go-selector", Alias: id.Name, Path: x.Sel.Name}
				}
			}
		}
		calls[offset(c.Fun.Pos())] = m
		return true
	})
	for i := range f.References {
		r := &f.References[i]
		m := linkInfo{Form: "blocked"}
		if r.Kind == model.Imports {
			if x, ok := imports[r.Range.Start.Byte]; ok {
				m = x
			}
		} else if x, ok := calls[r.Range.Start.Byte]; ok {
			m = x
		}
		r.ImportContext = encodeLink(m)
	}
}

type jsBinding struct {
	name  string
	scope *gts.Node
	id    model.ID
}

func jsMetadata(f *model.FileFacts, src []byte, root *gts.Node, lang *gts.Language) {
	var bindings []jsBinding
	scopes := map[*gts.Node]*gts.Node{}
	nodes := map[int64]*gts.Node{}
	imports := map[int64]linkInfo{}
	unstable := map[string]bool{}
	dynamic := false
	var walk func(*gts.Node, *gts.Node)
	var names func(*gts.Node, *gts.Node)
	names = func(n, s *gts.Node) {
		if n == nil {
			return
		}
		if n.Type(lang) == "identifier" || n.Type(lang) == "shorthand_property_identifier_pattern" {
			bindings = append(bindings, jsBinding{n.Text(src), s, ""})
			return
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			names(n.NamedChild(i), s)
		}
	}
	walk = func(n, s *gts.Node) {
		typ := n.Type(lang)
		outer := s
		switch typ {
		case "program", "statement_block", "function_declaration", "function_expression", "generator_function_declaration", "generator_function", "arrow_function", "method_definition", "catch_clause", "for_statement", "for_in_statement":
			s = n
			scopes[s] = outer
		}
		switch typ {
		case "function_declaration":
			name := n.ChildByFieldName("name", lang)
			if name != nil {
				bindings = append(bindings, jsBinding{name.Text(src), outer, definitionAt(f, name.Text(src), int64(n.StartByte()), int64(n.EndByte()))})
			}
		case "generator_function_declaration", "function_signature":
			names(n.ChildByFieldName("name", lang), outer)
		case "generator_function":
			names(n.ChildByFieldName("name", lang), s)
		case "function_expression":
			names(n.ChildByFieldName("name", lang), s)
		case "variable_declarator":
			// Conservative function-wide suppression also covers var hoisting.
			bs := s
			for bs != nil && bs.Type(lang) != "program" && bs.Type(lang) != "function_declaration" && bs.Type(lang) != "function_expression" && bs.Type(lang) != "arrow_function" && bs.Type(lang) != "method_definition" {
				bs = scopes[bs]
			}
			names(n.ChildByFieldName("name", lang), bs)
		case "assignment_expression", "augmented_assignment_expression", "update_expression":
			target := n.ChildByFieldName("left", lang)
			if target == nil {
				target = n.ChildByFieldName("argument", lang)
			}
			if target != nil {
				before := len(bindings)
				names(target, nil)
				for _, b := range bindings[before:] {
					unstable[b.name] = true
				}
				bindings = bindings[:before]
			}
		case "with_statement":
			dynamic = true
		case "import_statement":
			if source := n.ChildByFieldName("source", lang); source != nil {
				v := source.Text(src)
				if len(v) >= 2 && !strings.Contains(v, "\\") {
					imports[int64(n.StartByte())] = linkInfo{Form: "js-import", Path: v[1 : len(v)-1]}
				}
			}
		case "formal_parameters", "required_parameter", "optional_parameter":
			names(n, s)
		case "arrow_function":
			names(n.ChildByFieldName("parameter", lang), s)
		case "catch_clause":
			names(n.ChildByFieldName("parameter", lang), s)
		case "class_declaration", "enum_declaration":
			names(n.ChildByFieldName("name", lang), s)
		case "import_clause":
			names(n, s)
		}
		if typ == "call_expression" {
			target := n.ChildByFieldName("function", lang)
			if target != nil && !strings.Contains(n.Text(src), "?.") {
				nodes[int64(target.StartByte())] = s
				if target.Text(src) == "eval" {
					dynamic = true
				}
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), s)
		}
	}
	walk(root, nil)
	for i := range f.References {
		r := &f.References[i]
		m := linkInfo{Form: "blocked"}
		if r.Kind == model.Imports {
			if im, ok := imports[r.Range.Start.Byte]; ok {
				m = im
			}
		} else if r.Receiver == "" && !unstable[r.WrittenTarget] && !dynamic {
			for s := nodes[r.Range.Start.Byte]; s != nil; s = scopes[s] {
				found := false
				var ids []model.ID
				blocked := false
				for _, b := range bindings {
					if b.scope == s && b.name == r.WrittenTarget {
						found = true
						if b.id == "" {
							blocked = true
						} else {
							ids = append(ids, b.id)
						}
					}
				}
				if found {
					if !blocked {
						m = linkInfo{Form: "lexical", Definitions: ids}
					}
					break
				}
			}
		}
		r.ImportContext = encodeLink(m)
	}
}
