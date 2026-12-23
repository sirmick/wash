package model

// Root binds an index locally; it never participates in portable fact identity.
type Root struct {
	ID           string `json:"id"`
	Host         string `json:"host"`
	AbsolutePath string `json:"absolute_path"`
}
type FileKind string

const (
	Regular   FileKind = "regular"
	Symlink   FileKind = "symlink"
	Directory FileKind = "directory"
)

type SourceKind string

const (
	WorkingTree SourceKind = "working_tree"
	GitBlob     SourceKind = "git_blob"
)

// Stat is operational metadata, excluded from logical canonical exports. Times are Unix nanoseconds.
// IdentityKnown distinguishes unavailable device/inode from zero-valued identifiers.
type Stat struct {
	Mode                  uint32 `json:"mode"`
	Size                  int64  `json:"size"`
	MTimeNS               int64  `json:"mtime_ns"`
	CTimeNS               int64  `json:"ctime_ns"`
	Device                uint64 `json:"device"`
	Inode                 uint64 `json:"inode"`
	IdentityKnown         bool   `json:"identity_known"`
	ValidationWatermarkNS int64  `json:"validation_watermark_ns"`
	RacyClean             bool   `json:"racy_clean"`
}

// FileDisposition is one mutually exclusive inventory outcome; unsupported text is still searchable.
type FileDisposition string

const (
	DispositionIndexed     FileDisposition = "indexed"
	DispositionTextOnly    FileDisposition = "text_only"
	DispositionUnsupported FileDisposition = "unsupported"
	DispositionBinary      FileDisposition = "binary"
	DispositionSkipped     FileDisposition = "skipped"
	DispositionError       FileDisposition = "error"
)

type FileRecord struct {
	CtagsSymbols int64           `json:"ctags_symbols,omitempty"`
	Disposition  FileDisposition `json:"disposition"`
	Reason       string          `json:"reason,omitempty"`
	ID           ID              `json:"id"`
	Path         Path            `json:"path"`
	Kind         FileKind        `json:"kind"`
	Source       SourceKind      `json:"source"`
	Content      Digest          `json:"content"`
	Size         int64           `json:"size"`
	Language     string          `json:"language"`
	Stat         Stat            `json:"stat"`
	// LinkTarget preserves raw bytes and is never followed outside the root.
	LinkTarget      []byte `json:"link_target,omitempty"`
	ExclusionReason string `json:"exclusion_reason,omitempty"`
}
type Support string

const (
	Unsupported Support = "unsupported"
	Supported   Support = "supported"
	Partial     Support = "partial"
)

type Capability struct {
	Support Support `json:"support"`
	Reason  string  `json:"reason,omitempty"`
	Version string  `json:"version,omitempty"`
}
type Capabilities struct {
	Text        Capability `json:"text"`
	Parse       Capability `json:"parse"`
	Definitions Capability `json:"definitions"`
	Calls       Capability `json:"calls"`
	Imports     Capability `json:"imports"`
	Resolution  Capability `json:"resolution"`
}
type Severity string

const (
	Info    Severity = "info"
	Warning Severity = "warning"
	Error   Severity = "error"
)

type Diagnostic struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Path     Path     `json:"path,omitempty"`
	Range    *Range   `json:"range,omitempty"`
}
type Versions struct {
	Grammar   string `json:"grammar"`
	Extractor string `json:"extractor"`
	Resolver  string `json:"resolver"`
	Ranking   string `json:"ranking"`
	Ignore    string `json:"ignore"`
}
type Definition struct {
	Extractor string `json:"extractor,omitempty"`
	ID        ID     `json:"id"`
	File      ID     `json:"file"`
	Scope     ID     `json:"scope,omitempty"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Range     Range  `json:"range"`
}
type EdgeKind string

const (
	Contains   EdgeKind = "contains"
	Imports    EdgeKind = "imports"
	References EdgeKind = "references"
	Calls      EdgeKind = "calls"
)

type Reference struct {
	ID            ID       `json:"id"`
	File          ID       `json:"file"`
	Scope         ID       `json:"scope,omitempty"`
	Container     ID       `json:"container,omitempty"`
	Kind          EdgeKind `json:"kind"`
	WrittenTarget string   `json:"written_target"`
	Receiver      string   `json:"receiver,omitempty"`
	ImportContext string   `json:"import_context,omitempty"`
	Range         Range    `json:"range"`
}
type Scope struct {
	ID     ID     `json:"id"`
	Parent ID     `json:"parent,omitempty"`
	File   ID     `json:"file"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Range  Range  `json:"range"`
}
type EdgeState string

