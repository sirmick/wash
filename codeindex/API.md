# Shared API contract (M1)

`model` is the dependency boundary. Scanner, extraction, storage, history and
adapters import it; it imports none of them. All exported wire fields have explicit
snake_case JSON names. CLI and MCP deserialize identical requests and serialize
identical results/errors. Explain, retained working-tree snapshots and historical
symbol lineage are deferred.

## Identity and canonical data

`Path` contains raw root-relative Unix filename bytes, including invalid UTF-8.
JSON is a readable string for valid UTF-8, such as `"src/main.go"`. Invalid
UTF-8 uses an explicit object, for example `{"base64":"/w=="}` for byte 0xff.
Strings are always literal: `"YWJj"` means the four filename bytes YWJj, not abc.
Newlines use ordinary JSON escaping (`"a\nb"`) and round-trip unchanged.
Tagged objects contain exactly one `base64` string with standard padded encoding.
Malformed tags/base64 and null are rejected. It rejects absolute paths, NUL,
empty segments, `.` and `..`. Backslash is
a literal filename byte. Validate programmatically constructed paths at ingress.
Root itself is represented by `Root`, never an empty Path. Optional Path fields
omit their zero value. No case folding, Unicode normalization or symlink following.

`HashContent` is SHA-256 over exact bytes, lowercase hex. `FactID` hashes the
length-prefixed fields `codeindex.fact.v1`, domain, then supplied fields. Each
length is an unsigned 64-bit big-endian byte count. IDs are scoped to one index;
root/host identity is carried in response metadata, never hashed into facts.
File IDs use path; definition/reference IDs also include content hash, extraction
version, name/target, kind, decimal start/end byte offsets. Changing byte spans,
content or extractor version changes those IDs. Identical blobs at different
paths remain distinct. ScopeID and ChunkID likewise include path/content/version and byte span. EdgeID
includes endpoints, external target, kind, certainty and provenance with sorted,
deduplicated evidence IDs. Other fact kinds use separate domains and ordered fields;
engines must document their exact field tuples before introducing those facts.
No stat timestamps, job IDs, absolute paths or process order enter fact identity.

Ranges are half-open; byte offset, line and byte-column are all zero based.
CR counts as a byte; LF advances line. UTF-8 characters occupy their byte length.
`RangeFor` derives positions from source; `Range.Validate` checks bounds but cannot
verify line/column correspondence without source. UI adapters convert to their
own coordinate convention. Exposed Inspect/Search excerpts and Git messages/names/
emails use `Text`, a byte slice with the same readable-string/tagged-fallback JSON
shape as Path. Empty or nil Text serializes as `""`; decoding preserves exact bytes
without distinguishing nil from empty. Internal FileInput content and TextChunk
text remain byte slices with standard Go JSON base64 encoding. Adapters use these
shared types directly; they do not implement independent decoding or query logic.

`CanonicalManifest` sorts copied file/ref arrays by raw path/name bytes, rejects
duplicate paths/ref names, normalizes empty arrays and emits compact struct-order
JSON. `ManifestDigest` hashes that output. It includes portable mode, content, source kind,
language, versions, configuration and captured refs/history policy. For symlinks,
Content hashes raw link-target bytes; directories have empty Content. Configuration
must hash a versioned canonical configuration including overrides/exclusions.
The engine owns that configuration schema. RefTarget.Name and HistoryRequest.Ref
use RefName, preserving exact bytes with the same readable/tagged JSON encoding.
RefName accepts HEAD or fully qualified refs/... names under Git ref-name rules,
not revision expressions, abbreviated branches or object IDs. Ref ordering compares
raw bytes. Invalid-UTF8 refs therefore remain distinguishable in manifest digests. Stat/cache and local root binding are
excluded. This helper canonicalizes manifests, not arbitrary fact arrays.
Canonical fact exports sort by ID; edge evidence and lookup matches are sorted
sets. Preserve ordered Git parents and parent-relative changes.

## Owner boundaries and integration

