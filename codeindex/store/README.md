# SQLite integration

`Open(absoluteDatabasePath, Options)` returns `*Store` implementing `model.Store`.
Storage must be outside the checkout. Use `Close` at shutdown. `Options.ReadBlob`
has the exact `model.HistoryProvider.ReadBlob` signature; the snapshot verifies a
retained change witness before invoking it. `Options.OverviewBuilder` is a pure
callback taking all current `[]model.FileFacts` and `model.ResolutionResult` and
returning components and entry points. A nil builder returns empty overview lists.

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

Known limits: correctness-first Commit, Inspect, Overview and Facts load the
current fact set into memory; bounded source processing still holds one file's
bytes in memory. History batches and retained state are also in memory. No large
corpus resource results are claimed. A provider's complete per-commit change set
cannot be independently reconstructed from the model batch (an omitted change
and an actual empty diff have no separate witness); the store validates records,
ordinals, duplicates and repeated immutable change sets, trusting the provider's
TraversalComplete assertion for new commits. Shallow/bounded flags remain
conservatively incomplete on merge. Source errors retain error dispositions for failures after stat and abort the
walk; the partial inventory is never an exhaustive denominator. Stable-read race fault injection and
process-kill recovery have not been tested. No native ARM64/RISC-V64 execution is
claimed. Independent package review and integrated corpus QA remain required.
