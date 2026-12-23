# SQLite integration

`Open(absoluteDatabasePath, Options)` returns `*Store` implementing `model.Store`.
Storage must be outside the checkout. Use `Close` at shutdown. `Options.ReadBlob`
has the exact `model.HistoryProvider.ReadBlob` signature; the snapshot verifies a
retained change witness before invoking it. `Options.OverviewBuilder` is a pure
callback taking all current `[]model.FileFacts` and `model.ResolutionResult` and
returning `(model.OverviewResult, error)`. Its exact signature is
`func([]model.FileFacts, model.ResolutionResult) (model.OverviewResult, error)`.
Wrap the pure builder with `return overview.Build(files), nil`. Store combines
and deduplicates deterministic diagnostics with persisted diagnostics, supplies
snapshot metadata, and propagates operational errors without partial results.
A nil builder returns empty overview lists.

Engine-only helpers on the concrete store are `Files(ctx, query)`,
`Facts(ctx, query)`, `Manifest(ctx, query)`, and `GC(ctx)`. Facts includes chunks,
not raw source bytes; `Publication.Reuse` carries stored source forward and
Commit validates extraction versions against the supplied manifest. Preserve the
existing manifest's Refs and HistoryPolicy on source refresh. Initial source
publication uses empty refs/policy. Complete resolution replaces all old edges,
so the engine must rerun its resolver after any definition changes, including
new definitions that invalidate negative lookups.

`scan.New(scan.Options{Previous, Versions, DetectLanguage})` implements Scanner.
Use persisted `Store.Files` as Previous only when configuration and extraction
versions permit reuse; otherwise omit Previous or set Verify. A nil input Content
for an eligible regular file means stat reuse. Empty read files carry non-nil
empty Content. Metadata-only inputs also have nil Content, so check disposition
before deciding to Reuse. Apply extractor output FileRecord dispositions to the
manifest. Scanner inventory describes acquisition; extractor output describes
parse/text support. Always Abort on an error. Only call Commit after Complete
inventory with no error. `.git` is administrative metadata, outside inventory;
other exclusions are explicit and do not prune enumeration.

Staging resides in SQLite TEMP tables configured for disk storage. WAL supports
readers during publication. Current and historical FTS corpora are separate.
Physical GC uses incremental vacuum; there are no retained source generations.
Eight reader connections and a separate single writer connection bound connection
use. A ninth concurrent snapshot waits for a reader slot under its context; callers
should provide deadlines. Occupied reader slots cannot starve the writer.
Snapshot and Status read only summary metadata (root/revision/coverage/diagnostics),
not manifest, resolution or history payloads. Those payloads are loaded only for
operations needing them. Current Inspect looks up its file/definition/reference/
chunk ID directly and loads only that file's source. Schema migration rebuilds
search and fact lookup transactionally, validates legacy data, and advances the
revision because the query projection changed. Invalid legacy data requires a
fresh index. Existing Root.ID, Host and AbsolutePath cannot be rebound by Begin.

Search.Text is centrally interpreted as whitespace-separated literal terms, ANDed
together. Every term is escaped as one FTS phrase; user text is never raw FTS
syntax. Examples `fmt::runtime`, `foo.bar`, `some/path.go`, `hyphenated-name` and
embedded double quotes need no adapter escaping. FTS Unicode tokenization still
governs matching: quoting does not mean byte-exact punctuation matching. Source
path and definition-name text enter indexed columns alongside complete source
chunks. Raw path bytes stay in a separate unindexed column for identity, filters
and citations. Source and history search use the same literal term interpretation.

Publication validates supported file kinds/source kinds/dispositions, metadata
combinations, exact sizes/hashes, canonical and unique source-fact IDs, derived
coordinates, and complete contiguous chunk coverage for searchable nonempty files.
Metadata records cannot contribute text/facts. Error-bearing file facts,
resolution diagnostics or computed coverage reject publication. Ranges are checked
in one source pass for all fact boundaries. Scanner reads in 64 KiB chunks and
checks cancellation between reads, after callbacks and before Complete. A blocked
OS filesystem read itself is not forcibly interrupted.

Known limits: correctness-first Commit, Overview and Facts load the current fact
set into memory; source acquisition and targeted Inspect hold one file's bytes.
Related loads the resolution payload; history queries/inspection load the history
batch. Begin also loads writer payloads. Summary allocation scales with coverage
and diagnostics, not edges or history. History batches remain in memory. No large
corpus resource results are claimed. A provider's complete per-commit change set
cannot be independently reconstructed from the model batch (an omitted change
and an actual empty diff have no separate witness); the store validates records,
ordinals, duplicates and repeated immutable change sets, trusting the provider's
TraversalComplete assertion for new commits. Shallow/bounded flags remain
conservatively incomplete on merge. MissingObjects unions provider evidence with
missing ancestry, retaining unresolved prior merge evidence. A validated incoming
commit can discharge its own missing-object entry; a change mentioning a blob
cannot establish blob availability. The batch model has no separate positive blob
availability witness, so unresolved blob evidence persists on merge until an
explicit authoritative replacement. Source errors retain error dispositions for failures after stat and abort the
walk; the partial inventory is never an exhaustive denominator. Stable-read race fault injection and
process-kill recovery have not been tested. No native ARM64/RISC-V64 execution is
claimed. Independent package review and integrated corpus QA remain required.

Inspect is composable with source Search, Overview and History results. Chunk IDs
returned by source Search yield the exact chunk Location.Range plus its File and
bounded indexed excerpt. Every Overview Component.ID is inspectable, including
components after the first page; the same pure builder supplies its fields and
diagnostics. History commit ObjectID and history Search ID select the retained
Commit metadata. Components and commits have no invented file location:
InspectResult.Location is now `*model.Location` with `omitempty`; their optional
Component/Commit fields carry the selected node. Current source and historical
blob results continue to supply Location. Commit inspection does not enrich
history or substitute a current file; replaced/unretained commit IDs return
not_found. Component Files/Evidence IDs lead to separate source inspections.

Open adapters must reject a nil InspectResult.Location before invoking HostOpener,
then pass the dereferenced real Location. Components and commits are inspectable
nodes, not implicit file-open requests. No new operation or host capability was
introduced. Component inspection rebuilds the full pure overview and therefore
retains its current all-facts memory limitation; commit lookup uses SQLite JSON
selection of the retained commit and decodes only that commit into Go.

`Export(ctx, Query) (store.Export, error)` is an engine/maintenance helper added
for full-fact QA, not another CLI/MCP operation. It reads Root, Revision, Manifest,
Files (including chunks and stat), persisted Resolution (including lookup
Dependencies) and retained HistoryBatch in ONE Snapshot transaction. It uses the
same root/revision validation, returns not_indexed before first publication, and
closes the snapshot on every path. Cancellation/load failure returns a zero
export. It does not recompute resolution or query live Git/source. The engine's
Export wrapper removes local root/stat fields for logical comparisons.