const (
	Confirmed  EdgeState = "confirmed"
	Candidate  EdgeState = "candidate"
	Unresolved EdgeState = "unresolved"
	External   EdgeState = "external"
)

type Provenance struct {
	Method   string `json:"method"`
	Version  string `json:"version"`
	Evidence []ID   `json:"evidence"`
}
type Edge struct {
	ID             ID         `json:"id"`
	From           ID         `json:"from"`
	To             ID         `json:"to,omitempty"`
	ExternalTarget string     `json:"external_target,omitempty"`
	Kind           EdgeKind   `json:"kind"`
	State          EdgeState  `json:"state"`
	Provenance     Provenance `json:"provenance"`
}

// LookupDependency records both positive and negative lookups. Added definitions invalidate misses.
type LookupDependency struct {
	Reference    ID     `json:"reference"`
	Scope        ID     `json:"scope"`
	Name         string `json:"name"`
	ScopeVersion Digest `json:"scope_version"`
	Matches      []ID   `json:"matches"`
}
type TextChunk struct {
	ID    ID     `json:"id"`
	Range Range  `json:"range"`
	Text  []byte `json:"text"`
}
type FileInput struct {
	File     FileRecord `json:"file"`
	Content  []byte     `json:"content"`
	Versions Versions   `json:"versions"`
}

// FileFacts is path-instantiated. Context-free parse caches must instantiate IDs separately per path.
type FileFacts struct {
	File         FileRecord   `json:"file"`
	Versions     Versions     `json:"versions"`
	Capabilities Capabilities `json:"capabilities"`
	Definitions  []Definition `json:"definitions"`
	References   []Reference  `json:"references"`
	Scopes       []Scope      `json:"scopes"`
	Chunks       []TextChunk  `json:"chunks"`
	Diagnostics  []Diagnostic `json:"diagnostics"`
}

// Coverage counts discovered non-directory entries, including excluded paths and symlinks.
// The six disposition counts sum to Files. Errors prevent publication.
type Coverage struct {
	CtagsSymbols int64          `json:"ctags_symbols,omitempty"`
	Symbols      *int64         `json:"symbols,omitempty"`
	Example      *CoverageIssue `json:"example,omitempty"`
	Indexed      int64          `json:"indexed"`
	Unsupported  int64          `json:"unsupported"`
	Binary       int64          `json:"binary"`
	Skipped      int64          `json:"skipped"`
	Errors       int64          `json:"errors"`
	Language     string         `json:"language"`
	Files        int64          `json:"files"`
	Bytes        int64          `json:"bytes"`
	Parsed       int64          `json:"parsed"`
	ParseErrors  int64          `json:"parse_errors"`
	TextOnly     int64          `json:"text_only"`
	Capabilities Capabilities   `json:"capabilities"`
}
type ManifestFile struct {
	Disposition FileDisposition `json:"disposition"`
	Reason      string          `json:"reason,omitempty"`
	// Mode is the portable file type/permission mode, not device or inode metadata.
	Mode            uint32     `json:"mode"`
	Path            Path       `json:"path"`
	Kind            FileKind   `json:"kind"`
	Source          SourceKind `json:"source"`
	Content         Digest     `json:"content"`
	Language        string     `json:"language"`
	ExclusionReason string     `json:"exclusion_reason,omitempty"`
}
type RefTarget struct {
	Name     RefName `json:"name"`
	ObjectID string  `json:"object_id"`
}
type Manifest struct {
	Files         []ManifestFile `json:"files"`
	Configuration Digest         `json:"configuration"`
	Versions      Versions       `json:"versions"`
	HistoryPolicy string         `json:"history_policy"`
	Refs          []RefTarget    `json:"refs"`
}
