package model

import "context"

type ErrorCode string

const (
	InvalidArgument      ErrorCode = "invalid_argument"
	NotFound             ErrorCode = "not_found"
	NotIndexed           ErrorCode = "not_indexed"
	StaleRevision        ErrorCode = "stale_revision"
	Busy                 ErrorCode = "busy"
	Canceled             ErrorCode = "canceled"
	ResourceExhausted    ErrorCode = "resource_exhausted"
	HostUnavailable      ErrorCode = "host_unavailable"
	UnsupportedOperation ErrorCode = "unsupported"
	IOFailure            ErrorCode = "io_failure"
	Internal             ErrorCode = "internal"
)

type APIError struct {
	Code            ErrorCode `json:"code"`
	Message         string    `json:"message"`
	Retryable       bool      `json:"retryable"`
	CurrentRevision Revision  `json:"current_revision,omitempty"`
}

func (e *APIError) Error() string { return string(e.Code) + ": " + e.Message }

// Query binds every answer to one checkout and one read transaction.
// Root is a cleaned absolute checkout path, never Root.ID. Empty Revision selects current.
type Query struct {
	Root     string   `json:"root"`
	Revision Revision `json:"revision,omitempty"`
}
type PageRequest struct {
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}
type Page struct {
	NextCursor string `json:"next_cursor,omitempty"`
	Truncated  bool   `json:"truncated"`
}
type Meta struct {
	Root        Root         `json:"root"`
	Revision    Revision     `json:"revision"`
	Coverage    []Coverage   `json:"coverage"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}
type Location struct {
	Kind FileKind `json:"kind,omitempty"`
	// IndexedText is set by the engine inventory, never by the Open caller.
	IndexedText bool   `json:"indexed_text,omitempty"`
	Root        Root   `json:"root"`
	Path        Path   `json:"path"`
	Range       *Range `json:"range,omitempty"`
	Content     Digest `json:"content,omitempty"`
	GitObject   string `json:"git_object,omitempty"`
}
type OverviewRequest struct {
	Query
	PageRequest
}
type Component struct {
	ID       ID     `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Files    []ID   `json:"files"`
	Evidence []ID   `json:"evidence"`
}
type EntryPoint struct {
	Definition ID         `json:"definition"`
	Kind       string     `json:"kind"`
	Condition  string     `json:"condition,omitempty"`
	Provenance Provenance `json:"provenance"`
}
type OverviewResult struct {
	Meta
	Health *IndexHealth `json:"health,omitempty"`
	Page
	Project     *ProjectSummary `json:"project,omitempty"`
	Components  []Component     `json:"components"`
	EntryPoints []EntryPoint    `json:"entry_points"`
}
type ProjectSummary struct {
	Readme      *RelatedNode      `json:"readme,omitempty"`
	Languages   []LanguageSummary `json:"languages"`
	Tests       int               `json:"tests"`
	Generated   int               `json:"generated"`
	Vendored    int               `json:"vendored"`
	SymbolKinds []string          `json:"symbol_kinds"`
}
type LanguageSummary struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Lines    int    `json:"lines"`
	Code     int    `json:"code"`
	Comments int    `json:"comments"`
	Blank    int    `json:"blank"`
}
type InspectRequest struct {
	Query
	Navigation   bool              `json:"navigation,omitempty"`
	ID           ID                `json:"id,omitempty"`
	Historical   *HistoricalSource `json:"historical,omitempty"`
	MaxBytes     int               `json:"max_bytes,omitempty"`
	ContextLines int               `json:"context_lines,omitempty"`
}
type InspectResult struct {
	Meta
	Links []SourceLink `json:"links,omitempty"`
	// Historical repeats the selector only after verifying its exact retained change provenance.
	Historical *HistoricalSource `json:"historical,omitempty"`
	// Location is absent for non-file nodes (components and Git commits).
	Location     *Location   `json:"location,omitempty"`
	Component    *Component  `json:"component,omitempty"`
	Commit       *Commit     `json:"commit,omitempty"`
	File         *FileRecord `json:"file,omitempty"`
	Definition   *Definition `json:"definition,omitempty"`
	Reference    *Reference  `json:"reference,omitempty"`
	Excerpt      Text        `json:"excerpt"`
	ExcerptRange *Range      `json:"excerpt_range,omitempty"`
	Truncated    bool        `json:"truncated"`
}

