package model

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// RefName is HEAD or a fully qualified Git ref, with exact filename bytes.
// Like Path, JSON is a readable UTF-8 string or a tagged base64 object.
type RefName string

func (r RefName) Validate() error {
	s := string(r)
	if s == "HEAD" {
		return nil
	}
	if !strings.HasPrefix(s, "refs/") || strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") || strings.Contains(s, "@{") {
		return fmt.Errorf("invalid Git ref name")
	}
	for _, c := range []byte(s) {
		if c <= 0x20 || c == 0x7f || strings.ContainsRune("~^:?*[\\", rune(c)) {
			return fmt.Errorf("invalid Git ref byte")
		}
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("invalid Git ref component")
		}
	}
	return nil
}
func (r RefName) MarshalJSON() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return marshalText([]byte(r))
}
func (r *RefName) UnmarshalJSON(b []byte) error {
	raw, err := unmarshalText(b)
	if err != nil {
		return err
	}
	v := RefName(raw)
	if err = v.Validate(); err != nil {
		return err
	}
	*r = v
	return nil
}

type HistoryMode string

const (
	HistoryMerge   HistoryMode = "merge"
	HistoryReplace HistoryMode = "replace"
)

// HistoryCollectRequest is ingestion, not pagination. Empty Refs means HEAD.
// Mode is explicit. Resource limits/cancellation return an error, never a successful partial walk.
type HistoryCollectRequest struct {
	Root string      `json:"root"`
	Refs []RefName   `json:"refs"`
	Mode HistoryMode `json:"mode"`
}

// HistoryBatch contains complete records for its captured scope, not a query page.
// TraversalComplete means the collector finished; Coverage.Complete also requires no missing/shallow history.
// Merge unions immutable records under identical ref targets. Replace changes the selected scope atomically.
type HistoryBatch struct {
	Mode              HistoryMode     `json:"mode"`
	TraversalComplete bool            `json:"traversal_complete"`
	Coverage          HistoryCoverage `json:"coverage"`
	Commits           []Commit        `json:"commits"`
	Changes           []Change        `json:"changes"`
}

// HistoricalSource selects an exact retained before/after blob at Path, including deleted paths.
// It does not select old symbols or a retained source-index snapshot.
type HistoricalSource struct {
	Blob      string `json:"blob"`
	Path      Path   `json:"path"`
	StartByte int64  `json:"start_byte,omitempty"`
}
type BlobRequest struct {
	Root         string `json:"root"`
	ObjectID     string `json:"object_id"`
	StartByte    int64  `json:"start_byte,omitempty"`
	MaxBytes     int    `json:"max_bytes,omitempty"`
	ContextLines int    `json:"context_lines,omitempty"`
}
type BlobResult struct {
	ObjectID  string `json:"object_id"`
	Content   Digest `json:"content"`
	Size      int64  `json:"size"`
	Bytes     []byte `json:"bytes"`
	Range     Range  `json:"range"`
	Truncated bool   `json:"truncated"`
}

func validObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(b) == s
}
func validateExcerpt(maxBytes, contextLines int) error {
	if maxBytes < 0 || maxBytes > 1<<20 || contextLines < 0 || contextLines > 1000 {
		return &APIError{Code: InvalidArgument, Message: "max_bytes must be 0..1048576; context_lines must be 0..1000"}
	}
	return nil
}
func (r InspectRequest) Validate() error {
	if err := validateExcerpt(r.MaxBytes, r.ContextLines); err != nil {
		return err
	}
	if (r.ID == "") == (r.Historical == nil) {
		return &APIError{Code: InvalidArgument, Message: "select exactly one ID or historical source"}
	}
	if h := r.Historical; h != nil {
		if !validObjectID(h.Blob) || h.StartByte < 0 {
			return &APIError{Code: InvalidArgument, Message: "historical source requires exact object ID and nonnegative byte offset"}
		}
		if err := h.Path.Validate(); err != nil {
			return &APIError{Code: InvalidArgument, Message: err.Error()}
		}
	}
	return nil
}
func (r BlobRequest) Validate() error {
	if err := validateExcerpt(r.MaxBytes, r.ContextLines); err != nil {
		return err
	}
	if !validObjectID(r.ObjectID) || r.StartByte < 0 {
		return &APIError{Code: InvalidArgument, Message: "blob requires exact object ID and nonnegative byte offset"}
	}
	return nil
}