- Scanner owns enumeration, source policy, stat cache and stable content reads.
  Stat stores mode, size, nanosecond mtime/ctime, optional device/inode, validation
  watermark and persistent racy-clean suspicion. Unknown identity does not prove
  equality. Verify reads all eligible content. `Scanner.Scan` streams FileInput;
  its final inventory is authoritative only when Complete is true and error nil.
  Partial traversal never authorizes deletion. A callback error aborts the scan.
- Extraction owns `Extractor`, emitting path-instantiated FileFacts and chunks
  covering all indexed text. Each capability reports independently; zero/empty
  Support must be treated as unknown, never supported. Unsupported packs report
  explicit reasons. Recovered parse facts retain diagnostics. Operational resource
  failures return errors, not successful smaller fact sets. Inputs are immutable
  during the call; outputs own their bytes. Shared parse caches instantiate path
  IDs and resolution context independently.
- Resolution owns scopes, edges, provenance and positive/negative lookup
  dependencies. `Resolver` is a correctness-first batch boundary; implementations
  may use disk-backed internal APIs for larger scopes. Name-only matches are
  candidates, never confirmed call edges. Added definitions invalidate misses and
  ambiguity; conservative full recomputation is acceptable initially.
- Storage owns `Store`, Publication, Snapshot and concrete query implementations.
  Begin compares the expected active revision (empty requires no current index).
  Put stages exact source plus matching FileFacts. Reuse verifies previous content
  and extraction versions; changed stat data alone may still reuse facts.
  Commit accepts a complete manifest and complete current resolution, validates
  every referenced file was staged/reused, removes missing paths and atomically
  replaces current graph/FTS/revision. Only a complete scan may call Commit.
  Any error or cancellation preserves the published state; callers Abort on error.
  GC may remove unreachable data but cannot change current facts or ranking.
- History owns `HistoryProvider.Collect` and `ReadBlob`, using system Git and
  captured exact refs without network fetch. It returns data, never writes SQLite
  or serves cached query pages. Commit identities/messages preserve raw bytes;
  parents retain order. Changes identify parent ordinal; -1 compares a root commit
  to empty tree. Missing/shallow history stays explicit. Empty requested refs
  select HEAD. Storage owns cached `History` queries and history persistence/FTS.
  The authorized core orchestrates Collect then Store.PublishHistory.
- CLI/MCP and Wash own adapters over Operations. HostOpener is injected; no SDK
  dependency enters core. Missing host returns host_unavailable. A missing live
  file yields missing_target; changed bytes yield opened_stale. A historical
  location must not silently open present-day contents as historical evidence.

## Query and error semantics

All request Root strings (including Query, Scan, Status, collection and blob reads)
are absolute local checkout paths, never Root.ID or remote URLs. CLI may default
an omitted root to cwd; all adapters normalize a supplied relative path with
filepath.Abs then filepath.Clean on the index host before calling core. The core
requires the resulting explicit absolute path. Do not resolve symlinks or collapse
worktrees by remote URL/shared .git; Root.ID is the store's opaque local binding.
Host identity is separate and never part of portable fact identity. Empty Query.Revision chooses current. A supplied obsolete
revision yields stale_revision with CurrentRevision; old revisions are not pinned.
A Snapshot holds one read transaction until Close. Calls on that snapshot may not
switch root or revision. In-flight readers complete against that transaction even
while publication occurs. Every answer includes Meta; Status may return Indexed
false and empty Revision before the first publication. Other queries return
not_indexed. Source reads use indexed bytes, never silently changed working files.

