package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/sirmick/wash/codeindex/model"
)

type summary struct {
	Root        model.Root
	Revision    model.Revision
	Coverage    []model.Coverage
	ScanNS      int64
	Diagnostics []model.Diagnostic
}

// The ordinary and FTS rows share a transaction. The external content view
// slices BLOBs by byte offset, not Unicode character position. The column order
// is identical to v2 to preserve tokenization and BM25 weights.
const schema = `
CREATE TABLE IF NOT EXISTS state(id INTEGER PRIMARY KEY CHECK(id=1),data BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS payloads(name TEXT PRIMARY KEY,data BLOB NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS history_fts USING fts5(id UNINDEXED,text);
CREATE TABLE files(fid INTEGER PRIMARY KEY,path BLOB UNIQUE NOT NULL,record BLOB NOT NULL);
CREATE TABLE bodies(fid INTEGER PRIMARY KEY,facts BLOB NOT NULL,source BLOB,names TEXT,package TEXT);
CREATE TABLE summaries(fid INTEGER PRIMARY KEY,data BLOB NOT NULL);
CREATE TABLE fact_index(nid INTEGER PRIMARY KEY,id BLOB UNIQUE NOT NULL,fid INTEGER,kind INTEGER,slot INTEGER,name TEXT,decl TEXT);
CREATE INDEX fact_file ON fact_index(fid);
CREATE TABLE chunks(rowid INTEGER PRIMARY KEY,fid INTEGER,id TEXT,span BLOB,start INTEGER,size INTEGER,language TEXT);
CREATE INDEX chunk_file ON chunks(fid);
CREATE VIEW current_content AS SELECT c.rowid AS rowid,c.id AS id,f.path AS path,c.language AS language,c.span AS span,
 coalesce(cast(substr(b.source,c.start+1,c.size) as text),'') AS text,cast(f.path AS text) AS path_text,b.names AS names
 FROM chunks c JOIN files f USING(fid) JOIN bodies b USING(fid);
CREATE VIRTUAL TABLE current_fts USING fts5(id UNINDEXED,path UNINDEXED,language UNINDEXED,span UNINDEXED,text,path_text,names,content='current_content');
CREATE TABLE edges(owner INTEGER,src NOT NULL,dst,kind TEXT,state TEXT,external TEXT,ev INTEGER,extra BLOB);
CREATE INDEX edges_from ON edges(src);
CREATE INDEX edges_to ON edges(dst) WHERE dst IS NOT NULL;
CREATE INDEX edges_owner ON edges(owner);
CREATE TABLE lookup_inputs(target BLOB,owner INTEGER,PRIMARY KEY(target,owner)) WITHOUT ROWID;
CREATE INDEX lookup_owner ON lookup_inputs(owner);
PRAGMA user_version=3;
`

func initialize(db *sql.DB) error {
	var version int
	if e := db.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return classify(e)
	}
	if version == 3 {
		return nil
	}
	incompatible := api(model.UnsupportedOperation, "incompatible index format; scan into a new index file")
	if version != 0 {
		return incompatible
	}
	if _, e := db.Exec("PRAGMA auto_vacuum=INCREMENTAL"); e != nil {
		return classify(e)
	}
	// The writer uses BEGIN IMMEDIATE. A competing first open may already
	// have initialized this file by the time we get the lock.
	tx, e := db.Begin()
	if e != nil {
		return classify(e)
	}
	defer tx.Rollback()
	if e = tx.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return classify(e)
	}
	if version == 3 {
		return nil
	}
	var existing int
	if e = tx.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&existing); e != nil {
		return classify(e)
	}
	if existing != 0 || version != 0 {
		return incompatible
	}
	if _, e = tx.Exec(schema); e != nil {
		return classify(e)
	}
	return classify(tx.Commit())
}

func loadPayload(ctx context.Context, tx *sql.Tx, name string, out any) error {
	var b []byte
	e := tx.QueryRowContext(ctx, "SELECT data FROM payloads WHERE name=?", name).Scan(&b)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e == nil {
		e = json.Unmarshal(b, out)
	}
	return classifyContext(ctx, e)
}
func savePayload(ctx context.Context, tx *sql.Tx, name string, v any) error {
	b, e := encode(v)
	if e != nil {
		return classify(e)
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO payloads VALUES(?,?) ON CONFLICT(name) DO UPDATE SET data=excluded.data WHERE data<>excluded.data", name, b)
	return classifyContext(ctx, e)
}
func saveSummary(ctx context.Context, tx *sql.Tx, st state) error {
	b, e := encode(summary{st.Root, st.Revision, st.Coverage, st.ScanNS, st.Diagnostics})
	if e != nil {
		return classify(e)
	}
	_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO state VALUES(1,?)", b)
	return classifyContext(ctx, e)
}
