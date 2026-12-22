package model

import (
	"encoding/json"
	"fmt"
	"sort"
)

// CanonicalManifest copies before sorting. Arrays representing sets are sorted by raw bytes;
// duplicate paths/ref names are rejected, never resolved according to input order.
func CanonicalManifest(m Manifest) ([]byte, error) {
	m.Files = append([]ManifestFile{}, m.Files...)
	m.Refs = append([]RefTarget{}, m.Refs...)
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	sort.Slice(m.Refs, func(i, j int) bool { return m.Refs[i].Name < m.Refs[j].Name })
	for i, f := range m.Files {
		if err := f.Path.Validate(); err != nil {
			return nil, err
		}
		if i > 0 && m.Files[i-1].Path == f.Path {
			return nil, fmt.Errorf("duplicate path")
		}
	}
	for i, r := range m.Refs {
		if err := r.Name.Validate(); err != nil {
			return nil, err
		}
		if r.ObjectID == "" {
			return nil, fmt.Errorf("empty ref")
		}
		if i > 0 && m.Refs[i-1].Name == r.Name {
			return nil, fmt.Errorf("duplicate ref")
		}
	}
	return json.Marshal(m)
}
func ManifestDigest(m Manifest) (Digest, error) {
	b, err := CanonicalManifest(m)
	if err != nil {
		return "", err
	}
	return HashContent(b), nil
}

// MaxRelatedDepth is the shared traversal bound for core, CLI and MCP validation.
// A requested depth of zero selects the default single hop.
const MaxRelatedDepth = 32

// ValidatePage enforces common bounds; zero limit means 50, maximum is 500.
func ValidatePage(q Query, p PageRequest) error {
	if p.Limit < 0 || p.Limit > 500 {
		return &APIError{Code: InvalidArgument, Message: "limit must be 0..500"}
	}
	if p.Cursor != "" && q.Revision == "" {
		return &APIError{Code: InvalidArgument, Message: "cursor requires revision"}
	}
	return nil
}