// SourceLink spans are half-open absolute byte offsets in the indexed file.
type SourceLink struct {
	Start     int64         `json:"start"`
	End       int64         `json:"end"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	Signature string        `json:"signature,omitempty"`
	Targets   []RelatedNode `json:"targets,omitempty"`
	State     EdgeState     `json:"state"`
	Partial   bool          `json:"partial,omitempty"`
}
type SearchCorpus string

const (
	CurrentSource   SearchCorpus = "current"
	HistoryMessages SearchCorpus = "history"
)

type SearchRequest struct {
	Query
	PageRequest
	Mode       string       `json:"mode,omitempty"`
	SymbolKind string       `json:"symbol_kind,omitempty"`
	Text       string       `json:"text"`
	Corpus     SearchCorpus `json:"corpus,omitempty"`
	Language   string       `json:"language,omitempty"`
	PathPrefix Path         `json:"path_prefix,omitempty"`
}
type SearchHit struct {
	FileID   ID              `json:"file_id,omitempty"`
	Kind     string          `json:"kind,omitempty"`
	Symbols  []SymbolSummary `json:"symbols,omitempty"`
	ID       ID              `json:"id"`
	Location *Location       `json:"location,omitempty"`
	Commit   string          `json:"commit,omitempty"`
	Score    float64         `json:"score"`
	Excerpt  Text            `json:"excerpt"`
}
type SymbolSummary struct {
	Extractor string `json:"extractor,omitempty"`
	ID        ID     `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Line      int64  `json:"line,omitempty"`
}
type SearchResult struct {
	Meta
	Page
	Hits []SearchHit `json:"hits"`
}
type Direction string

const (
	Incoming Direction = "incoming"
	Outgoing Direction = "outgoing"
	Both     Direction = "both"
)

type RelatedRequest struct {
	Query
	PageRequest
	ID                ID         `json:"id"`
	Direction         Direction  `json:"direction"`
	Kinds             []EdgeKind `json:"kinds,omitempty"`
	Depth             int        `json:"depth,omitempty"`
	IncludeCandidates bool       `json:"include_candidates"`
}
type RelatedResult struct {
	Meta
	Page
	Edges []Edge        `json:"edges"`
	Nodes []RelatedNode `json:"nodes,omitempty"`
}

// RelatedNode describes an endpoint in the same snapshot as the returned page.
// Inspect remains the source of ranges, excerpts and evidence.
type RelatedNode struct {
	ID      ID     `json:"id"`
	Path    Path   `json:"path"`
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Package string `json:"package,omitempty"`
}
type HistoryRequest struct {
	Query
	PageRequest
	Ref    RefName `json:"ref,omitempty"`
	Path   Path    `json:"path,omitempty"`
	Enrich bool    `json:"enrich"`
	// Mode and MaxCommits control explicit ingestion, independently of query pagination.
	Mode       HistoryMode `json:"mode,omitempty"`
	MaxCommits int         `json:"max_commits,omitempty"`
}

// Git identity/message fields remain bytes to avoid lossy UTF-8 conversion. Parent order is intrinsic.
type GitPerson struct {
	Name        Text   `json:"name"`
	Email       Text   `json:"email"`
	UnixSeconds int64  `json:"unix_seconds"`
	Timezone    string `json:"timezone"`
}
type Commit struct {
	ObjectID  string    `json:"object_id"`
	Parents   []string  `json:"parents"`
	Author    GitPerson `json:"author"`
	Committer GitPerson `json:"committer"`
	Message   Text      `json:"message"`
}
type ChangeKind string

const (
	Added    ChangeKind = "add"
	Deleted  ChangeKind = "delete"
	Modified ChangeKind = "modify"
)

// ParentOrdinal is zero based; -1 means the empty tree for a root commit.
type Change struct {
	Commit        string     `json:"commit"`
	ParentOrdinal int        `json:"parent_ordinal"`
	Path          Path       `json:"path"`
	Kind          ChangeKind `json:"kind"`
	BeforeBlob    string     `json:"before_blob,omitempty"`
	AfterBlob     string     `json:"after_blob,omitempty"`
	BeforeMode    uint32     `json:"before_mode"`
	AfterMode     uint32     `json:"after_mode"`
}
type HistoryCoverage struct {
	Bounded        bool        `json:"bounded"`
	Refs           []RefTarget `json:"refs"`
	Complete       bool        `json:"complete"`
	Shallow        bool        `json:"shallow"`
	MissingObjects []string    `json:"missing_objects"`
}
type HistoryResult struct {
	Meta
	Page
	CoverageHistory HistoryCoverage `json:"history_coverage"`
	Commits         []Commit        `json:"commits"`
	Changes         []Change        `json:"changes"`
}
type StatusRequest struct {
	Root string `json:"root"`
}
type Freshness string

const (
	Unknown       Freshness = "unknown"
	CurrentAtScan Freshness = "current_at_scan"
	Dirty         Freshness = "dirty"
)

