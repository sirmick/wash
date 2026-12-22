// Package store implements one current SQLite index with transaction-backed reads.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sirmick/wash/codeindex/model"
	_ "modernc.org/sqlite"
)

type Options struct {
	ReadBlob        func(context.Context, model.BlobRequest) (model.BlobResult, error)
	OverviewBuilder func([]model.FileFacts, model.ResolutionResult) ([]model.Component, []model.EntryPoint)
}
type Store struct {
	path    string
	db      *sql.DB
	options Options
	writer  sync.Mutex
}
type state struct {
	Root       model.Root
	Revision   model.Revision
	Manifest   model.Manifest
	Resolution model.ResolutionResult
	Coverage   []model.Coverage
	History    model.HistoryBatch
	ScanNS     int64
}
type publication struct {
	s    *Store
	tx   *sql.Tx
	st   state
	done bool
}
type snapshot struct {
	s  *Store
	tx *sql.Tx
	st state
}

func api(c model.ErrorCode, m string) error { return &model.APIError{Code: c, Message: m} }
func classify(e error) error {
	if e == nil {
		return nil
	}
	var a *model.APIError
	if errors.As(e, &a) {
		return e
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return api(model.Canceled, "operation canceled")
	}
	return api(model.IOFailure, e.Error())
}
func encode(v any) ([]byte, error) { return json.Marshal(v) }
func Open(path string, o Options) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, api(model.InvalidArgument, "absolute database path required")
	}
	u := url.URL{Scheme: "file", Path: path}
	db, e := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(1000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=temp_store(FILE)")
	if e != nil {
		return nil, classify(e)
	}
	_, e = db.Exec(`PRAGMA auto_vacuum=INCREMENTAL; CREATE TABLE IF NOT EXISTS state(id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS files(path BLOB PRIMARY KEY, record BLOB NOT NULL, facts BLOB NOT NULL, source BLOB); CREATE VIRTUAL TABLE IF NOT EXISTS current_fts USING fts5(id UNINDEXED, path UNINDEXED, language UNINDEXED, span UNINDEXED, text); CREATE VIRTUAL TABLE IF NOT EXISTS history_fts USING fts5(id UNINDEXED,text);`)
	if e != nil {
		db.Close()
		return nil, classify(e)
	}
	return &Store{db: db, options: o, path: path}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func readState(ctx context.Context, tx *sql.Tx) (st state, err error) {
	var b []byte
	err = tx.QueryRowContext(ctx, "SELECT data FROM state WHERE id=1").Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	return
}
func checkRoot(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return api(model.InvalidArgument, "absolute clean root required")
	}
	return nil
}
func stale(rev model.Revision) error {
	return &model.APIError{Code: model.StaleRevision, Message: "index revision changed", CurrentRevision: rev}
}
func (s *Store) Begin(ctx context.Context, r model.Root, expected model.Revision) (model.Publication, error) {
	if e := checkRoot(r.AbsolutePath); e != nil {
		return nil, e
	}
	if rel, e := filepath.Rel(r.AbsolutePath, s.path); e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, api(model.InvalidArgument, "index storage must be outside source root")
	}
	if !s.writer.TryLock() {
		return nil, api(model.Busy, "writer active")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		s.writer.Unlock()
		return nil, classify(e)
	}
	cleanup := func(e error) (model.Publication, error) { tx.Rollback(); s.writer.Unlock(); return nil, e }
	// Acquire the SQLite writer before checking the expected revision, including across processes.
	if _, e = tx.ExecContext(ctx, "UPDATE state SET data=data WHERE id=1"); e != nil {
		return cleanup(api(model.Busy, "writer active"))
	}
	st, e := readState(ctx, tx)
	if e != nil {
		return cleanup(classify(e))
	}
	if st.Root.AbsolutePath != "" && st.Root.AbsolutePath != r.AbsolutePath {
		return cleanup(api(model.InvalidArgument, "root does not match index"))
	}
	if st.Revision != expected {
		return cleanup(stale(st.Revision))
	}
	st.Root = r
	if _, e = tx.ExecContext(ctx, "CREATE TEMP TABLE IF NOT EXISTS staging(path BLOB PRIMARY KEY,record BLOB NOT NULL,facts BLOB NOT NULL,source BLOB); DELETE FROM staging;"); e != nil {
		return cleanup(classify(e))
	}
	return &publication{s: s, tx: tx, st: st}, nil
}
func (p *publication) Abort(ctx context.Context) error {
	if p.done {
		return nil
	}
	p.done = true
	e := p.tx.Rollback()
	p.s.writer.Unlock()
	if errors.Is(e, sql.ErrTxDone) {
		return nil
	}
	return classify(e)
}
func (p *publication) Put(ctx context.Context, in model.FileInput, f model.FileFacts) error {
	if p.done {
		return api(model.InvalidArgument, "publication closed")
	}
	if e := in.File.Path.Validate(); e != nil {
		return api(model.InvalidArgument, e.Error())
	}
	if f.File.ID != in.File.ID || in.File.ID != model.FileID(in.File.Path) || f.File.Path != in.File.Path || f.File.Content != in.File.Content || f.Versions != in.Versions {
		return api(model.InvalidArgument, "facts do not match source")
	}
	if in.File.Kind == model.Regular && in.File.Disposition != model.DispositionSkipped && model.HashContent(in.Content) != in.File.Content {
		return api(model.InvalidArgument, "source hash mismatch")
	}
	for _, d := range f.Definitions {
		if d.File != f.File.ID || d.Range.Validate(int64(len(in.Content))) != nil {
			return api(model.InvalidArgument, "invalid definition file or range")
		}
	}
	for _, r := range f.References {
		if r.File != f.File.ID || r.Range.Validate(int64(len(in.Content))) != nil {
			return api(model.InvalidArgument, "invalid reference file or range")
		}
	}
	for _, c := range f.Chunks {
		if e := c.Range.Validate(int64(len(in.Content))); e != nil {
			return api(model.InvalidArgument, "invalid chunk range")
		}
		if string(c.Text) != string(in.Content[c.Range.Start.Byte:c.Range.End.Byte]) {
			return api(model.InvalidArgument, "chunk text mismatch")
		}
	}
	rb, e := encode(f.File)
	if e != nil {
		return classify(e)
	}
	fb, e := encode(f)
	if e != nil {
		return classify(e)
	}
	_, e = p.tx.ExecContext(ctx, "INSERT OR REPLACE INTO staging VALUES(?,?,?,?)", []byte(in.File.Path), rb, fb, in.Content)
	return classify(e)
}
func (p *publication) Reuse(ctx context.Context, f model.FileRecord) error {
	var fb, src []byte
	if e := p.tx.QueryRowContext(ctx, "SELECT facts,source FROM files WHERE path=?", []byte(f.Path)).Scan(&fb, &src); e != nil {
		return api(model.NotFound, "reused file missing")
	}
	var facts model.FileFacts
	if e := json.Unmarshal(fb, &facts); e != nil {
		return classify(e)
	}
	if facts.File.Content != f.Content {
		return api(model.InvalidArgument, "reused content mismatch")
	}
	facts.File = f
	return p.Put(ctx, model.FileInput{File: f, Content: src, Versions: facts.Versions}, facts)
}
func rowsFacts(ctx context.Context, tx *sql.Tx, table string) ([]model.FileFacts, error) {
	rows, e := tx.QueryContext(ctx, "SELECT facts FROM "+table+" ORDER BY path")
	if e != nil {
		return nil, classify(e)
	}
	defer rows.Close()
	out := []model.FileFacts{}
	for rows.Next() {
		var b []byte
		var f model.FileFacts
		if e = rows.Scan(&b); e != nil {
			return nil, classify(e)
		}
		if e = json.Unmarshal(b, &f); e != nil {
			return nil, classify(e)
		}
		out = append(out, f)
	}
	return out, classify(rows.Err())
}
func coverage(facts []model.FileFacts) []model.Coverage {
	m := map[string]*model.Coverage{}
	for _, f := range facts {
		if f.File.Kind == model.Directory {
			continue
		}
		c := m[f.File.Language]
		if c == nil {
			c = &model.Coverage{Language: f.File.Language}
			m[f.File.Language] = c
		}
		c.Files++
		if f.File.Kind == model.Regular && f.File.Size > 0 {
			c.Bytes += f.File.Size
		}
		switch f.File.Disposition {
		case model.DispositionIndexed:
			c.Indexed++
			c.Parsed++
			for _, d := range f.Diagnostics {
				if d.Code == "parse_error" {
					c.ParseErrors++
					break
				}
			}
		case model.DispositionTextOnly:
			c.TextOnly++
		case model.DispositionUnsupported:
			c.Unsupported++
		case model.DispositionBinary:
			c.Binary++
		case model.DispositionSkipped:
			c.Skipped++
		default:
			c.Errors++
		}
	}
	out := []model.Coverage{}
	for _, c := range m {
		c.Capabilities = aggregateCapabilities(facts, c.Language)
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}
func (p *publication) Commit(ctx context.Context, m model.Manifest, r model.ResolutionResult) (model.Revision, error) {
	if p.done {
		return "", api(model.InvalidArgument, "publication closed")
	}
	r = resolution(r)
	canonical, e := model.CanonicalManifest(m)
	if e != nil {
		return "", api(model.InvalidArgument, e.Error())
	}
	if !same(m.Refs, p.st.Manifest.Refs) || m.HistoryPolicy != p.st.Manifest.HistoryPolicy {
		return "", api(model.InvalidArgument, "source publication cannot change history scope")
	}
	facts, e := rowsFacts(ctx, p.tx, "staging")
	if e != nil {
		return "", e
	}
	if len(facts) != len(m.Files) {
		return "", api(model.InvalidArgument, "manifest is not fully staged")
	}
	by := map[model.Path]model.FileFacts{}
	for _, f := range facts {
		by[f.File.Path] = f
	}
	for _, mf := range m.Files {
		f, ok := by[mf.Path]
		if !ok || f.File.Content != mf.Content || f.File.Kind != mf.Kind || f.File.Disposition != mf.Disposition || f.File.Language != mf.Language || f.File.Reason != mf.Reason || f.File.ExclusionReason != mf.ExclusionReason || f.File.Source != mf.Source || f.File.Stat.Mode != mf.Mode || f.Versions != m.Versions || mf.Disposition == model.DispositionError {
			return "", api(model.InvalidArgument, "manifest/facts mismatch")
		}
	}
	if _, e = p.tx.ExecContext(ctx, "DELETE FROM files; INSERT INTO files SELECT * FROM staging; DELETE FROM current_fts;"); e != nil {
		return "", classify(e)
	}
	for _, f := range facts {
		for _, c := range f.Chunks {
			span, _ := encode(c.Range)
			if _, e = p.tx.ExecContext(ctx, "INSERT INTO current_fts VALUES(?,?,?,?,?)", string(c.ID), []byte(f.File.Path), f.File.Language, span, string(c.Text)); e != nil {
				return "", classify(e)
			}
		}
	}
	p.st.Manifest = m
	p.st.Resolution = r
	p.st.Coverage = coverage(facts)
	p.st.ScanNS = time.Now().UnixNano()
	logical, _ := encode(struct {
		Manifest   json.RawMessage
		Resolution model.ResolutionResult
		History    model.HistoryBatch
	}{canonical, r, p.st.History})
	p.st.Revision = model.Revision(model.HashContent(logical))
	if e = p.save(ctx); e != nil {
		return "", e
	}
	return p.st.Revision, nil
}
func (p *publication) save(ctx context.Context) error {
	b, e := encode(p.st)
	if e == nil {
		_, e = p.tx.ExecContext(ctx, "INSERT OR REPLACE INTO state VALUES(1,?)", b)
	}
	if e != nil {
		return classify(e)
	}
	e = p.tx.Commit()
	p.done = true
	p.s.writer.Unlock()
	return classify(e)
}
func same(a, b any) bool {
	x, _ := encode(a)
	y, _ := encode(b)
	return string(x) == string(y) || (string(x) == "null" && string(y) == "[]") || (string(y) == "null" && string(x) == "[]")
}
func (s *Store) Snapshot(ctx context.Context, q model.Query) (model.Snapshot, error) {
	if e := checkRoot(q.Root); e != nil {
		return nil, e
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, classify(e)
	}
	st, e := readState(ctx, tx)
	if e == nil && st.Root.AbsolutePath != "" && st.Root.AbsolutePath != q.Root {
		e = api(model.InvalidArgument, "root mismatch")
	}
	if e == nil && q.Revision != "" && q.Revision != st.Revision {
		e = stale(st.Revision)
	}
	if e != nil {
		tx.Rollback()
		return nil, classify(e)
	}
	if st.Root.AbsolutePath == "" {
		st.Root.AbsolutePath = q.Root
	}
	return &snapshot{s, tx, st}, nil
}
func (s *snapshot) Close() error {
	e := s.tx.Rollback()
	if errors.Is(e, sql.ErrTxDone) {
		return nil
	}
	return e
}
func (s *snapshot) check(ctx context.Context, q model.Query) error {
	if ctx.Err() != nil {
		return classify(ctx.Err())
	}
	if q.Root != s.st.Root.AbsolutePath {
		return api(model.InvalidArgument, "snapshot root mismatch")
	}
	if q.Revision != "" && q.Revision != s.st.Revision {
		return stale(s.st.Revision)
	}
	if s.st.Revision == "" {
		return api(model.NotIndexed, "source not indexed")
	}
	return nil
}
func (s *snapshot) meta() model.Meta {
	return model.Meta{Root: s.st.Root, Revision: s.st.Revision, Coverage: s.st.Coverage, Diagnostics: s.st.Resolution.Diagnostics}
}
func (s *Store) Facts(ctx context.Context, q model.Query) ([]model.FileFacts, error) {
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	return rowsFacts(ctx, v.(*snapshot).tx, "files")
}
func (s *Store) Files(ctx context.Context, q model.Query) ([]model.FileRecord, error) {
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	rows, e := v.(*snapshot).tx.QueryContext(ctx, "SELECT record FROM files ORDER BY path")
	if e != nil {
		return nil, classify(e)
	}
	defer rows.Close()
	out := []model.FileRecord{}
	for rows.Next() {
		var b []byte
		var f model.FileRecord
		if e = rows.Scan(&b); e != nil {
			return nil, classify(e)
		}
		if e = json.Unmarshal(b, &f); e != nil {
			return nil, classify(e)
		}
		out = append(out, f)
	}
	return out, classify(rows.Err())
}
func (s *Store) Manifest(ctx context.Context, q model.Query) (model.Manifest, error) {
	v, e := s.Snapshot(ctx, q)
	if e != nil {
		return model.Manifest{}, e
	}
	defer v.Close()
	return v.(*snapshot).st.Manifest, nil
}
func (s *Store) GC(ctx context.Context) error {
	_, e := s.db.ExecContext(ctx, "PRAGMA incremental_vacuum")
	return classify(e)
}

var _ model.Store = (*Store)(nil)
