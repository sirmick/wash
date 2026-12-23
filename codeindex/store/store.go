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
	Materialize     bool // cache the built-in source overview at publication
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
	Coverage    []model.Coverage
	History     model.HistoryBatch
	ScanNS      int64
	Diagnostics []model.Diagnostic
}

// Publication is a single transactional writer. Call Abort on all error paths.
type Publication struct {
	s        *Store
	tx       *sql.Tx
	st       state
	done     bool
	ids      map[model.Path]int64
	old      map[model.Path]model.FileRecord
	supplied map[model.Path]model.FileRecord
	changed  map[model.Path]model.FileFacts
	keys     map[model.ID]int64
	nodes    batch
	lastNode int64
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
	dsn := u.String() + "?_pragma=busy_timeout(1000)&_pragma=synchronous(FULL)&_pragma=temp_store(FILE)"
	writer, e := sql.Open("sqlite", dsn+"&_pragma=cache_size(-32768)&_txlock=immediate")
	if e != nil {
		return nil, classify(e)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	if e = initialize(writer); e != nil {
		writer.Close()
		return nil, e
	}
	if _, e = writer.Exec("PRAGMA journal_mode=WAL"); e != nil {
		writer.Close()
		return nil, classify(e)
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
	p, e := s.BeginScan(ctx, r, expected)
	if e != nil {
		return nil, e
	}
	return p, nil
}

// BeginScan exposes the verified input snapshot and the differential writer
// under a single lock. One publication cannot observe another writer's stats.
func (s *Store) BeginScan(ctx context.Context, r model.Root, expected model.Revision) (*Publication, error) {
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
	cleanup := func(e error) (*Publication, error) { tx.Rollback(); s.writer.Unlock(); return nil, e }
	// BEGIN IMMEDIATE already holds the cross-process writer lock.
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

	p := newPublication(s, tx, st)
	if e = p.loadFiles(ctx); e != nil {
		return cleanup(e)
	}
	return p, nil
}
func newPublication(s *Store, tx *sql.Tx, st state) *Publication {
	return &Publication{
		s: s, tx: tx, st: st,
		ids: map[model.Path]int64{}, old: map[model.Path]model.FileRecord{},
		supplied: map[model.Path]model.FileRecord{}, changed: map[model.Path]model.FileFacts{},
		keys: map[model.ID]int64{}, nodes: batch{tx: tx, prefix: "INSERT INTO fact_index VALUES ", tuple: "(?,?,?,?,?,?,?)"},
	}
}

// Previous returns the scan configuration and stat-cache records. Treat
// the slices as read only for the duration of the publication.
func (p *Publication) Previous() (model.Manifest, []model.FileRecord) {
	out := make([]model.FileRecord, 0, len(p.old))
	for _, f := range p.old {
		out = append(out, f)
	}
	return p.st.Manifest, out
}
func (p *Publication) loadFiles(ctx context.Context) error {
	if e := p.tx.QueryRowContext(ctx, "SELECT coalesce(max(nid),0) FROM fact_index").Scan(&p.lastNode); e != nil {
		return classifyContext(ctx, e)
	}
	rows, e := p.tx.QueryContext(ctx, "SELECT fid,record FROM files")
	if e != nil {
		return classifyContext(ctx, e)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw []byte
		var f model.FileRecord
		if e = rows.Scan(&id, &raw); e != nil {
			return classifyContext(ctx, e)
		}
		if e = json.Unmarshal(raw, &f); e != nil {
			return classify(e)
		}
		p.ids[f.Path] = id
		p.old[f.Path] = f
	}
	return classifyContext(ctx, rows.Err())
}
func (p *Publication) Abort(ctx context.Context) error {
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
func (p *Publication) Put(ctx context.Context, in model.FileInput, f model.FileFacts) error {
	if p.done {
		return api(model.InvalidArgument, "publication closed")
	}
	prepared, err := Prepare(in, f)
	if err != nil {
		return err
	}
	return p.Stage(ctx, prepared)
}

// Prepared holds one validated file until the single writer stages it.
// The caller transfers ownership of the input and facts to Prepare.
type Prepared struct {
	f              model.FileFacts
	source, packed []byte
}

func Prepare(in model.FileInput, f model.FileFacts) (*Prepared, error) {
	if err := validateInput(in, f); err != nil {
		return nil, err
	}
	b, err := packFacts(f)
	if err != nil {
		return nil, classify(err)
	}
	return &Prepared{f: f, source: in.Content, packed: b}, nil
}
func (p *Publication) Stage(ctx context.Context, a *Prepared) error {
	if p.done || a == nil {
		return api(model.InvalidArgument, "publication closed")
	}
	f := a.f
	if _, ok := p.supplied[f.File.Path]; ok {
		return api(model.InvalidArgument, "file already supplied")
	}
	if fid := p.ids[f.File.Path]; fid != 0 {
		if e := p.clearFile(ctx, fid); e != nil {
			return e
		}
	}
	if e := p.insertFile(ctx, f, a.source, a.packed); e != nil {
		return e
	}
	p.supplied[f.File.Path] = f.File
	p.changed[f.File.Path] = f
	return nil
}
func (p *Publication) Reuse(ctx context.Context, f model.FileRecord) error {
	if p.done {
		return classify(sql.ErrTxDone)
	}
	if ctx.Err() != nil {
		return classify(ctx.Err())
	}
	old, ok := p.old[f.Path]
	if !ok {
		return api(model.NotFound, "reused file missing")
	}
	if _, ok = p.supplied[f.Path]; ok {
		return api(model.InvalidArgument, "file already supplied")
	}
	if old.ID != f.ID || old.Content != f.Content || old.Kind != f.Kind || old.Source != f.Source || old.Size != f.Size || old.Disposition != f.Disposition || old.Language != f.Language || old.Reason != f.Reason || old.ExclusionReason != f.ExclusionReason {
		return api(model.InvalidArgument, "reused record changed")
	}
	if err := validateRecord(f); err != nil {
		return err
	}
	if old.Stat != f.Stat {
		raw, e := encode(f)
		if e != nil {
			return classify(e)
		}
		if _, e = p.tx.ExecContext(ctx, "UPDATE files SET record=? WHERE fid=?", raw, p.ids[f.Path]); e != nil {
			return classifyContext(ctx, e)
		}
	}
	p.supplied[f.Path] = f
	return nil
}
func (p *Publication) coverage(ctx context.Context, facts []model.FileFacts) ([]model.Coverage, error) {
	// Unchanged file summaries only retain selected exports. Count the actual
	// searchable definitions, including on refresh of older indexes.
	rows, err := p.tx.QueryContext(ctx, "SELECT fid,count(*) FROM fact_index WHERE kind=? GROUP BY fid", definitionNode)
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer rows.Close()
	counts := map[int64]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, classify(err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, classifyContext(ctx, err)
	}
	m := map[string]*model.Coverage{}
	for _, f := range facts {
		if f.File.Kind == model.Directory {
			continue
		}
		c := m[f.File.Language]
		if c == nil {
			c = &model.Coverage{Language: f.File.Language, Symbols: new(int64)}
			m[f.File.Language] = c
		}
		c.Files++
		c.CtagsSymbols += f.File.CtagsSymbols
		*c.Symbols += counts[p.ids[f.File.Path]]
		if c.Example == nil && (f.File.Disposition == model.DispositionUnsupported || f.File.Disposition == model.DispositionSkipped || f.File.Disposition == model.DispositionTextOnly) {
			c.Example = &model.CoverageIssue{ID: f.File.ID, Path: f.File.Path, Message: f.File.Reason}
		}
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
					if c.ParseErrors == 1 {
						c.Example = &model.CoverageIssue{ID: f.File.ID, Path: f.File.Path, Message: d.Message}
					}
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
	return out, nil
}
func (p *Publication) Commit(ctx context.Context, m model.Manifest, r model.ResolutionResult) (model.Revision, error) {
	if err := p.publish(ctx, m, &r); err != nil {
		return "", err
	}
	p.st.ScanNS = time.Now().UnixNano()
	if err := p.save(ctx); err != nil {
		return "", err
	}
	return p.st.Revision, nil
}
func (p *Publication) save(ctx context.Context) error {
	e := saveSummary(ctx, p.tx, p.st)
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
	return rowsFacts(ctx, v.(*snapshot).tx)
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
