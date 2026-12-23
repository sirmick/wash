package store

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"sort"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

func (s *snapshot) relatedNodes(ctx context.Context, focus model.ID, edges []model.Edge) ([]model.RelatedNode, error) {
	set := map[model.ID]bool{focus: true}
	for _, edge := range edges {
		set[edge.From] = true
		set[edge.To] = true
	}
	delete(set, "")
	if len(set) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	// Use a single bound parameter even for pages with many distinct endpoints.
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.tx.QueryContext(ctx, "SELECT id,path,kind,data FROM fact_index WHERE id IN (SELECT value FROM json_each(?)) ORDER BY id", string(raw))
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer rows.Close()
	nodes := make([]model.RelatedNode, 0, len(ids))
	for rows.Next() {
		var n model.RelatedNode
		var path, data []byte
		if err = rows.Scan(&n.ID, &path, &n.Kind, &data); err != nil {
			return nil, classifyContext(ctx, err)
		}
		n.Path = model.Path(path)
		switch n.Kind {
		case "definition":
			var d model.Definition
			if err = json.Unmarshal(data, &d); err != nil {
				return nil, classifyContext(ctx, err)
			}
			n.Name, n.Kind = d.Name, d.Kind
		case "reference":
			var r model.Reference
			if err = json.Unmarshal(data, &r); err != nil {
				return nil, classifyContext(ctx, err)
			}
			n.Name = r.WrittenTarget
		}
		nodes = append(nodes, n)
	}
	if err = rows.Err(); err != nil {
		return nil, classifyContext(ctx, err)
	}
	// Read only the package clause from indexed bytes. Directory basenames
	// and import aliases are not reliable Go package names.
	packages := map[model.Path]string{}
	for i, n := range nodes {
		if n.Name == "" || !strings.HasSuffix(string(n.Path), ".go") {
			continue
		}
		if _, ok := packages[n.Path]; !ok {
			var src []byte
			if err = s.tx.QueryRowContext(ctx, "SELECT substr(source,1,16384) FROM files WHERE path=?", []byte(n.Path)).Scan(&src); err != nil {
				return nil, classifyContext(ctx, err)
			}
			packages[n.Path] = ""
			if f, e := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly); e == nil {
				packages[n.Path] = f.Name.Name
			}
		}
		nodes[i].Package = packages[n.Path]
	}
	return nodes, nil
}
