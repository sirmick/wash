package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

type cursor struct {
	Revision model.Revision
	Key      model.Digest
	Offset   int
}

func page(q model.Query, p model.PageRequest, key any) (int, int, error) {
	if p.Limit < 0 || p.Limit > 500 {
		return 0, 0, api(model.InvalidArgument, "limit outside 0..500")
	}
	limit := p.Limit
	if limit == 0 {
		limit = 50
	}
	offset := 0
	if p.Cursor != "" {
		b, e := base64.RawURLEncoding.DecodeString(p.Cursor)
		var c cursor
		if e != nil || json.Unmarshal(b, &c) != nil || q.Revision == "" || c.Revision != q.Revision || c.Key != keyHash(key) || c.Offset < 0 {
			return 0, 0, api(model.InvalidArgument, "cursor does not match request")
		}
		offset = c.Offset
	}
	return offset, limit, nil
}
func keyHash(k any) model.Digest { b, _ := encode(k); return model.HashContent(b) }
func next(rev model.Revision, key any, end, total int) model.Page {
	p := model.Page{}
	if end < total {
		b, _ := encode(cursor{rev, keyHash(key), end})
		p.NextCursor = base64.RawURLEncoding.EncodeToString(b)
		p.Truncated = true
	}
	return p
}
func bounds(n, off, limit int) (int, int) {
	if off > n {
		off = n
	}
	end := off + limit
	if end > n {
		end = n
	}
	return off, end
}
func (s *snapshot) Status(ctx context.Context, r model.StatusRequest) (model.StatusResult, error) {
	if ctx.Err() != nil {
		return model.StatusResult{}, classify(ctx.Err())
	}
	if r.Root != s.st.Root.AbsolutePath {
		return model.StatusResult{}, api(model.InvalidArgument, "root mismatch")
	}
	var alive int
	if e := s.tx.QueryRowContext(ctx, "SELECT 1").Scan(&alive); e != nil {
		return model.StatusResult{}, classifyContext(ctx, e)
	}
	return model.StatusResult{Meta: s.meta(), Indexed: s.st.Revision != "", Freshness: model.Unknown, LastScanNS: s.st.ScanNS}, nil
}
func (s *snapshot) Overview(ctx context.Context, r model.OverviewRequest) (model.OverviewResult, error) {
	out := model.OverviewResult{}
	if e := s.check(ctx, r.Query); e != nil {
		return out, e
	}
	key := []string{"overview", r.Root}
	off, n, e := page(r.Query, r.PageRequest, key)
	if e != nil {
		return out, e
	}
	out, e = s.buildOverview(ctx)
	if e != nil {
		return model.OverviewResult{}, e
	}
	a, b := bounds(len(out.Components), off, n)
	out.Page = next(s.st.Revision, key, b, len(out.Components))
	out.Components = out.Components[a:b]
	return out, nil
}
func (s *snapshot) Search(ctx context.Context, r model.SearchRequest) (model.SearchResult, error) {
	out := model.SearchResult{}
	if e := s.check(ctx, r.Query); e != nil {
		return out, e
	}
	if r.Corpus == "" {
		r.Corpus = model.CurrentSource
	}
	if r.Corpus != model.CurrentSource && r.Corpus != model.HistoryMessages {
		return out, api(model.InvalidArgument, "unknown search corpus")
	}
	if strings.ContainsRune(r.Text, 0) {
		return out, api(model.InvalidArgument, "search text contains NUL")
	}
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	key := r
	key.PageRequest = model.PageRequest{}
	key.Revision = ""
	off, n, e := page(r.Query, r.PageRequest, key)
	if e != nil {
		return out, e
	}
	if strings.TrimSpace(r.Text) == "" {
		return out, api(model.InvalidArgument, "search text required")
	}
	table := "current_fts"
	columns := "id,path,span,text,-bm25(current_fts),(SELECT json_extract(record,'$.content') FROM files WHERE files.path=current_fts.path)"
	where := ""
	args := []any{literalQuery(r.Text)}
	if r.Corpus == model.HistoryMessages {
		table = "history_fts"
		columns = "id,text,-bm25(history_fts)"
		if r.Language != "" || r.PathPrefix != "" {
			return out, api(model.InvalidArgument, "history search does not accept source filters")
		}
	} else {
		if r.Language != "" {
			where += " AND language=?"
			args = append(args, r.Language)
		}
		if r.PathPrefix != "" {
			where += " AND substr(path,1,?)=?"
			args = append(args, len(r.PathPrefix), []byte(r.PathPrefix))
		}
	}
	args = append(args, n+1, off)
	rows, e := s.tx.QueryContext(ctx, "SELECT "+columns+" FROM "+table+" WHERE "+table+" MATCH ?"+where+" ORDER BY bm25("+table+"),id LIMIT ? OFFSET ?", args...)
	if e != nil {
		return out, classifyContext(ctx, e)
	}
	defer rows.Close()
	out.Meta = s.meta()
	out.Hits = []model.SearchHit{}
	for rows.Next() {
		var h model.SearchHit
		var txt string
		if r.Corpus == model.HistoryMessages {
			e = rows.Scan(&h.Commit, &txt, &h.Score)
			h.ID = model.ID(h.Commit)
		} else {
			var p, span []byte
			var content model.Digest
			e = rows.Scan(&h.ID, &p, &span, &txt, &h.Score, &content)
			var rg model.Range
			json.Unmarshal(span, &rg)
			h.Location = &model.Location{Root: s.st.Root, Path: model.Path(p), Range: &rg, Content: content}
		}
		if e != nil {
			return model.SearchResult{}, classifyContext(ctx, e)
		}
		if len(txt) > 16384 {
			txt = txt[:16384]
		}
		h.Excerpt = model.Text(txt)
		out.Hits = append(out.Hits, h)
	}
	if e = rows.Err(); e != nil {
		return model.SearchResult{}, classifyContext(ctx, e)
	}
	if len(out.Hits) > n {
		out.Hits = out.Hits[:n]
		out.Page = next(s.st.Revision, key, off+n, off+n+1)
	}
	return out, nil
}
func (s *snapshot) Inspect(ctx context.Context, r model.InspectRequest) (model.InspectResult, error) {
	out := model.InspectResult{}
	if e := s.check(ctx, r.Query); e != nil {
		return out, e
	}
	if e := r.Validate(); e != nil {
		return out, e
	}
	out.Meta = s.meta()
	if r.Historical != nil {
		h := r.Historical
		var history model.HistoryBatch
		if e := loadPayload(ctx, s.tx, "history", &history); e != nil {
			return model.InspectResult{}, e
		}
		found := false
		for _, c := range history.Changes {
			if c.Commit == h.Commit && c.ParentOrdinal == h.ParentOrdinal && c.Path == h.Path {
				blob := c.BeforeBlob
				if h.Side == model.AfterChange {
					blob = c.AfterBlob
				}
				found = blob != "" && blob == h.Blob
				break
			}
		}
		if !found {
			return model.InspectResult{}, api(model.NotFound, "historical witness not retained")
		}
		if s.s.options.ReadBlob == nil {
			return model.InspectResult{}, api(model.UnsupportedOperation, "blob provider unavailable")
		}
		b, e := s.s.options.ReadBlob(ctx, model.BlobRequest{Root: r.Root, ObjectID: h.Blob, StartByte: h.StartByte, MaxBytes: r.MaxBytes, ContextLines: r.ContextLines})
		if e != nil {
			return model.InspectResult{}, e
		}
		if b.ObjectID != h.Blob {
			return model.InspectResult{}, api(model.Internal, "blob provider returned wrong object")
		}
		out.Historical = h
		out.Location = &model.Location{Root: s.st.Root, Path: h.Path, GitObject: h.Blob, Content: b.Content}
		out.Excerpt = model.Text(b.Bytes)
		out.ExcerptRange = &b.Range
		out.Truncated = b.Truncated
		return out, nil
	}
	var record, data, src []byte
	var kind string
	e := s.tx.QueryRowContext(ctx, "SELECT files.record,fact_index.data,fact_index.kind,files.source FROM fact_index JOIN files ON files.path=fact_index.path WHERE fact_index.id=?", string(r.ID)).Scan(&record, &data, &kind, &src)
	if errors.Is(e, sql.ErrNoRows) {
		return s.inspectNode(ctx, r)
	}
	if e != nil {
		return model.InspectResult{}, classifyContext(ctx, e)
	}
	file := new(model.FileRecord)
	if e = json.Unmarshal(record, file); e != nil {
		return model.InspectResult{}, classifyContext(ctx, e)
	}
	var selected *model.Range
	switch kind {
	case "chunk":
		selected = new(model.Range)
		if e = json.Unmarshal(data, selected); e != nil {
			return model.InspectResult{}, classifyContext(ctx, e)
		}
	case "definition":
		out.Definition = new(model.Definition)
		if e = json.Unmarshal(data, out.Definition); e != nil {
			return model.InspectResult{}, classifyContext(ctx, e)
		}
		selected = &out.Definition.Range
	case "reference":
		out.Reference = new(model.Reference)
		if e = json.Unmarshal(data, out.Reference); e != nil {
			return model.InspectResult{}, classifyContext(ctx, e)
		}
		selected = &out.Reference.Range
	}
	out.File = file
	out.Location = &model.Location{Root: s.st.Root, Path: file.Path, Content: file.Content, Range: selected}
	a, b := int64(0), int64(len(src))
	if selected != nil {
		a, b = selected.Start.Byte, selected.End.Byte
	}
	if a < 0 || b > int64(len(src)) {
		return model.InspectResult{}, api(model.Internal, "stored span outside source")
	}
	left, right := a, b
	if r.ContextLines > 0 {
		for left > 0 && src[left-1] != '\n' {
			left--
		}
		// Half-open spans ending at a line start already include the preceding full line.
		if right == a || right == 0 || src[right-1] != '\n' {
			for right < int64(len(src)) && src[right] != '\n' {
				right++
			}
			if right < int64(len(src)) {
				right++
			}
		}
	}
	for i := 0; i < r.ContextLines; i++ {
		if left > 0 {
			left--
			for left > 0 && src[left-1] != '\n' {
				left--
			}
		}
		if right < int64(len(src)) {
			for right < int64(len(src)) && src[right] != '\n' {
				right++
			}
			if right < int64(len(src)) {
				right++
			}
		}
	}
	max := r.MaxBytes
	if max == 0 {
		max = 16384
	}
	if right-left > int64(max) {
		out.Truncated = true
		if b-a >= int64(max) {
			left = a
			right = a + int64(max)
		} else {
			budget := int64(max) - (b - a)
			after := right - b
			if after > budget {
				after = budget
			}
			before := budget - after
			if before > a-left {
				before = a - left
			}
			left = a - before
			right = b + after
		}
	}
	rg, _ := model.RangeFor(src, left, right)
	out.ExcerptRange = &rg
	out.Excerpt = model.Text(src[left:right])
	return out, nil
}
func (s *snapshot) Related(ctx context.Context, r model.RelatedRequest) (model.RelatedResult, error) {
	out := model.RelatedResult{}
	if e := s.check(ctx, r.Query); e != nil {
		return out, e
	}
	if r.Direction == "" {
		r.Direction = model.Outgoing
	}
	if r.Depth == 0 {
		r.Depth = 1
	}
	if r.Depth < 0 || r.Depth > model.MaxRelatedDepth || (r.Direction != model.Incoming && r.Direction != model.Outgoing && r.Direction != model.Both) {
		return out, api(model.InvalidArgument, "invalid direction/depth")
	}
	key := r
	key.PageRequest = model.PageRequest{}
	key.Revision = ""
	off, n, e := page(r.Query, r.PageRequest, key)
	if e != nil {
		return out, e
	}
	var graph model.ResolutionResult
	if e = loadPayload(ctx, s.tx, "resolution", &graph); e != nil {
		return out, e
	}
	front := map[model.ID]bool{r.ID: true}
	seen := map[model.ID]model.Edge{}
	for depth := 0; depth < r.Depth; depth++ {
		nextFront := map[model.ID]bool{}
		for _, edge := range graph.Edges {
			if !r.IncludeCandidates && (edge.State == model.Candidate || edge.State == model.Unresolved) {
				continue
			}
			ok := len(r.Kinds) == 0
			for _, k := range r.Kinds {
				if edge.Kind == k {
					ok = true
				}
			}
			if !ok {
				continue
			}
			if (r.Direction != model.Incoming && front[edge.From]) || (r.Direction != model.Outgoing && front[edge.To]) {
				seen[edge.ID] = edge
				nextFront[edge.From] = true
				nextFront[edge.To] = true
			}
		}
		front = nextFront
	}
	out.Meta = s.meta()
	out.Edges = []model.Edge{}
	for _, e := range seen {
		out.Edges = append(out.Edges, e)
	}
	sort.Slice(out.Edges, func(i, j int) bool { return out.Edges[i].ID < out.Edges[j].ID })
	a, b := bounds(len(out.Edges), off, n)
	out.Page = next(s.st.Revision, key, b, len(out.Edges))
	out.Edges = out.Edges[a:b]
	out.Nodes, e = s.relatedNodes(ctx, r.ID, out.Edges)
	return out, e
}
func (s *snapshot) History(ctx context.Context, r model.HistoryRequest) (model.HistoryResult, error) {
	out := model.HistoryResult{}
	if e := s.check(ctx, r.Query); e != nil {
		return out, e
	}
	if r.Enrich {
		return out, api(model.UnsupportedOperation, "snapshot cannot enrich history")
	}
	if r.Ref != "" {
		if e := r.Ref.Validate(); e != nil {
			return out, api(model.InvalidArgument, e.Error())
		}
	}
	key := r
	key.PageRequest = model.PageRequest{}
	key.Revision = ""
	off, n, e := page(r.Query, r.PageRequest, key)
	if e != nil {
		return out, e
	}
	out.Meta = s.meta()
	var history model.HistoryBatch
	if e = loadPayload(ctx, s.tx, "history", &history); e != nil {
		return model.HistoryResult{}, e
	}
	out.CoverageHistory = history.Coverage
	commits := ordered(history.Commits)
	allowed := map[string]bool{}
	if r.Ref != "" {
		m := commitMap(commits)
		for _, ref := range out.CoverageHistory.Refs {
			if ref.Name == r.Ref {
				ancestors(ref.ObjectID, m, allowed)
			}
		}
	} else {
		for _, c := range commits {
			allowed[c.ObjectID] = true
		}
	}
	if r.Path != "" {
		paths := map[string]bool{}
		for _, c := range history.Changes {
			if c.Path == r.Path {
				paths[c.Commit] = true
			}
		}
		for id := range allowed {
			if !paths[id] {
				delete(allowed, id)
			}
		}
	}
	filtered := []model.Commit{}
	for _, c := range commits {
		if allowed[c.ObjectID] {
			filtered = append(filtered, c)
		}
	}
	a, b := bounds(len(filtered), off, n)
	out.Page = next(s.st.Revision, key, b, len(filtered))
	out.Commits = filtered[a:b]
	out.Changes = []model.Change{}
	for _, c := range out.Commits {
		for _, ch := range history.Changes {
			if ch.Commit == c.ObjectID && (r.Path == "" || r.Path == ch.Path) {
				out.Changes = append(out.Changes, ch)
			}
		}
	}
	return out, nil
}

