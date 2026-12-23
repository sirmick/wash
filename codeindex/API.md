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
omit their zero value. No case folding or Unicode normalization. Request root
binding uses the cleaned lexical absolute path without symlink resolution. The
opaque local Root.ID and default cache directory retain the accepted M1 physical
root derivation (`local-root-v1`); stored roots are reused unchanged, and lexical
aliases cannot rebind an existing database. A symlink root itself is rejected.

M2 transport foundation adds `OpenRequest.directory *Path`, exclusively with ID.
Only this selector and `Location.path` with `kind="directory"` permit literal `.`
as the explicit root directory. Ordinary fact/history Path rules are unchanged.
CLI `open --directory .` preserves this sentinel; tagged bytes use `--request`.
`Location.kind` is optional (`regular` by default, or `directory`).
`Location.indexed_text` is engine inventory evidence for native Edit fallback,
never caller-supplied authority. Engine directory selection now verifies a current snapshot/revision and passes
a directory Location to HostOpener. Live existence/type and native navigation
remain host checks. Regular ID Open populates indexed_text from the indexed file
disposition. An absent host still returns host_unavailable.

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
  Put validates exact input and stages searchable bytes plus matching FileFacts.
  Binary content is validated then discarded. Reuse checks the previous record,
  content identity and extraction versions. Stat changes alone can reuse facts.
  The built-in CommitScan path updates affected edges and overview entries and
  skips projection writes for an unchanged inventory. The format is version 3.
  A fresh scan is required for old indexes. The application and CLI agree on
  the default name `index-v3.sqlite`.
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
and history search use separate FTS corpora. Empty search Corpus means current. Search.Text is simple whitespace-separated
literal terms: quote/escape each term centrally for FTS5 and combine with AND.
It is not raw FTS query syntax. For example fmt::runtime, foo.bar and
hyphenated-name must not be parsed as column/operator expressions. Matching still
uses the documented FTS tokenizer rather than byte-exact punctuation equality.
Search includes source text and searchable path/name text while preserving raw
path identity separately. CLI/MCP/UI must not implement different escaping or
ranking rules. Every returned inspectable hit ID must work with Inspect in the
same root/revision; source chunk IDs retain their exact range and file context.

### Source exploration

With no `mode`, Search retains the chunk and history behavior above. For
current source, `mode` can be `files`, `symbols`, `text`, or `all`. Files
and Symbols allow empty text for browsing. They match literal path and name
substrings using SQLite's ASCII case folding. Symbols also accepts exact
Go package and receiver qualifications such as `inference.Background.Generate`.
The optional `symbol_kind` is specific to Symbols. All modes accept
`language` and `path_prefix`. Text limits FTS to file contents. All combines
path, declaration and FTS matches, suppressing chunk results for paths
already matched. Exact paths and exact simple names rank first, then other
paths, other declarations and ranked chunks. Ties use path, slot and ID.
File hits carry up to eight declaration shortcuts. Symbol hits have a
definition ID, a one-based display line and the indexed declaration header.

Overview includes a `project` summary with a root README selector, detected
symbol kinds and line counts by language across searchable text. Each
nonempty final line counts even without a trailing newline. A line with
code and a trailing comment counts as code. Code and comment counts use
line-based estimates for recognized languages. Nonblank lines from other
formats contribute to the total only. Generated, test and vendored file
counts use path or header hints and can overlap.

Inspect with `navigation: true` returns up to 512 declaration and call links
within the current source excerpt, with absolute half-open UTF-8 byte spans.
Targets come from definitions or edges witnessed by the specific call.
A candidate is inferred. Several matches require a choice. A missing target
supports a search by name. Each link carries at most 16 targets and marks
`partial` if more exist. Historical excerpts have no current-source links.

Related includes a compact `nodes` array for the requested ID and indexed
endpoints on the current page. Labels, paths, kinds and optional Go package
names come from the same snapshot as the edges. IDs remain authoritative.
External and unresolved targets have no invented file IDs. Inspect each
edge's provenance evidence ID to see the exact source range.