Page limit 0 means 50, max 500. Cursor is opaque, bound to root, operation,
normalized filters and revision. Continuations must supply revision; mismatch is
invalid_argument, obsolete revision is stale_revision. Never silently restart or
mix pages. Storage implements stable ordering: search score descending then ID
ascending; other fact lists ID ascending; history deterministic child-before-parent
order with object-ID tie breaks among eligible commits; changes by commit order,
parent ordinal and raw path. Ranking versions belong in manifest versions. Current
and history search use separate FTS corpora. Empty search Corpus means current.
Empty Related direction means outgoing, depth 0 means 1; implementation rejects
negative/excessive depth and reports truncation when budgets limit expansion.
Candidates/unresolved edges are excluded unless IncludeCandidates is true.
Inspect MaxBytes 0 means 16384; negative values are invalid and maximum is 1 MiB.
ContextLines defaults to 0, maximum 1000. For current symbols, Location.Range stays
exact; ExcerptRange may include requested surrounding lines. Byte limits bound the
entire excerpt, trim context before selected bytes, and set Truncated when selected
bytes or requested context were omitted. No adapter independently expands context.
Overview evidence must identify deterministic source facts, not generated claims.

ReadOperations has no implicit enrichment. History Enrich=false reads cached
coverage. Enrich=true is explicit mutation, must be rejected by read-only/reviewer
adapters and Snapshot implementations; an authorized Operations implementation
may collect data through HistoryProvider and publish through Store. Any history publication that changes query
answers also advances the current revision so pagination stays coherent.
Scan blocks to completion and uses context cancellation; job IDs/progress are
operational metadata. Busy means another writer owns the index. Adapters may join
that job without starting a second writer. No operation implicitly scans.

Errors are `*APIError` (discover with errors.As), with stable Code, human Message,
Retryable and optional CurrentRevision. Context cancellation maps to canceled;
resource failure to resource_exhausted; host absence to host_unavailable. Engines
must classify I/O and internal failures without leaking absolute private paths
into portable exports. Errors return no partial successful result. No error may
publish a partial refresh. Enum/limit/ID/path validation belongs at adapter and
engine boundaries; types alone do not enforce it.


## Inventory, exclusions and coverage

Every discovered non-directory path has exactly one disposition in FileRecord and
ManifestFile: indexed (parse attempted, including recovered parse errors), text_only
(text indexed but parsing deliberately disabled), unsupported (text indexed, no
supported parser), binary (metadata only), skipped (configured exclusion, symlink
identity or other explicit metadata-only policy), or error (read/traversal/resource
failure). Reason explains non-indexed outcomes; ExclusionReason is retained for
exclusion-specific detail and must agree with Reason for configured exclusions.
Directories can have metadata records but do not contribute to coverage Files.
Never silently drop unsupported .ex/.exs/.erl or any other detected source language.

Per-language Coverage.Files counts all discovered non-directory entries, including
excluded/binary paths and symlinks, with Language="" for undetected language. Each
path contributes once. Indexed + TextOnly + Unsupported + Binary + Skipped + Errors
must equal Files. Bytes sums known FileRecord.Size for regular files in those
categories (Size=-1 means unknown and contributes zero); symlinks contribute no
bytes. Parsed equals Indexed; ParseErrors is a subset of Parsed. Successful
publication requires Errors=0. Failed scans may report error accounting/diagnostics
but retain the previous current coverage/index. Partial walks cannot claim an
exhaustive denominator. TextOnly is the mutually exclusive deliberate-policy count;
all searchable text files total Indexed + TextOnly + Unsupported.

Capabilities aggregate per-language possibilities across searchable files: supported
only when every such file reports supported; unsupported only when all report
unsupported; partial for mixed/partial/unknown support, with a reason. No searchable
files means unsupported with an explicit reason, not vacuous support. Numeric
Parsed/ParseErrors describe observed execution separately from capability support.

Exclusions are explicit configurable root-relative slash glob patterns, applied to
whole relative paths. `*`, `?`, and bracket classes stay within one component; `**`
may span complete components; a trailing slash targets a directory and descendants.
Absolute patterns and `..` components are invalid. No basename pruning is implicit:
`node_modules/` targets only that root directory, while `**/node_modules/**` is an
explicit broader exclusion. Tracked fixture trees remain eligible unless selected
configuration excludes them. The index's own storage is always excluded explicitly
and recorded in effective configuration. Excluded subtrees still require per-file
inventory accounting; do not skip enumeration and invent an exact file denominator.

