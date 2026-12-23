package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

// Explore modes return actual file and definition IDs. The default Search
// contract keeps the original chunk ranking for existing API consumers.
func (s *snapshot) explore(ctx context.Context, r model.SearchRequest, key any, off, n int) (model.SearchResult, error) {
	var out model.SearchResult
	if r.Corpus != model.CurrentSource || (r.SymbolKind != "" && r.Mode != "symbols") {
		return out, api(model.InvalidArgument, "source mode or symbol filter is incompatible with this search")
	}
	if r.Mode != "all" && r.Mode != "files" && r.Mode != "symbols" && r.Mode != "text" {
		return out, api(model.InvalidArgument, "unknown search mode")
	}
	var parts []string
	var filters []any
	const cols = `n.id AS match_id,n.fid,n.slot,f.path AS match_path,f.record`
	filter := ""
	if r.Language != "" {
		filter += " AND json_extract(f.record,'$.language')=?"
		filters = append(filters, r.Language)
	}
	if r.PathPrefix != "" {
		filter += " AND substr(f.path,1,?)=?"
		filters = append(filters, len(r.PathPrefix), []byte(r.PathPrefix))
	}
	// Add filters independently to every arm before the shared cursor and limit.
	var args []any
	if r.Mode == "all" || r.Mode == "files" {
		parts = append(parts, `SELECT 'file' AS category,`+cols+`,CASE WHEN lower(CAST(f.path AS TEXT))=lower(?) THEN 0 ELSE 2 END AS priority,0 AS rankscore
 FROM files f JOIN fact_index n USING(fid) WHERE n.kind=? AND instr(lower(CAST(f.path AS TEXT)),lower(?))>0
 AND json_extract(f.record,'$.disposition') IN ('indexed','text_only','unsupported')`+filter)
		args = append(args, r.Text, fileNode, r.Text)
		args = append(args, filters...)
	}
	if r.Mode == "all" || r.Mode == "symbols" {
		arm := `SELECT 'symbol' AS category,` + cols + `,CASE WHEN lower(n.name)=lower(?) THEN 1 ELSE 3 END AS priority,0 AS rankscore
 FROM fact_index n JOIN files f USING(fid) WHERE n.kind=? AND (instr(lower(n.name),lower(?))>0`
		args = append(args, r.Text, definitionNode, r.Text)
		if dot := strings.LastIndexByte(r.Text, '.'); dot > 0 && dot < len(r.Text)-1 && !strings.ContainsAny(r.Text, "/ ") {
			ids, err := s.qualified(ctx, r.Text, r.Text[dot+1:])
			if err != nil {
				return out, err
			}
			arm += " OR n.nid IN (SELECT value FROM json_each(?))"
			args = append(args, ids)
		}
		arm += ")" + filter
		args = append(args, filters...)
		if r.SymbolKind != "" {
			arm += " AND n.decl=?"
			args = append(args, r.SymbolKind)
		}
		parts = append(parts, arm)
	}
	if r.Mode == "all" || r.Mode == "text" {
		expr := literalQuery(r.Text)
		if r.Mode == "text" {
			expr = "text : (" + expr + ")"
		}
		arm := `SELECT 'text' AS category,` + cols + `,4 AS priority,bm25(current_fts) AS rankscore
 FROM current_fts JOIN chunks c ON c.rowid=current_fts.rowid JOIN files f ON c.fid=f.fid
 JOIN fact_index n ON n.id=unhex(c.id) WHERE current_fts MATCH ?` + filter
		args = append(args, expr)
		args = append(args, filters...)
		if r.Mode == "all" {
			// A path match already includes the file outline.
			arm += " AND instr(lower(CAST(f.path AS TEXT)),lower(?))=0"
			args = append(args, r.Text)
		}
		parts = append(parts, arm)
	}
	query := strings.Join(parts, " UNION ALL ") + " ORDER BY priority,rankscore,match_path,slot,match_id LIMIT ? OFFSET ?"
	rows, err := s.tx.QueryContext(ctx, query, append(args, n+1, off)...)
	if err != nil {
		return out, classifyContext(ctx, err)
	}
	defer rows.Close()
	type match struct {
		kind                string
		id, path, record    []byte
		fid, slot, priority int
		score               float64
	}
	var matches []match
	for rows.Next() {
		var m match
		if err = rows.Scan(&m.kind, &m.id, &m.fid, &m.slot, &m.path, &m.record, &m.priority, &m.score); err != nil {
			return out, classify(err)
		}
		matches = append(matches, m)
	}
	if err = rows.Err(); err != nil {
		return out, classifyContext(ctx, err)
	}
	out.Meta = s.meta()
	out.Hits = []model.SearchHit{}
	if len(matches) > n {
		out.Page = next(s.st.Revision, key, off+n, off+n+1)
		matches = matches[:n]
	}
	// Never unpack a file for every match in the entire repository. Fetch
	// details only for this page, reusing adjacent hits in the same file.
	var last int
	var facts model.FileFacts
	var source []byte
	var pkg string
	for _, m := range matches {
		var rec model.FileRecord
		if err = json.Unmarshal(m.record, &rec); err != nil {
			return out, classify(err)
		}
		h := model.SearchHit{ID: publicID(m.id), Kind: m.kind, Score: -m.score, Location: &model.Location{Root: s.st.Root, Path: rec.Path, Content: rec.Content}}
		switch m.kind {
		case "file":
			if h.Symbols, err = s.outline(ctx, m.fid); err != nil {
				return out, err
			}
		case "symbol":
			if m.fid != last {
				var packed []byte
				if err = s.tx.QueryRowContext(ctx, "SELECT facts,source,package FROM bodies WHERE fid=?", m.fid).Scan(&packed, &source, &pkg); err != nil {
					return out, classifyContext(ctx, err)
				}
				if facts, err = unpackFacts(m.record, packed, source); err != nil {
					return out, classify(err)
				}
				last = m.fid
			}
			if m.slot < 0 || m.slot >= len(facts.Definitions) {
				return out, api(model.Internal, "missing definition")
			}
			d := facts.Definitions[m.slot]
			h.Location.Range = &d.Range
			signature, qualified := declaration(source, d, pkg)
			h.Symbols = []model.SymbolSummary{{Extractor: d.Extractor, ID: d.ID, Name: qualified, Kind: d.Kind, Line: d.Range.Start.Line + 1}}
			h.Excerpt = model.Text(signature)
		case "text":
			h.FileID = rec.ID
			var raw, text []byte
			if err = s.tx.QueryRowContext(ctx, `SELECT span,substr(source,start+1,min(size,16384)) FROM chunks JOIN bodies USING(fid) WHERE chunks.fid=? AND chunks.id=?`, m.fid, string(h.ID)).Scan(&raw, &text); err != nil {
				return out, classifyContext(ctx, err)
			}
			if err = json.Unmarshal(raw, &h.Location.Range); err != nil {
				return out, classify(err)
			}
			h.Excerpt = text
		}
		out.Hits = append(out.Hits, h)
	}
	return out, nil
}