Empty Related direction means outgoing, depth 0 means 1; the shared
model.MaxRelatedDepth is 32. Core and adapters reject negative or greater depths
and report truncation when budgets limit expansion.
Candidates/unresolved edges are excluded unless IncludeCandidates is true.
Inspect MaxBytes 0 means 16384; negative values are invalid and maximum is 1 MiB.
ContextLines defaults to 0, maximum 1000. For current symbols, Location.Range stays
exact; ExcerptRange may include requested surrounding lines. Byte limits bound the
entire excerpt, trim context before selected bytes, and set Truncated when selected
bytes or requested context were omitted. No adapter independently expands context.
Overview evidence must identify deterministic source facts, not generated claims.

HistoryRequest.Mode and MaxCommits apply only to Enrich=true. Empty Mode defaults
to merge; replace must be explicit for ref rewrites or a changed selected scope.
MaxCommits=0 means unlimited collection subject to operational resource limits;
positive values bound collection and preserve explicit incomplete coverage.
Negative bounds, unknown modes, or nonzero/nonempty ingestion controls with
Enrich=false are invalid_argument. PageRequest.Limit controls returned results
only and never determines ingestion or retention. CLI and MCP advertise these
same fields; read-only mode still rejects enrichment.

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

Scans honor Git's standard ignore rules by default: nested `.gitignore`,
repository-local excludes and the user's Git excludes. Tracked files remain
eligible even when a matching ignore rule exists. Non-repository folders apply
`.gitignore` using temporary Git metadata outside the source. Separate nested
repositories/worktrees are boundaries and should be selected as their own roots.
Ignored paths are outside the inventory denominator and ignored subtrees are not
read or counted as scanned files. Ignore-rule changes take effect on every scan.

Additional exclusions are explicit configurable root-relative slash glob patterns, applied to
whole relative paths. `*`, `?`, and bracket classes stay within one component; `**`
may span complete components; a trailing slash targets a directory and descendants.
Absolute patterns and `..` components are invalid. No basename pruning is implicit:
`node_modules/` targets only that root directory, while `**/node_modules/**` is an
explicit broader exclusion. Tracked fixture trees remain eligible unless selected
configuration excludes them. The index's own storage is always excluded explicitly
and recorded in effective configuration. Explicitly excluded eligible subtrees require per-file
inventory accounting; do not skip enumeration and invent an exact file denominator.

## Atomic history ingestion

HistoryCollectRequest is an ingestion request, not a HistoryRequest page. Collect
uses BaseRefs to stop at previously stored tips during delta collection,
captures each requested ref's exact new object ID before walking and returns a
HistoryBatch with commits, complete ordered parents, all parent-relative changes
for included commits, and coverage. Commit.Message supplies historical FTS text;
there is no adapter-maintained parallel document corpus. TraversalComplete means
the requested walk completed, not that every ancestor is available. Coverage.Complete
requires no missing/shallow/bounded boundary. MaxCommits=0 means unlimited; a
positive limit deliberately bounds collection, a negative limit is invalid.
Reaching that declared bound may return TraversalComplete=true, Bounded=true and
Complete=false. Known shallow/missing history likewise returns Complete=false and
explicit MissingObjects. Stopping at a BaseRefs boundary cannot by itself prove
ancestry completeness; the store combines validated cached ancestry. Cancellation,
I/O or unplanned resource failure returns an error, never a publishable batch.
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

Policy names the versioned retention strategy (empty means reachable-v1); it is
recorded with retained history. MaxCommits is a per-collection budget, not a hidden
retention policy or time cutoff. Mode is required. For merge, BaseRefs must exactly
match the current stored ref targets (empty only for initial history); selected
ref names and normalized Policy must be unchanged. A target may remain unchanged
or advance by verified fast-forward. For each moved target, the store must prove
the old tip is an ancestor of the new tip using exact immutable parent edges in
validated batch records plus cached records. It must not trust a provider boolean,
commit timestamp or ref spelling. Unknown ancestry or non-fast-forward yields
invalid_argument with an explicit replacement-required message; stale expected
revision still yields stale_revision. With no prior history, initial merge establishes
the captured scope without BaseRefs.

