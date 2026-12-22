// Package model defines the shared source-index contracts. It has no engine or host dependencies.
package model

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Path is a slash-separated root-relative sequence of filename bytes, not necessarily UTF-8.
// JSON uses base64 to preserve invalid UTF-8, newlines and literal percent signs.
type Path string

func (p Path) Validate() error {
	if p == "" || strings.HasPrefix(string(p), "/") || strings.ContainsRune(string(p), 0) {
		return fmt.Errorf("invalid relative path")
	}
	for _, s := range strings.Split(string(p), "/") {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("noncanonical relative path")
		}
	}
	return nil
}
func (p Path) MarshalJSON() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(base64.StdEncoding.EncodeToString([]byte(p)))
}
func (p *Path) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return err
	}
	q := Path(raw)
	if err = q.Validate(); err != nil {
		return err
	}
	*p = q
	return nil
}

type ID string
type Digest string
type Revision string

// HashContent identifies exact bytes; it is not a signature or authentication mechanism.
func HashContent(b []byte) Digest { h := sha256.Sum256(b); return Digest(hex.EncodeToString(h[:])) }

// FactID hashes a versioned domain and length-prefixed fields. Callers must pass ordered,
// canonical fields; absolute roots, scan times, stat metadata and worker order are forbidden.
func FactID(domain string, fields ...string) ID {
	h := sha256.New()
	for _, s := range append([]string{"codeindex.fact.v1", domain}, fields...) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	return ID(hex.EncodeToString(h.Sum(nil)))
}

// Position uses zero-based bytes, line and byte-column (not Unicode scalar or UTF-16 columns).
type Position struct {
	Byte   int64 `json:"byte"`
	Line   int64 `json:"line"`
	Column int64 `json:"column"`
}

// Range is half-open. Empty ranges and EOF positions are valid.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

func (r Range) Validate(size int64) error {
	a, b := r.Start, r.End
	if size < 0 || a.Byte < 0 || b.Byte < a.Byte || b.Byte > size || a.Line < 0 || b.Line < a.Line || a.Column < 0 || b.Column < 0 || (a.Line == b.Line && b.Column < a.Column) {
		return fmt.Errorf("invalid source range")
	}
	return nil
}

// RangeFor derives positions from exact bytes. LF advances line; CR and UTF-8 bytes count as columns.
func RangeFor(source []byte, start, end int64) (Range, error) {
	if start < 0 || end < start || end > int64(len(source)) {
		return Range{}, fmt.Errorf("invalid byte offsets")
	}
	pos := Position{}
	var r Range
	for i := int64(0); i <= end; i++ {
		pos.Byte = i
		if i == start {
			r.Start = pos
		}
		if i == end {
			r.End = pos
			break
		}
		if source[i] == '\n' {
			pos.Line++
			pos.Column = 0
		} else {
			pos.Column++
		}
	}
	return r, nil
}
func FileID(path Path) ID { return FactID("file", string(path)) }
func DefinitionID(path Path, content Digest, version, name, kind string, r Range) ID {
	return FactID("definition", string(path), string(content), version, name, kind, fmt.Sprint(r.Start.Byte), fmt.Sprint(r.End.Byte))
}
func ReferenceID(path Path, content Digest, version, kind, target string, r Range) ID {
	return FactID("reference", string(path), string(content), version, kind, target, fmt.Sprint(r.Start.Byte), fmt.Sprint(r.End.Byte))
}

// ScopeID identifies one path-instantiated lexical scope.
func ScopeID(path Path, content Digest, version, kind, name string, r Range) ID {
	return FactID("scope", string(path), string(content), version, kind, name, fmt.Sprint(r.Start.Byte), fmt.Sprint(r.End.Byte))
}
func ChunkID(path Path, content Digest, version string, r Range) ID {
	return FactID("chunk", string(path), string(content), version, fmt.Sprint(r.Start.Byte), fmt.Sprint(r.End.Byte))
}

// EdgeID includes resolver provenance and canonical evidence, independent of evidence arrival order.
func EdgeID(from, to ID, external string, kind EdgeKind, state EdgeState, p Provenance) ID {
	evidence := append([]ID(nil), p.Evidence...)
	sort.Slice(evidence, func(i, j int) bool { return evidence[i] < evidence[j] })
	fields := []string{string(from), string(to), external, string(kind), string(state), p.Method, p.Version}
	for i, id := range evidence {
		if i == 0 || id != evidence[i-1] {
			fields = append(fields, string(id))
		}
	}
	return FactID("edge", fields...)
}
