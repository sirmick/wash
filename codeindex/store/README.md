# SQLite integration

`Open(absoluteDatabasePath, Options)` returns `*Store` implementing `model.Store`.
The default database is `index-v3.sqlite` in the existing per-checkout cache
directory. Earlier formats require a fresh scan. Opening an explicitly selected
obsolete file returns an error and leaves its data alone.

One writer holds a BEGIN IMMEDIATE transaction. Eight separate reader slots
serve pinned snapshots. The engine calls BeginScan, checks the cache against
the stored configuration and versions, and passes a complete manifest to
CommitScan. Unchanged scans update the small status record and any changed stat
metadata. They leave the graph, source, manifest and text index untouched.
A failed scan rolls back the replacements and deletions together. Incremental
vacuum can reclaim free pages without changing query results.

For the built-in resolver, each changed file owns its outbound edges. The
lookup_inputs table maps exact relative JS/TS paths and Go package directories
to users, including missing targets. A package change invalidates importers, a
module-boundary change invalidates Go files, and Rust/Cargo changes reconsider
Rust entry points. The store reads compact target summaries for unchanged files.
The complete resolver and the general Publication.Commit remain available to
other callers. Custom provenance and dependency records round-trip separately.

File records, compressed per-file facts and searchable bytes are separate.
FTS5 reads its external content from a view over byte spans in the same source.
Deletes remove the old FTS rows before changing the bytes. Binary records retain
size and hash, without a copy of the binary. A compact fact index maps public
IDs to stable local integer keys and per-file slots. Inspect loads the selected
file. Graph edges join integer keys, with SQL NULL for absent destinations.
Related uses a visited frontier and both endpoint indexes, then orders by public
edge ID before paging. Export reconstructs lookup records from references, their
witnessed targets and the snapshot's common scope version.

The engine enables Materialize for the built-in overview. Overview and component
inspection read its saved projection. A custom OverviewBuilder instead receives
the full facts and resolution at query time. History reads validate retained blob
witnesses before invoking Options.ReadBlob.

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

Full builds and explicit Facts/Export still load full batches. Related memory
scales with the reached neighborhood before pagination. History is still stored
and decoded as a batch. A provider's complete per-commit change set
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
introduced. Commit lookup uses SQLite JSON
selection of the retained commit and decodes only that commit into Go.

`Export(ctx, Query) (store.Export, error)` is an engine/maintenance helper added
for full-fact QA, not another CLI/MCP operation. It reads Root, Revision, Manifest,
Files (including chunks and stat), persisted Resolution (including lookup
Dependencies) and retained HistoryBatch in ONE Snapshot transaction. It uses the
same root/revision validation, returns not_indexed before first publication, and
closes the snapshot on every path. Cancellation/load failure returns a zero
export. It does not recompute resolution or query live Git/source. The engine's
Export wrapper removes local root/stat fields for logical comparisons.