type StatusResult struct {
	Meta
	Health     *IndexHealth `json:"health,omitempty"`
	Indexed    bool         `json:"indexed"`
	Freshness  Freshness    `json:"freshness"`
	LastScanNS int64        `json:"last_scan_ns"`
	Job        *Progress    `json:"job,omitempty"`
}
type ScanRequest struct {
	Root              string            `json:"root"`
	Verify            bool              `json:"verify"`
	Workers           int               `json:"workers,omitempty"`
	Exclusions        []string          `json:"exclusions,omitempty"`
	LanguageOverrides map[string]string `json:"language_overrides,omitempty"`
}
type Progress struct {
	JobID      string `json:"job_id"`
	Phase      string `json:"phase"`
	FilesDone  int64  `json:"files_done"`
	FilesTotal int64  `json:"files_total"`
}
type ScanResult struct {
	Meta
	Health     *IndexHealth `json:"health,omitempty"`
	JobID      string       `json:"job_id"`
	Discovered int64        `json:"discovered"`
	Read       int64        `json:"read"`
	Reused     int64        `json:"reused"`
	Deleted    int64        `json:"deleted"`
}
type OpenRequest struct {
	Query
	ID        ID    `json:"id,omitempty"`
	Directory *Path `json:"directory,omitempty"`
}
type OpenState string

const (
	Opened        OpenState = "opened"
	OpenedStale   OpenState = "opened_stale"
	MissingTarget OpenState = "missing_target"
)

type OpenResult struct {
	Meta
	Location Location  `json:"location"`
	State    OpenState `json:"state"`
}

// ReadOperations never refresh source or implicitly ingest history. Enrich requires a separate authorized adapter path.
type ReadOperations interface {
	Overview(context.Context, OverviewRequest) (OverviewResult, error)
	Inspect(context.Context, InspectRequest) (InspectResult, error)
	Search(context.Context, SearchRequest) (SearchResult, error)
	Related(context.Context, RelatedRequest) (RelatedResult, error)
	History(context.Context, HistoryRequest) (HistoryResult, error)
	Status(context.Context, StatusRequest) (StatusResult, error)
}
type Operations interface {
	ReadOperations
	Scan(context.Context, ScanRequest) (ScanResult, error)
	Open(context.Context, OpenRequest) (OpenResult, error)
}

// HostOpener verifies live existence/content and returns stale/missing explicitly. Nil host means HostUnavailable.
type HostOpener interface {
	Open(context.Context, Location) (OpenState, error)
}
type Extractor interface {
	Capabilities(language string) Capabilities
	Extract(context.Context, FileInput) (FileFacts, error)
}

// Resolver must include negative dependencies or conservatively recompute the full affected scope.
type Resolver interface {
	Resolve(context.Context, []FileFacts) (ResolutionResult, error)
}
type ResolutionResult struct {
	Edges        []Edge             `json:"edges"`
	Dependencies []LookupDependency `json:"dependencies"`
	Diagnostics  []Diagnostic       `json:"diagnostics"`
}

// Store permits one writer; Begin rejects mismatched expected revision (empty means no published index).
// Snapshot binds all methods to one read transaction; its Close releases the transaction.
type Store interface {
	Begin(context.Context, Root, Revision) (Publication, error)
	Snapshot(context.Context, Query) (Snapshot, error)
	PublishHistory(context.Context, Root, Revision, HistoryBatch) (Revision, error)
}
type Snapshot interface {
	ReadOperations
	Close() error
}

// Publication stages on disk. Put replaces one file's facts; Reuse carries an unchanged file forward.
// Commit requires a complete manifest, removes absent paths, atomically replaces facts/resolution/FTS,
// and checks all manifest files were supplied or reused. Abort is idempotent, including after Commit.
type Publication interface {
	Put(context.Context, FileInput, FileFacts) error
	Reuse(context.Context, FileRecord) error
	Commit(context.Context, Manifest, ResolutionResult) (Revision, error)
	Abort(context.Context) error
}

// Scanner owns complete enumeration and stable stat-before/read/stat-after acquisition.
// A non-nil error aborts publication, never authorizes deletion of unvisited paths.
type Scanner interface {
	Scan(context.Context, ScanRequest, func(FileInput) error) (ScanInventory, error)
}
type ScanInventory struct {
	Files       []FileRecord `json:"files"`
	Complete    bool         `json:"complete"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// HistoryProvider collects exact Git data; it never writes the index or serves cached query pages.
// Collect captures ref targets before walking; ReadBlob returns bounded exact bytes without a live-file fallback.
type HistoryProvider interface {
	Collect(context.Context, HistoryCollectRequest) (HistoryBatch, error)
	ReadBlob(context.Context, BlobRequest) (BlobResult, error)
}
