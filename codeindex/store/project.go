package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/sirmick/wash/codeindex/model"
)

// Count physical lines once per changed file. Mixed lines count as code.
// This deliberately conservative estimate does not try to parse every grammar.
type lineCounts struct {
	Total, Code, Comments, Blank int
	Generated                    bool
}

func countLines(lang string, src []byte) lineCounts {
	var c lineCounts
	header := bytes.ToLower(src[:min(2048, len(src))])
	c.Generated = bytes.Contains(header, []byte("code generated")) && bytes.Contains(header, []byte("do not edit")) ||
		bytes.Contains(header, []byte("@generated")) || bytes.Contains(header, []byte("automatically generated"))
	var prefix, open, close string
	switch lang {
	case "go", "javascript", "typescript", "tsx", "jsx", "java", "kotlin", "c", "cpp", "c_sharp", "rust", "swift", "php", "glsl", "scala", "dart", "zig", "objective_c":
		prefix, open, close = "//", "/*", "*/"
	case "css":
		open, close = "/*", "*/"
	case "bash", "sh", "python", "ruby", "make", "cmake", "meson", "dockerfile", "perl", "r", "powershell", "elixir", "julia":
		prefix = "#"
	case "lua", "sql", "haskell":
		prefix = "--"
	}
	block := false
	for len(src) > 0 {
		var line []byte
		line, src, _ = bytes.Cut(src, []byte{'\n'})
		c.Total++
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			c.Blank++
			continue
		}
		if prefix == "" && open == "" {
			continue
		}
		for len(line) > 0 {
			if block {
				_, after, ok := bytes.Cut(line, []byte(close))
				line = bytes.TrimSpace(after)
				block = !ok
			} else if open != "" && bytes.HasPrefix(line, []byte(open)) {
				block = true
				line = line[len(open):]
			} else if prefix != "" && bytes.HasPrefix(line, []byte(prefix)) {
				line = nil
			} else {
				break
			}
		}
		if len(line) == 0 {
			c.Comments++
		} else {
			c.Code++
		}
	}
	return c
}

func projectSummary(ctx context.Context, tx *sql.Tx) (*model.ProjectSummary, error) {
	out := &model.ProjectSummary{}
	byLang := map[string]*model.LanguageSummary{}
	// Older v3 snapshots predate the line counters. Read only their stored
	// text, never the live checkout, and keep the read transaction immutable.
	rows, err := tx.QueryContext(ctx, `SELECT f.path,f.record,json_extract(s.data,'$.lines'),
 CASE WHEN json_type(s.data,'$.lines') IS NULL THEN b.source END
 FROM files f JOIN summaries s USING(fid) JOIN bodies b USING(fid) ORDER BY f.path`)
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer rows.Close()
	best := 100
	for rows.Next() {
		var raw, record, summary, src []byte
		if err = rows.Scan(&raw, &record, &summary, &src); err != nil {
			return nil, classify(err)
		}
		var file model.FileRecord
		if err = json.Unmarshal(record, &file); err != nil {
			return nil, classify(err)
		}
		if !searchable(file.Disposition) {
			continue
		}
		var c lineCounts
		if summary == nil {
			c = countLines(file.Language, src)
		} else if err = json.Unmarshal(summary, &c); err != nil {
			return nil, classify(err)
		}
		l := byLang[file.Language]
		if l == nil {
			l = &model.LanguageSummary{Language: file.Language}
			byLang[file.Language] = l
		}
		l.Files++
		l.Lines += c.Total
		l.Code += c.Code
		l.Comments += c.Comments
		l.Blank += c.Blank
		path := strings.ToLower(string(raw))
		for rank, name := range []string{"readme.md", "readme.markdown", "readme", "readme.rst", "readme.txt"} {
			if path == name && rank < best {
				best = rank
				out.Readme = &model.RelatedNode{ID: file.ID, Path: file.Path, Kind: "file"}
			}
		}
		p := "/" + path
		if strings.Contains(p, "/vendor/") || strings.Contains(p, "/third_party/") || strings.Contains(p, "/third-party/") || strings.Contains(p, "/node_modules/") {
			out.Vendored++
		}
		if c.Generated || strings.Contains(p, "/generated/") || strings.Contains(p, ".gen.") || strings.Contains(p, ".generated.") || strings.HasSuffix(p, ".pb.go") {
			out.Generated++
		}
		if strings.Contains(p, "/test/") || strings.Contains(p, "/tests/") || strings.Contains(p, "/__tests__/") || strings.Contains(p, "/test_") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, ".test.") || strings.Contains(p, ".ctest.") || strings.Contains(p, ".spec.") {
			out.Tests++
		}
	}
	if err = rows.Err(); err != nil {
		return nil, classifyContext(ctx, err)
	}
	for _, l := range byLang {
		out.Languages = append(out.Languages, *l)
	}
	sort.Slice(out.Languages, func(i, j int) bool {
		a, b := out.Languages[i], out.Languages[j]
		if a.Code != b.Code {
			return a.Code > b.Code
		}
		if a.Lines != b.Lines {
			return a.Lines > b.Lines
		}
		return a.Language < b.Language
	})
	kinds, err := tx.QueryContext(ctx, "SELECT DISTINCT decl FROM fact_index WHERE kind=? ORDER BY decl", definitionNode)
	if err != nil {
		return nil, classifyContext(ctx, err)
	}
	defer kinds.Close()
	for kinds.Next() {
		var k string
		if err = kinds.Scan(&k); err != nil {
			return nil, classify(err)
		}
		out.SymbolKinds = append(out.SymbolKinds, k)
	}
	return out, classifyContext(ctx, kinds.Err())
}
