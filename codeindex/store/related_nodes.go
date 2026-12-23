package store

import (
	"context"
	"encoding/json"
	"sort"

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
	rows, err := s.tx.QueryContext(ctx, "SELECT n.id,f.path,n.decl,n.name,b.package FROM fact_index n JOIN files f USING(fid) JOIN bodies b USING(fid) WHERE n.id IN (SELECT unhex(value) FROM json_each(?)) ORDER BY n.id", string(raw))
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer rows.Close()
	nodes := make([]model.RelatedNode, 0, len(ids))
	for rows.Next() {
		var n model.RelatedNode
		var path, id []byte
		if err = rows.Scan(&id, &path, &n.Kind, &n.Name, &n.Package); err != nil {
			return nil, classifyContext(ctx, err)
		}
		n.ID = publicID(id)
		n.Path = model.Path(path)
		if n.Name == "" {
			n.Package = ""
		}
		nodes = append(nodes, n)
	}
	if err = rows.Err(); err != nil {
		return nil, classifyContext(ctx, err)
	}
	return nodes, nil
}
