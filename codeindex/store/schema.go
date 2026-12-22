package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
	"strings"
)

type summary struct {
	Root        model.Root
	Revision    model.Revision
	Coverage    []model.Coverage
	ScanNS      int64
	Diagnostics []model.Diagnostic
}

func initialize(db *sql.DB) error {
	ctx := context.Background()
	if _, e := db.Exec("PRAGMA auto_vacuum=INCREMENTAL"); e != nil {
		return classifyContext(ctx, e)
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return classifyContext(ctx, e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`CREATE TABLE IF NOT EXISTS state(id INTEGER PRIMARY KEY CHECK(id=1),data BLOB NOT NULL);CREATE TABLE IF NOT EXISTS files(path BLOB PRIMARY KEY,record BLOB NOT NULL,facts BLOB NOT NULL,source BLOB);CREATE TABLE IF NOT EXISTS payloads(name TEXT PRIMARY KEY,data BLOB NOT NULL);CREATE TABLE IF NOT EXISTS fact_index(id TEXT PRIMARY KEY,path BLOB NOT NULL,kind TEXT NOT NULL,data BLOB NOT NULL);CREATE VIRTUAL TABLE IF NOT EXISTS history_fts USING fts5(id UNINDEXED,text);`); e != nil {
		return classifyContext(ctx, e)
	}
	var version int
	if e = tx.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return classifyContext(ctx, e)
	}
	if version > 2 {
		return api(model.UnsupportedOperation, "newer index schema")
	}
	if version < 2 {
		st, e := readState(ctx, tx)
		if e != nil {
			return classifyContext(ctx, e)
		}
		if _, e = tx.Exec(`DROP TABLE IF EXISTS current_fts;CREATE VIRTUAL TABLE current_fts USING fts5(id UNINDEXED,path UNINDEXED,language UNINDEXED,span UNINDEXED,text,path_text,names);PRAGMA user_version=2;`); e != nil {
			return classifyContext(ctx, e)
		}
		fs, e := rowsFacts(ctx, tx, "files")
		if e != nil {
			return e
		}
		for _, f := range fs {
			var src []byte
			if e = tx.QueryRowContext(ctx, "SELECT source FROM files WHERE path=?", []byte(f.File.Path)).Scan(&src); e != nil {
				return classifyContext(ctx, e)
			}
			if e = validateInput(model.FileInput{File: f.File, Content: src, Versions: f.Versions}, f); e != nil {
				return api(model.InvalidArgument, "legacy index violates publication invariants; rebuild required")
			}
		}
		if e = populateIndexes(ctx, tx, fs); e != nil {
			return e
		}
		if st.Revision != "" {
			st.Diagnostics = st.Resolution.Diagnostics
			st.Revision, e = revisionFor(st.Manifest, st.Resolution, st.History)
			if e != nil {
				return e
			}
			if e = saveState(ctx, tx, st); e != nil {
				return e
			}
		}
	}
	return classify(tx.Commit())
}
func loadPayload(ctx context.Context, tx *sql.Tx, name string, out any) error {
	var b []byte
	e := tx.QueryRowContext(ctx, "SELECT data FROM payloads WHERE name=?", name).Scan(&b)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return classifyContext(ctx, e)
	}
	return classify(json.Unmarshal(b, out))
}
func saveState(ctx context.Context, tx *sql.Tx, st state) error {
	for _, p := range []struct {
		name  string
		value any
	}{{"manifest", st.Manifest}, {"resolution", st.Resolution}, {"history", st.History}} {
		b, e := encode(p.value)
		if e != nil {
			return classifyContext(ctx, e)
		}
		if _, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO payloads VALUES(?,?)", p.name, b); e != nil {
			return classifyContext(ctx, e)
		}
	}
	b, e := encode(summary{st.Root, st.Revision, st.Coverage, st.ScanNS, st.Diagnostics})
	if e != nil {
		return classifyContext(ctx, e)
	}
	_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO state VALUES(1,?)", b)
	return classifyContext(ctx, e)
}
func populateIndexes(ctx context.Context, tx *sql.Tx, fs []model.FileFacts) error {
	if _, e := tx.ExecContext(ctx, "DELETE FROM current_fts;DELETE FROM fact_index;"); e != nil {
		return classifyContext(ctx, e)
	}
	for _, f := range fs {
		add := func(id model.ID, kind string, v any) error {
			b, e := encode(v)
			if e != nil {
				return classifyContext(ctx, e)
			}
			_, e = tx.ExecContext(ctx, "INSERT INTO fact_index VALUES(?,?,?,?)", string(id), []byte(f.File.Path), kind, b)
			return classifyContext(ctx, e)
		}
		if e := add(f.File.ID, "file", f.File); e != nil {
			return e
		}
		names := []string{}
		for _, d := range f.Definitions {
			if e := add(d.ID, "definition", d); e != nil {
				return e
			}
			names = append(names, d.Name)
		}
		for _, r := range f.References {
			if e := add(r.ID, "reference", r); e != nil {
				return e
			}
		}
		sort.Strings(names)
		for _, c := range f.Chunks {
			if e := add(c.ID, "chunk", c.Range); e != nil {
				return e
			}
			span, _ := encode(c.Range)
			if _, e := tx.ExecContext(ctx, "INSERT INTO current_fts VALUES(?,?,?,?,?,?,?)", string(c.ID), []byte(f.File.Path), f.File.Language, span, string(c.Text), string(f.File.Path), strings.Join(names, " ")); e != nil {
				return classifyContext(ctx, e)
			}
		}
		// Empty searchable files still expose their path without inventing source bytes.
		if searchable(f.File.Disposition) && len(f.Chunks) == 0 {
			span, _ := encode(model.Range{})
			if _, e := tx.ExecContext(ctx, "INSERT INTO current_fts VALUES(?,?,?,?,?,?,?)", string(f.File.ID), []byte(f.File.Path), f.File.Language, span, "", string(f.File.Path), strings.Join(names, " ")); e != nil {
				return classifyContext(ctx, e)
			}
		}
	}
	return nil
}