## Atomic history ingestion

HistoryCollectRequest is an ingestion request, not a HistoryRequest page. Collect
captures each requested ref's exact object ID before walking and returns a
HistoryBatch with commits, complete ordered parents, all parent-relative changes
for included commits, and coverage. Commit.Message supplies historical FTS text;
there is no adapter-maintained parallel document corpus. TraversalComplete means
the requested walk completed, not that every ancestor is available. Coverage.Complete
requires no missing/shallow boundary; known shallow/missing history may produce a
successful batch with Complete=false and explicit MissingObjects. Cancellation,
I/O or resource-limited traversal returns an error and never a publishable batch.
Pagination and query truncation do not establish ingestion completeness.

Store.PublishHistory(ctx, root, expectedRevision, batch) is the sole publication
boundary. Root must already have a current source index; expectedRevision must
match its current revision. Validate TraversalComplete, ref uniqueness, complete
per-commit records and parent ordinals before modifying state. One writer/one
transaction atomically updates retained history, captured refs/coverage, historical
FTS and the common index revision. Source facts/current FTS remain intact. A stale
revision, malformed/incomplete batch or any failure changes nothing. Identical
logical data keeps the existing revision; changed history changes it. No historical
query can observe partially published commits, changes or ranking corpus.

Mode is required: merge only accepts exactly the existing selected ref names and
object targets (or an empty prior history scope). It unions commits by object ID
and changes by (commit, parent ordinal, raw path), rejecting conflicting immutable
records. It never treats omitted rows as deletions; existing completeness may not
be downgraded for identical scope. Replace supplies the whole retained reachable
set for its captured refs, including available records behind explicit shallow
boundaries; it atomically replaces scope, records, coverage and historical FTS.
Ref moves/rewrites or changed selected roots require replace, so unreachable cached
rows cannot remain query-visible or influence ranking. Previously cached immutable
objects may remain physically until GC, but do not enter the retained corpus.
The collector may reuse cached objects internally; the batch still describes the
complete replacement set. These are correctness-first batch interfaces; bounded
staging may be added without changing these semantics. Source Publication.Commit
must preserve the published history scope/coverage and cannot mutate it through
Manifest.Refs/HistoryPolicy; a mismatching source manifest is rejected.

## Exact historical source through Inspect

InspectRequest selects exactly one current ID or HistoricalSource{Blob, Path,
StartByte}. Blob is a full lowercase 40/64-hex Git object ID, never a ref or revspec.
The store verifies that the blob/path pair is retained as BeforeBlob or AfterBlob
in a visible history Change in the query's read transaction; otherwise not_found.
Thus a deleted path is inspectable with its deletion Change.BeforeBlob and Path,
even though no current file/definition exists. This selects bytes, not an old
symbol graph. CLI/MCP use the same selector without resetting a checkout.

Core invokes HistoryProvider.ReadBlob with the exact object, offset and limits.
The provider verifies object type is blob, returns exact bytes plus full-content
hash/size and derived ExcerptRange coordinates, and never reads a live path instead.
Offset beyond EOF is invalid_argument; EOF itself yields an empty excerpt. Missing
Git objects return not_found and cannot silently substitute current bytes. MaxBytes
and ContextLines share Inspect limits. With no context, historical output starts at
StartByte and reads at most MaxBytes/default bytes. With context, the selected
anchor is the line containing StartByte and its requested surrounding lines; clamp
to EOF, trim context before the anchor, then trim the anchor if necessary. Return
Truncated whenever the requested window exceeds the returned window. Provider
implementations may stream to calculate positions/hash while bounding returned
bytes and memory; MaxBytes does not promise constant Git I/O.

InspectResult.Location carries Path, exact GitObject and full-content hash;
Excerpt/ExcerptRange describe the returned window. Historical inspection does not
emit a current File/Definition/Reference or claim that a live location is accurate.
It neither enriches history nor advances revision. ReadBlob itself is an internal
capability; core performs the retained-history authorization before calling it.
