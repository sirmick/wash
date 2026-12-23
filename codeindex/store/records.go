package store

import (
	"bytes"
	"compress/flate"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/sirmick/wash/codeindex/model"
)

const (
	fileNode = iota
	definitionNode
	referenceNode
	chunkNode
)

// Canonical public IDs are 32-byte hashes. Internal graph joins use local
// integer keys which never escape the database or enter logical revisions.
func idBytes(id model.ID) []byte {
	if len(id) == 64 {
		if b, e := hex.DecodeString(string(id)); e == nil && hex.EncodeToString(b) == string(id) {
			return b
		}
	}
	return nil
}
func publicID(b []byte) model.ID { return model.ID(hex.EncodeToString(b)) }

var compressors = sync.Pool{New: func() any { w, _ := flate.NewWriter(io.Discard, flate.BestSpeed); return w }}

// Cold extraction details are stored once per file. Source bytes live only
// in bodies.source and are spliced back into the chunks on export.
func packFacts(f model.FileFacts) ([]byte, error) {
	if len(f.Chunks) > 0 {
		f.Chunks = append([]model.TextChunk(nil), f.Chunks...)
	}
	for i := range f.Chunks {
		f.Chunks[i].Text = nil
	}
	f.File.Stat = model.Stat{}
	data, e := encode(f)
	if e != nil {
		return nil, e
	}
	var b bytes.Buffer
	w := compressors.Get().(*flate.Writer)
	w.Reset(&b)
	_, e = w.Write(data)
	if err := w.Close(); e == nil {
		e = err
	}
	w.Reset(io.Discard)
	compressors.Put(w)
	return b.Bytes(), e
}
func unpackFacts(record, packed, source []byte) (model.FileFacts, error) {
	var f model.FileFacts
	reader := flate.NewReader(bytes.NewReader(packed))
	b, e := io.ReadAll(reader)
	reader.Close()
	if e != nil {
		return f, e
	}
	if e = json.Unmarshal(b, &f); e != nil {
		return f, e
	}
	if e = json.Unmarshal(record, &f.File); e != nil {
		return f, e
	}
	for i := range f.Chunks {
		c := &f.Chunks[i]
		if e = c.Range.Validate(int64(len(source))); e != nil {
			return f, e
		}
		c.Text = source[c.Range.Start.Byte:c.Range.End.Byte:c.Range.End.Byte]
	}
	return f, nil
}

const factsSQL = "SELECT record,facts,source FROM files JOIN bodies USING(fid)"

func readFacts(row interface{ Scan(...any) error }) (model.FileFacts, error) {
	var a, b, c []byte
	if e := row.Scan(&a, &b, &c); e != nil {
		return model.FileFacts{}, e
	}
	return unpackFacts(a, b, c)
}
func rowsFacts(ctx context.Context, tx *sql.Tx) ([]model.FileFacts, error) {
	rows, e := tx.QueryContext(ctx, factsSQL+" ORDER BY path")
	if e != nil {
		return nil, classifyContext(ctx, e)
	}
	defer rows.Close()
	out := []model.FileFacts{}
	for rows.Next() {
		f, e := readFacts(rows)
		if e != nil {
			return nil, classifyContext(ctx, e)
		}
		out = append(out, f)
	}
	return out, classifyContext(ctx, rows.Err())
}

// Batch the many small fact/edge inserts. Keep under SQLite variable limits.
type batch struct {
	tx            *sql.Tx
	prefix, tuple string
	args          []any
}

func (b *batch) add(ctx context.Context, args ...any) error {
	b.args = append(b.args, args...)
	if len(b.args) >= 175 {
		return b.flush(ctx)
	}
	return nil
}
func (b *batch) flush(ctx context.Context) error {
	if len(b.args) == 0 {
		return nil
	}
	n := len(b.args) / strings.Count(b.tuple, "?")
	_, e := b.tx.ExecContext(ctx, b.prefix+b.tuple+strings.Repeat(","+b.tuple, n-1), b.args...)
	clear(b.args)
	b.args = b.args[:0]
	return classifyContext(ctx, e)
}

