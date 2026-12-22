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
	"modernc.org/sqlite"
)

type Options struct {
	ReadBlob        func(context.Context, model.BlobRequest) (model.BlobResult, error)
	OverviewBuilder func([]model.FileFacts, model.ResolutionResult) (model.OverviewResult, error)
}
type Store struct {
	path    string
	db      *sql.DB
	writeDB *sql.DB
	options Options
	writer  sync.Mutex
}
type state struct {
	Root        model.Root
	Revision    model.Revision
	Manifest    model.Manifest
	Resolution  model.ResolutionResult
	Coverage    []model.Coverage
	History     model.HistoryBatch
	ScanNS      int64
	Diagnostics []model.Diagnostic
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
	var se *sqlite.Error
	if errors.As(e, &se) && (se.Code()&255 == 5 || se.Code()&255 == 6) {
		return api(model.Busy, "SQLite writer busy")
	}
	return api(model.IOFailure, e.Error())
}
func classifyContext(ctx context.Context, e error) error {
	if e != nil && ctx.Err() != nil {
		return classify(ctx.Err())
	}
	return classify(e)
}
func encode(v any) ([]byte, error) { return json.Marshal(v) }
func Open(path string, o Options) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, api(model.InvalidArgument, "absolute database path required")
	}
	u := url.URL{Scheme: "file", Path: path}
	dsn := u.String() + "?_pragma=busy_timeout(1000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=temp_store(FILE)"
	writer, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, classify(e)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	if e = initialize(writer); e != nil {
		writer.Close()
		return nil, e
	}
	reader, e := sql.Open("sqlite", dsn)
	if e != nil {
		writer.Close()
		return nil, classify(e)
	}
	reader.SetMaxOpenConns(8)
	reader.SetMaxIdleConns(8)
	return &Store{db: reader, writeDB: writer, options: o, path: path}, nil
}
func (s *Store) Close() error { return errors.Join(s.db.Close(), s.writeDB.Close()) }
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
	if ctx.Err() != nil {
		return nil, classify(ctx.Err())
	}
	if !s.writer.TryLock() {
		return nil, api(model.Busy, "writer active")
	}
	tx, e := s.writeDB.BeginTx(ctx, nil)
	if e != nil {
		s.writer.Unlock()
		return nil, classifyContext(ctx, e)
	}
	cleanup := func(e error) (model.Publication, error) { tx.Rollback(); s.writer.Unlock(); return nil, e }
	// Acquire the SQLite writer before checking the expected revision, including across processes.
	if _, e = tx.ExecContext(ctx, "UPDATE state SET data=data WHERE id=1"); e != nil {
		return cleanup(classifyContext(ctx, e))
	}
	st, e := readState(ctx, tx)
	if e != nil {
		return cleanup(classifyContext(ctx, e))
	}
	if st.Root.AbsolutePath != "" && st.Root != r {
		return cleanup(api(model.InvalidArgument, "root does not match index"))
	}
	if st.Revision != expected {
		return cleanup(stale(st.Revision))
	}
	if st.Root.AbsolutePath == "" {
		st.Root = r
	}
	if e = loadPayload(ctx, tx, "manifest", &st.Manifest); e != nil {
		return cleanup(e)
	}
	if e = loadPayload(ctx, tx, "resolution", &st.Resolution); e != nil {
		return cleanup(e)
	}
	if e = loadPayload(ctx, tx, "history", &st.History); e != nil {
		return cleanup(e)
	}
	if _, e = tx.ExecContext(ctx, "CREATE TEMP TABLE IF NOT EXISTS staging(path BLOB PRIMARY KEY,record BLOB NOT NULL,facts BLOB NOT NULL,source BLOB); DELETE FROM staging;"); e != nil {
		return cleanup(classifyContext(ctx, e))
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
	return classifyContext(ctx, e)
}
func (p *publication) Put(ctx context.Context, in model.FileInput, f model.FileFacts) error {
	if p.done {
		return api(model.InvalidArgument, "publication closed")
	}
	if e := validateInput(in, f); e != nil {
		return e
	}
	rb, e := encode(f.File)
	if e != nil {
		return classifyContext(ctx, e)
	}
	fb, e := encode(f)
	if e != nil {
		return classifyContext(ctx, e)
	}
	_, e = p.tx.ExecContext(ctx, "INSERT OR REPLACE INTO staging VALUES(?,?,?,?)", []byte(in.File.Path), rb, fb, in.Content)
	return classifyContext(ctx, e)
}
func (p *publication) Reuse(ctx context.Context, f model.FileRecord) error {
	var fb, src []byte
	if e := p.tx.QueryRowContext(ctx, "SELECT facts,source FROM files WHERE path=?", []byte(f.Path)).Scan(&fb, &src); e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return api(model.NotFound, "reused file missing")
		}
		return classifyContext(ctx, e)
	}
	var facts model.FileFacts
	if e := json.Unmarshal(fb, &facts); e != nil {
		return classifyContext(ctx, e)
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
		return nil, classifyContext(ctx, e)
	}
	defer rows.Close()
	out := []model.FileFacts{}
	for rows.Next() {
		var b []byte
		var f model.FileFacts
		if e = rows.Scan(&b); e != nil {
			return nil, classifyContext(ctx, e)
		}
		if e = json.Unmarshal(b, &f); e != nil {
			return nil, classifyContext(ctx, e)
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
	for _, d := range r.Diagnostics {
		if d.Severity == model.Error {
			return "", api(model.InvalidArgument, "error-bearing resolution")
		}
	}
	_, e := model.CanonicalManifest(m)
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
	cov := coverage(facts)
	for _, c := range cov {
		if c.Errors != 0 {
			return "", api(model.InvalidArgument, "error-bearing coverage")
		}
	}
	if _, e = p.tx.ExecContext(ctx, "DELETE FROM files; INSERT INTO files SELECT * FROM staging;"); e != nil {
		return "", classifyContext(ctx, e)
	}
	if e = populateIndexes(ctx, p.tx, facts); e != nil {
		return "", e
	}
	p.st.Manifest = m
	p.st.Resolution = r
	p.st.Coverage = cov
	p.st.Diagnostics = r.Diagnostics
	p.st.ScanNS = time.Now().UnixNano()
	p.st.Revision, e = revisionFor(m, r, p.st.History)
	if e != nil {
		return "", e
	}
	if e = p.save(ctx); e != nil {
		return "", e
	}
	return p.st.Revision, nil
}
func (p *publication) save(ctx context.Context) error {
	e := saveState(ctx, p.tx, p.st)
	if e != nil {
		return e
	}
	e = p.tx.Commit()
	p.done = true
	p.s.writer.Unlock()
	return classifyContext(ctx, e)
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
		return nil, classifyContext(ctx, e)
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
		return nil, classifyContext(ctx, e)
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
	return model.Meta{Root: s.st.Root, Revision: s.st.Revision, Coverage: s.st.Coverage, Diagnostics: s.st.Diagnostics}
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
		return nil, classifyContext(ctx, e)
	}
	defer rows.Close()
	out := []model.FileRecord{}
	for rows.Next() {
		var b []byte
		var f model.FileRecord
		if e = rows.Scan(&b); e != nil {
			return nil, classifyContext(ctx, e)
		}
		if e = json.Unmarshal(b, &f); e != nil {
			return nil, classifyContext(ctx, e)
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
	var m model.Manifest
	e = loadPayload(ctx, v.(*snapshot).tx, "manifest", &m)
	return m, e
}
func (s *Store) GC(ctx context.Context) error {
	_, e := s.writeDB.ExecContext(ctx, "PRAGMA incremental_vacuum")
	return classifyContext(ctx, e)
}

var _ model.Store = (*Store)(nil)
