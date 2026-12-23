package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"

	"github.com/sirmick/wash/codeindex/model"
)

// Normal resolver output has one evidence fact per edge and one lookup per
// reference, including misses. Store those joins once. Custom publishers may
// supply other provenance or lookup records, which must round-trip verbatim.
type graphMeta struct {
	Resolver     string
	Scope        model.Digest
	Custom       bool
	Dependencies []model.LookupDependency `json:",omitempty"`
	Diagnostics  []model.Diagnostic       `json:",omitempty"`
	Digest       model.Digest
}

func graphHeader(ctx context.Context, tx *sql.Tx) (g graphMeta, err error) {
	err = loadPayload(ctx, tx, "resolution", &g)
	return
}

func (p *Publication) key(ctx context.Context, id model.ID) (any, error) {
	if id == "" {
		return nil, nil
	}
	if key, ok := p.keys[id]; ok {
		return key, nil
	}
	var nid int64
	e := p.tx.QueryRowContext(ctx, "SELECT nid FROM fact_index WHERE id=?", idBytes(id)).Scan(&nid)
	if errors.Is(e, sql.ErrNoRows) {
		return string(id), nil
	}
	if e == nil {
		p.keys[id] = nid
	}
	return nid, classifyContext(ctx, e)
}

func (p *Publication) writeEdges(ctx context.Context, fs []model.FileFacts, r model.ResolutionResult, meta graphMeta) error {
	owners := map[model.ID]int64{}
	for _, f := range fs {
		fid := p.ids[f.File.Path]
		owners[f.File.ID] = fid
		for _, d := range f.Definitions {
			owners[d.ID] = fid
		}
		for _, ref := range f.References {
			owners[ref.ID] = fid
		}
	}
	b := batch{tx: p.tx, prefix: "INSERT INTO edges VALUES ", tuple: "(?,?,?,?,?,?,?,?)"}
	for _, e := range r.Edges {
		from, err := p.key(ctx, e.From)
		if err != nil {
			return err
		}
		to, err := p.key(ctx, e.To)
		if err != nil {
			return err
		}
		var ev any
		var extra []byte
		if !meta.Custom && len(e.Provenance.Evidence) == 1 && e.Provenance.Method == "syntax" && e.Provenance.Version == meta.Resolver {
			ev, err = p.key(ctx, e.Provenance.Evidence[0])
			if err != nil {
				return err
			}
			if _, ok := ev.(int64); !ok {
				return api(model.InvalidArgument, "missing edge evidence")
			}
		} else {
			extra, err = json.Marshal(e)
			if err != nil {
				return classify(err)
			}
		}
		if err = b.add(ctx, owners[e.From], from, to, string(e.Kind), string(e.State), e.ExternalTarget, ev, extra); err != nil {
			return err
		}
	}
	return b.flush(ctx)
}

const edgeSQL = `SELECT e.src,e.dst,a.id,b.id,e.kind,e.state,e.external,x.id,e.extra
 FROM edges e LEFT JOIN fact_index a ON a.nid=e.src
 LEFT JOIN fact_index b ON b.nid=e.dst LEFT JOIN fact_index x ON x.nid=e.ev `

func walkEdges(ctx context.Context, tx *sql.Tx, meta graphMeta, where string, args []any, visit func(model.Edge, any, any)) error {
	rows, err := tx.QueryContext(ctx, edgeSQL+where, args...)
	if err != nil {
		return classifyContext(ctx, err)
	}
	defer rows.Close()
	for rows.Next() {
		var edge model.Edge
		var from, to any
		var a, b, x, extra []byte
		if err = rows.Scan(&from, &to, &a, &b, &edge.Kind, &edge.State, &edge.ExternalTarget, &x, &extra); err != nil {
			return classifyContext(ctx, err)
		}
		if len(extra) > 0 {
			if err = json.Unmarshal(extra, &edge); err != nil {
				return classify(err)
			}
		} else {
			if len(a) != 32 || (to != nil && len(b) != 32) || len(x) != 32 {
				return api(model.IOFailure, "dangling graph endpoint")
			}
			edge.From, edge.To = publicID(a), publicID(b)
			edge.Provenance = model.Provenance{Method: "syntax", Version: meta.Resolver, Evidence: []model.ID{publicID(x)}}
			edge.ID = model.EdgeID(edge.From, edge.To, edge.ExternalTarget, edge.Kind, edge.State, edge.Provenance)
		}
		visit(edge, from, to)
	}
	return classifyContext(ctx, rows.Err())
}