func (p *Publication) clearFile(ctx context.Context, fid int64) error {
	if err := p.clearLinks(ctx, fid); err != nil {
		return err
	}
	// Delete FTS entries while the old external content is still readable.
	for _, q := range []string{
		"DELETE FROM current_fts WHERE rowid IN (SELECT rowid FROM chunks WHERE fid=?)",
		"DELETE FROM chunks WHERE fid=?", "DELETE FROM fact_index WHERE fid=?",
		"DELETE FROM summaries WHERE fid=?", "DELETE FROM bodies WHERE fid=?", "DELETE FROM files WHERE fid=?",
	} {
		if _, e := p.tx.ExecContext(ctx, q, fid); e != nil {
			return classifyContext(ctx, e)
		}
	}
	return nil
}
func (p *Publication) insertFile(ctx context.Context, f model.FileFacts, src, packed []byte) error {
	rec := f.File
	raw, e := encode(rec)
	if e != nil {
		return classify(e)
	}
	res, e := p.tx.ExecContext(ctx, "INSERT INTO files(path,record) VALUES(?,?)", []byte(rec.Path), raw)
	if e != nil {
		return classifyContext(ctx, e)
	}
	fid, e := res.LastInsertId()
	if e != nil {
		return classify(e)
	}
	p.ids[rec.Path] = fid
	thin := model.FileFacts{File: rec, Versions: f.Versions, Capabilities: f.Capabilities, Diagnostics: f.Diagnostics}
	// Only exported Go functions, package scope and module declarations can
	// be targets of other files' lookups in the current resolver.
	pkg := ""
	if rec.Language == "go" {
		for _, scope := range f.Scopes {
			if scope.Kind == "file" {
				thin.Scopes = []model.Scope{scope}
				var meta struct {
					Package     string
					Definitions []model.ID
				}
				if json.Unmarshal([]byte(scope.Name), &meta) == nil {
					pkg = meta.Package
					exports := map[model.ID]bool{}
					for _, id := range meta.Definitions {
						exports[id] = true
					}
					for _, d := range f.Definitions {
						if exports[d.ID] {
							thin.Definitions = append(thin.Definitions, d)
						}
					}
				}
				break
			}
		}
	}
	if rec.Path == "go.mod" || strings.HasSuffix(string(rec.Path), "/go.mod") {
		thin.Chunks = f.Chunks
	}
	header, e := encode(struct {
		model.FileFacts
		Lines lineCounts `json:"lines"`
	}{thin, countLines(rec.Language, src)})
	if e != nil {
		return classify(e)
	}
	if _, e = p.tx.ExecContext(ctx, "INSERT INTO summaries VALUES(?,?)", fid, header); e != nil {
		return classifyContext(ctx, e)
	}
	names := make([]string, 0, len(f.Definitions))
	for _, d := range f.Definitions {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	joined := strings.Join(names, " ")
	if !searchable(rec.Disposition) {
		src = nil
	}
	if _, e = p.tx.ExecContext(ctx, "INSERT INTO bodies VALUES(?,?,?,?,?)", fid, packed, src, joined, pkg); e != nil {
		return classifyContext(ctx, e)
	}
	put := func(id model.ID, k, slot int, name, decl string) error {
		p.lastNode++
		p.keys[id] = p.lastNode
		return p.nodes.add(ctx, p.lastNode, idBytes(id), fid, k, slot, name, decl)
	}
	if e = put(rec.ID, fileNode, 0, "", "file"); e != nil {
		return e
	}
	for i, d := range f.Definitions {
		if e = put(d.ID, definitionNode, i, d.Name, d.Kind); e != nil {
			return e
		}
	}
	for i, r := range f.References {
		if e = put(r.ID, referenceNode, i, "", "reference"); e != nil {
			return e
		}
	}
	addChunk := func(id model.ID, span model.Range, text string) error {
		rg, e := encode(span)
		if e != nil {
			return e
		}
		r, e := p.tx.ExecContext(ctx, "INSERT INTO chunks(fid,id,span,start,size,language) VALUES(?,?,?,?,?,?)", fid, string(id), rg, span.Start.Byte, span.End.Byte-span.Start.Byte, rec.Language)
		if e != nil {
			return classifyContext(ctx, e)
		}
		key, e := r.LastInsertId()
		if e != nil {
			return classify(e)
		}
		_, e = p.tx.ExecContext(ctx, "INSERT INTO current_fts(rowid,id,path,language,span,text,path_text,names) VALUES(?,?,?,?,?,?,?,?)", key, string(id), []byte(rec.Path), rec.Language, rg, text, string(rec.Path), joined)
		return classifyContext(ctx, e)
	}
	for i, c := range f.Chunks {
		if e = put(c.ID, chunkNode, i, "", "chunk"); e != nil {
			return e
		}
		if e = addChunk(c.ID, c.Range, string(c.Text)); e != nil {
			return e
		}
	}
	if searchable(rec.Disposition) && len(f.Chunks) == 0 {
		return addChunk(rec.ID, model.Range{}, "")
	}
	return nil
}

func (s *snapshot) lookup(ctx context.Context, id model.ID, navigation *model.FileFacts) (model.FileRecord, []byte, string, []byte, error) {
	var record, packed, src []byte
	var kind, slot int
	e := s.tx.QueryRowContext(ctx, "SELECT record,facts,source,n.kind,n.slot FROM fact_index n JOIN files USING(fid) JOIN bodies USING(fid) WHERE n.id=?", idBytes(id)).Scan(&record, &packed, &src, &kind, &slot)
	if e != nil {
		return model.FileRecord{}, nil, "", nil, e
	}
	var rec model.FileRecord
	if e = json.Unmarshal(record, &rec); e != nil {
		return rec, nil, "", nil, e
	}
	if kind == fileNode && navigation == nil {
		return rec, nil, "file", src, nil
	}
	f, e := unpackFacts(record, packed, src)
	if e != nil {
		return rec, nil, "", nil, e
	}
	if navigation != nil {
		*navigation = f
	}
	if kind == fileNode {
		return rec, nil, "file", src, nil
	}
	var name string
	var v any
	switch {
	case kind == definitionNode && slot >= 0 && slot < len(f.Definitions):
		name = "definition"
		v = f.Definitions[slot]
	case kind == referenceNode && slot >= 0 && slot < len(f.References):
		name = "reference"
		v = f.References[slot]
	case kind == chunkNode && slot >= 0 && slot < len(f.Chunks):
		name = "chunk"
		v = f.Chunks[slot].Range
	default:
		return rec, nil, "", nil, fmt.Errorf("invalid fact locator")
	}
	data, e := encode(v)
	return rec, data, name, src, e
}
