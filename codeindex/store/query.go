package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	if r.Root != s.st.Root.AbsolutePath {
		return model.StatusResult{}, api(model.InvalidArgument, "root mismatch")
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
	fs, e := rowsFacts(ctx, s.tx, "files")
	if e != nil {
		return out, e
	}
	out.Meta = s.meta()
	out.Components = []model.Component{}
	out.EntryPoints = []model.EntryPoint{}
	if s.s.options.OverviewBuilder != nil {
		out.Components, out.EntryPoints = s.s.options.OverviewBuilder(fs, s.st.Resolution)
	}
	sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].ID < out.Components[j].ID })
	sort.Slice(out.EntryPoints, func(i, j int) bool { return out.EntryPoints[i].Definition < out.EntryPoints[j].Definition })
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
	args := []any{r.Text}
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
		return out, api(model.InvalidArgument, "invalid full text query")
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
			return model.SearchResult{}, classify(e)
		}
		if len(txt) > 16384 {
			txt = txt[:16384]
		}
		h.Excerpt = model.Text(txt)
		out.Hits = append(out.Hits, h)
	}
	if e = rows.Err(); e != nil {
		return model.SearchResult{}, classify(e)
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
		found := false
		for _, c := range s.st.History.Changes {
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
		out.Location = model.Location{Root: s.st.Root, Path: h.Path, GitObject: h.Blob, Content: b.Content}
		out.Excerpt = model.Text(b.Bytes)
		out.ExcerptRange = &b.Range
		out.Truncated = b.Truncated
		return out, nil
	}
	fs, e := rowsFacts(ctx, s.tx, "files")
	if e != nil {
		return out, e
	}
	var file *model.FileRecord
	var selected *model.Range
	for _, f := range fs {
		f := f
		if f.File.ID == r.ID {
			file = &f.File
			break
		}
		for _, d := range f.Definitions {
			if d.ID == r.ID {
				d := d
				out.Definition = &d
				selected = &d.Range
				file = &f.File
				break
			}
		}
		for _, v := range f.References {
			if v.ID == r.ID {
				v := v
				out.Reference = &v
				selected = &v.Range
				file = &f.File
				break
			}
		}
		if file != nil {
			break
		}
	}
	if file == nil {
		return model.InspectResult{}, api(model.NotFound, "fact not found")
	}
	var src []byte
	if e = s.tx.QueryRowContext(ctx, "SELECT source FROM files WHERE path=?", []byte(file.Path)).Scan(&src); e != nil {
		return model.InspectResult{}, classify(e)
	}
	out.File = file
	out.Location = model.Location{Root: s.st.Root, Path: file.Path, Content: file.Content, Range: selected}
	a, b := int64(0), int64(len(src))
	if selected != nil {
		a, b = selected.Start.Byte, selected.End.Byte
	}
	if a < 0 || b > int64(len(src)) {
		return model.InspectResult{}, api(model.Internal, "stored span outside source")
	}
	left, right := a, b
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
	if r.Depth < 0 || r.Depth > 32 || (r.Direction != model.Incoming && r.Direction != model.Outgoing && r.Direction != model.Both) {
		return out, api(model.InvalidArgument, "invalid direction/depth")
	}
	key := r
	key.PageRequest = model.PageRequest{}
	key.Revision = ""
	off, n, e := page(r.Query, r.PageRequest, key)
	if e != nil {
		return out, e
	}
	front := map[model.ID]bool{r.ID: true}
	seen := map[model.ID]model.Edge{}
	for depth := 0; depth < r.Depth; depth++ {
		nextFront := map[model.ID]bool{}
		for _, edge := range s.st.Resolution.Edges {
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
	return out, nil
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
	out.CoverageHistory = s.st.History.Coverage
	commits := ordered(s.st.History.Commits)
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
		for _, c := range s.st.History.Changes {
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
		for _, ch := range s.st.History.Changes {
			if ch.Commit == c.ObjectID && (r.Path == "" || r.Path == ch.Path) {
				out.Changes = append(out.Changes, ch)
			}
		}
	}
	return out, nil
}
