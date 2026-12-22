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
The engine owns that configuration schema. Stat/cache and local root binding are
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
- History owns `HistoryProvider`, using system Git and captured exact refs without
  network fetch. Commit identities/messages preserve raw bytes; parents retain
  order. Changes identify parent ordinal; -1 compares a root commit to empty tree.
  Missing/shallow history stays explicit. History request Ref defaults to HEAD.
- CLI/MCP and Wash own adapters over Operations. HostOpener is injected; no SDK
  dependency enters core. Missing host returns host_unavailable. A missing live
  file yields missing_target; changed bytes yield opened_stale. A historical
  location must not silently open present-day contents as historical evidence.

## Query and error semantics

All queries select an explicit local root; remote URLs/shared .git directories do
not identify a checkout. Empty Query.Revision chooses current. A supplied obsolete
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
Overview evidence must identify deterministic source facts, not generated claims.

ReadOperations has no implicit enrichment. History Enrich=false reads cached
coverage. Enrich=true is explicit mutation, must be rejected by read-only/reviewer
adapters and Snapshot implementations; an authorized Operations implementation
may dispatch it to HistoryProvider. Any history publication that changes query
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
