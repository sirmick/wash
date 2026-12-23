package wire

// OpenLocationRequest is supplied by the authenticated source service, never
// by its frontend. ByteOffset refers to the original indexed bytes.
type OpenLocationRequest struct {
	Root          string `json:"root"`
	Path          string `json:"path"`
	NativeContext string `json:"native_context"`
	TargetKind    string `json:"target_kind"`
	IndexedText   bool   `json:"indexed_text,omitempty"`
	ContentHash   string `json:"content_hash,omitempty"`
	ByteOffset    *int64 `json:"byte_offset,omitempty"`
}

type OpenLocationResult struct {
	State      string `json:"state"`
	InstanceID string `json:"instance_id"`
	Limitation string `json:"limitation,omitempty"`
}

// NativeLocation is delivered only by the synthetic router peer.
type NativeLocation struct {
	Token string `json:"token"`
	Path  string `json:"path"`
	Line  int    `json:"line,omitempty"`
	Col   int    `json:"col,omitempty"`
}