Merge unions commits by object ID and changes by (commit, parent ordinal, raw
path), rejecting conflicting immutable records and incomplete per-commit change
sets. It never interprets omitted rows as deletion. A collector can send only new
commits/changes back to BaseRefs, so a fast-forward does not require retransmitting
all old commits. Store computes retained coverage from the union: preserve missing,
shallow or bounded incompleteness unless validated parent closure proves it has
been filled. Never infer Complete from TraversalComplete or a successful merge.
Complete is true only when all selected roots and their ancestors/changes are
accounted for; collecting a bounded delta does not alone establish this.

Changed policy, added/removed ref names or a ref rewrite requires replace. Replace
supplies the whole retained set for the newly declared scope, including available
records within declared bounds/shallow boundaries; it atomically replaces scope,
records, coverage and historical FTS. Complete=false explicitly exposes any bound.
Unreachable cached rows cannot remain query-visible or influence ranking. Cached
immutable objects may remain physically until GC but do not enter the retained
corpus. The collector may reuse objects internally; a replacement batch still
describes its entire retained set. These are correctness-first batch interfaces;
bounded disk staging may be added without changing their publication semantics.
Source Publication.Commit must preserve the published history scope/coverage and cannot mutate it through
Manifest.Refs/HistoryPolicy; a mismatching source manifest is rejected.

## Exact historical source through Inspect

InspectRequest selects exactly one current ID or HistoricalSource{Commit,
ParentOrdinal, Side, Blob, Path, StartByte}. Commit and Blob are full lowercase
40/64-hex Git object IDs, never refs/revspecs. Side is before or after; ParentOrdinal
is the zero-based parent number, or -1 for a root commit. The store verifies the
exact (commit, parent ordinal, path) Change belongs to retained history in this root
and that Blob equals its selected BeforeBlob/AfterBlob; otherwise not_found. Empty
before/after sides (such as before an add) have no source and return not_found.
Thus a deleted path is inspectable with its deletion Change.BeforeBlob and Path,
with that change's commit, parent ordinal and side=before, even though no current
file/definition exists. This selects bytes, not an old symbol graph. CLI/MCP use the same selector without resetting a checkout.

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

InspectResult.Historical repeats the verified commit, parent ordinal, side, blob,
path and requested offset for exact citations. InspectResult.Location carries
Path, exact GitObject and full-content hash; Excerpt/ExcerptRange describe the returned window. Historical inspection does not
emit a current File/Definition/Reference or claim that a live location is accurate.
It neither enriches history nor advances revision. ReadBlob itself is an internal
capability; core performs the retained-history authorization before calling it.

## Composable inspection

Inspect accepts current file, definition, reference and text-chunk IDs, Overview
component IDs, and retained Git commit object IDs returned by History or history
Search. A source search hit's chunk ID retains its exact chunk Location.Range and
file context. Components are available beyond the first Overview page; inspection
uses the same deterministic overview builder and preserves its diagnostics.

InspectResult has optional Component and Commit fields. Location is now optional
(`*Location`, omitted from JSON when nil). Components and commits have no actual
file location, so their inspection returns the selected node and snapshot metadata
without inventing a path. Their Files/Evidence IDs or parent/change records enable
further explicit navigation. Current source and HistoricalSource inspections
continue to return a real Location and preserve existing excerpt/range semantics.
A commit inspection reads retained metadata only; it does not enrich history or
select a historical source blob implicitly. Root/revision checks apply to every
node kind, and removed history commits are not visible in newer snapshots.

Open rejects non-file nodes with invalid_argument when inspection has no Location;
it must not invoke HostOpener or fabricate a file path. Adapters forward these
shared results and errors without implementing a separate node lookup operation.