func (s *snapshot) adjacent(ctx context.Context, r model.RelatedRequest) ([]model.Edge, error) {
	meta, err := graphHeader(ctx, s.tx)
	if err != nil {
		return nil, err
	}
	var nid int64
	err = s.tx.QueryRowContext(ctx, "SELECT nid FROM fact_index WHERE id=?", idBytes(r.ID)).Scan(&nid)
	var first any = nid
	if errors.Is(err, sql.ErrNoRows) {
		first = string(r.ID)
	} else if err != nil {
		return nil, classifyContext(ctx, err)
	}
	visited := map[any]bool{first: true}
	front := []any{first}
	seen := map[model.ID]bool{}
	edges := []model.Edge{}
	for depth := 0; depth < r.Depth && len(front) > 0; depth++ {
		// One indexed frontier query per hop. NULL never becomes a vertex.
		raw, err := json.Marshal(front)
		if err != nil {
			return nil, classify(err)
		}
		args := []any{string(raw)}
		where := "e.src IN (SELECT value FROM json_each(?))"
		if r.Direction == model.Incoming {
			where = "e.dst IN (SELECT value FROM json_each(?))"
		}
		if r.Direction == model.Both {
			where += " OR e.dst IN (SELECT value FROM json_each(?))"
			args = append(args, string(raw))
		}
		where = " WHERE (" + where + ")"
		if !r.IncludeCandidates {
			where += " AND e.state NOT IN ('candidate','unresolved')"
		}
		if len(r.Kinds) > 0 {
			kinds, _ := json.Marshal(r.Kinds)
			where += " AND e.kind IN (SELECT value FROM json_each(?))"
			args = append(args, string(kinds))
		}
		front = nil
		err = walkEdges(ctx, s.tx, meta, where, args, func(e model.Edge, from, to any) {
			if seen[e.ID] {
				return
			}
			seen[e.ID] = true
			edges = append(edges, e)
			for _, id := range []any{from, to} {
				if id != nil && !visited[id] {
					visited[id] = true
					front = append(front, id)
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	return edges, nil
}

// Rebuild the public dependency view for explicit maintenance exports only.
// Matches are exactly the non-empty destinations witnessed by the reference.
func readResolution(ctx context.Context, tx *sql.Tx, fs []model.FileFacts) (model.ResolutionResult, error) {
	meta, err := graphHeader(ctx, tx)
	if err != nil {
		return model.ResolutionResult{}, err
	}
	r := model.ResolutionResult{Dependencies: meta.Dependencies, Diagnostics: meta.Diagnostics}
	matches := map[model.ID][]model.ID{}
	err = walkEdges(ctx, tx, meta, "", nil, func(e model.Edge, _, _ any) {
		r.Edges = append(r.Edges, e)
		if !meta.Custom && e.To != "" && e.Kind != model.Contains {
			for _, id := range e.Provenance.Evidence {
				matches[id] = append(matches[id], e.To)
			}
		}
	})
	if err != nil {
		return model.ResolutionResult{}, err
	}
	if !meta.Custom {
		for _, f := range fs {
			for _, ref := range f.References {
				r.Dependencies = append(r.Dependencies, model.LookupDependency{Reference: ref.ID, Name: ref.WrittenTarget, Scope: ref.Scope, ScopeVersion: meta.Scope, Matches: matches[ref.ID]})
			}
		}
	}
	return resolution(r), nil
}
