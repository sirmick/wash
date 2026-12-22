package extract

import (
	"context"
	gts "github.com/odvcencio/gotreesitter"
	"github.com/sirmick/wash/codeindex/model"
	"strings"
)

func hasPack(lang string) bool {
	switch lang {
	case "go", "python", "javascript", "typescript", "tsx", "rust", "c", "cpp":
		return true
	}
	return false
}

// syntaxPack records written expressions, including receivers, without resolving them.
func syntaxPack(ctx context.Context, f *model.FileFacts, root *gts.Node, lang *gts.Language, src []byte, lines lineIndex) error {
	if !hasPack(f.File.Language) {
		return nil
	}
	// Use one explicit pack for calls instead of mixing tag-query span conventions.
	f.References = nil
	stack := []*gts.Node{root}
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		typ := n.Type(lang)
		kind := model.EdgeKind("")
		var target *gts.Node
		switch typ {
		case "call_expression", "call":
			kind = model.Calls
			target = n.ChildByFieldName("function", lang)
		case "import_spec", "import_statement", "import_from_statement", "use_declaration", "preproc_include":
			kind = model.Imports
			target = n
		}
		if target != nil && kind != "" {
			written := target.Text(src)
			r, _ := lines.span(int64(target.StartByte()), int64(target.EndByte()))
			ref := model.Reference{ID: model.ReferenceID(f.File.Path, f.File.Content, Version, string(kind), written, r), File: f.File.ID, Kind: kind, WrittenTarget: written, Range: r}
			if kind == model.Imports {
				ref.ImportContext = written
			} else if i := strings.LastIndexAny(written, ".:"); i > 0 {
				ref.Receiver = written[:i]
			}
			f.References = append(f.References, ref)
		}
		for i := n.ChildCount() - 1; i >= 0; i-- {
			stack = append(stack, n.Child(i))
		}
	}
	return nil
}