// Search text consists of whitespace-separated literal phrases ANDed together.
// FTS Unicode tokenization (not byte-exact punctuation matching) governs results.
func literalQuery(text string) string {
	terms := strings.Fields(text)
	for i, t := range terms {
		terms[i] = "\"" + strings.ReplaceAll(t, "\"", "\"\"") + "\""
	}
	return strings.Join(terms, " AND ")
}
func mergeDiagnostics(a, b []model.Diagnostic) []model.Diagnostic {
	all := append(append([]model.Diagnostic{}, a...), b...)
	sort.Slice(all, func(i, j int) bool { x, _ := encode(all[i]); y, _ := encode(all[j]); return string(x) < string(y) })
	out := []model.Diagnostic{}
	for _, d := range all {
		if len(out) == 0 || !same(out[len(out)-1], d) {
			out = append(out, d)
		}
	}
	return out
}

// buildOverview is unpaged so Inspect can reach any component returned on any page.
func (s *snapshot) buildOverview(ctx context.Context) (model.OverviewResult, error) {
	out := model.OverviewResult{Meta: s.meta(), Components: []model.Component{}, EntryPoints: []model.EntryPoint{}}
	if s.s.options.OverviewBuilder != nil {
		fs, e := rowsFacts(ctx, s.tx, "files")
		if e != nil {
			return model.OverviewResult{}, e
		}
		var graph model.ResolutionResult
		if e = loadPayload(ctx, s.tx, "resolution", &graph); e != nil {
			return model.OverviewResult{}, e
		}
		built, e := s.s.options.OverviewBuilder(fs, graph)
		if e != nil {
			return model.OverviewResult{}, classifyContext(ctx, e)
		}
		if ctx.Err() != nil {
			return model.OverviewResult{}, classify(ctx.Err())
		}
		out.Components = append([]model.Component{}, built.Components...)
		out.EntryPoints = append([]model.EntryPoint{}, built.EntryPoints...)
		out.Diagnostics = mergeDiagnostics(out.Diagnostics, built.Diagnostics)
	}
	sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].ID < out.Components[j].ID })
	sort.Slice(out.EntryPoints, func(i, j int) bool { return out.EntryPoints[i].Definition < out.EntryPoints[j].Definition })
	return out, nil
}
func (s *snapshot) inspectNode(ctx context.Context, r model.InspectRequest) (model.InspectResult, error) {
	if oid(string(r.ID)) {
		var raw []byte
		e := s.tx.QueryRowContext(ctx, `SELECT value FROM payloads,json_each(payloads.data,'$.commits') WHERE payloads.name='history' AND json_extract(value,'$.object_id')=?`, string(r.ID)).Scan(&raw)
		if e == nil {
			var commit model.Commit
			if e = json.Unmarshal(raw, &commit); e != nil {
				return model.InspectResult{}, classifyContext(ctx, e)
			}
			return model.InspectResult{Meta: s.meta(), Commit: &commit}, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return model.InspectResult{}, classifyContext(ctx, e)
		}
	}
	overview, e := s.buildOverview(ctx)
	if e != nil {
		return model.InspectResult{}, e
	}
	for _, component := range overview.Components {
		if component.ID == r.ID {
			c := component
			return model.InspectResult{Meta: overview.Meta, Component: &c}, nil
		}
	}
	return model.InspectResult{}, api(model.NotFound, "fact not found")
}