// Name lookup narrows the set before reading Go receiver types. Match both
// Background.Generate and inference.Background.Generate before pagination.
func (s *snapshot) qualified(ctx context.Context, query, name string) (string, error) {
	rows, err := s.tx.QueryContext(ctx, `SELECT n.nid,n.slot,n.decl,b.package,f.record,b.facts,b.source
 FROM fact_index n JOIN files f USING(fid) JOIN bodies b USING(fid)
 WHERE n.kind=? AND n.name=? COLLATE NOCASE AND b.package<>''`, definitionNode, name)
	if err != nil {
		return "", classifyContext(ctx, err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var nid int64
		var slot int
		var decl, pkg string
		var record, packed, src []byte
		if err = rows.Scan(&nid, &slot, &decl, &pkg, &record, &packed, &src); err != nil {
			return "", classify(err)
		}
		if strings.EqualFold(pkg+"."+name, query) {
			ids = append(ids, nid)
			continue
		}
		if decl != "method" {
			continue
		}
		f, err := unpackFacts(record, packed, src)
		if err != nil {
			return "", classify(err)
		}
		if slot < 0 || slot >= len(f.Definitions) {
			return "", api(model.Internal, "missing method")
		}
		_, method := declaration(src, f.Definitions[slot], "")
		if strings.EqualFold(query, method) || strings.EqualFold(query, pkg+"."+method) {
			ids = append(ids, nid)
		}
	}
	if err = rows.Err(); err != nil {
		return "", classifyContext(ctx, err)
	}
	raw, err := json.Marshal(ids)
	return string(raw), err
}

func (s *snapshot) outline(ctx context.Context, fid int) ([]model.SymbolSummary, error) {
	rows, err := s.tx.QueryContext(ctx, "SELECT id,name,decl FROM fact_index WHERE fid=? AND kind=? ORDER BY slot LIMIT 8", fid, definitionNode)
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer rows.Close()
	var symbols []model.SymbolSummary
	for rows.Next() {
		var id []byte
		var sym model.SymbolSummary
		if err = rows.Scan(&id, &sym.Name, &sym.Kind); err != nil {
			return nil, classify(err)
		}
		sym.ID = publicID(id)
		symbols = append(symbols, sym)
	}
	return symbols, classifyContext(ctx, rows.Err())
}
