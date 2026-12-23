# Standalone engine

`engine.New(engine.Options{Root: absoluteCheckout, Index: absoluteSQLiteFile,
Host: optionalHostOpener})` returns `*Engine`; call `Close` once finished.
`engine.Factory` implements `cli.Factory`. No constructor scans or enriches.
The executable is built from `./cmd/codeindex` in the standalone module.

```sh
export GOMODCACHE=/tmp/codeindex-contract-modcache
export GOCACHE=/tmp/wash-index-research/cache
go build -o /tmp/codeindex ./cmd/codeindex
/tmp/codeindex scan --root /checkout --index /indexes/project.sqlite
/tmp/codeindex search hello --root /checkout --index /indexes/project.sqlite
/tmp/codeindex history --root /checkout --index /indexes/project.sqlite --enrich --max-commits 100
/tmp/codeindex history --root /checkout --index /indexes/project.sqlite --enrich --mode replace
/tmp/codeindex serve --mcp --root /checkout --index /indexes/project.sqlite
```

`serve` (alias `mcp`) uses SDK stdio, reserves stdout for protocol, and defaults
to read-only. `--read-only=false` explicitly enables scan, enrichment and Open.
SIGINT/SIGTERM cancel the context; CLI factory and server release the store.
Ordinary commands use `cli.Run`. Serve has its own standard flag parser and accepts
root/index/read-only/mcp flags after the subcommand.

Root binding preserves the absolute clean lexical path. A root that itself is a
symlink is rejected, matching the scanner; symlinks in its parents are accepted.
Physical root/index ancestors are resolved separately before creating any parent
or database. An index physically inside source is rejected, including a new index
under a symlinked parent. Default placement is
`os.UserCacheDir()/codeindex/<stable physical-root identity>/index-v3.sqlite`.
If that cache lies inside source, construction fails: select an external index.
The ID hashes the physical root in domain `local-root-v1`; Host is the immutable
standalone namespace `local`. Existing stored Root is reused unchanged. Lexical
aliases cannot rebind an existing database. This is local path validation, not a
sandbox against concurrent hostile symlink replacement.

The default Workers=0 selects up to four parallel parsers, limited by
GOMAXPROCS. Explicit values 1 through 4 select the parser count. The scanner
reads sequentially and a single SQLite writer drains prepared files in input
order. Backpressure limits the queue to four tasks per worker and 32 MiB of
pending input, allowing one larger file on its own. Full builds retain changed
facts for linking, so this is not a total memory limit. The scanner registry callback detects filenames
and shebangs. Git's standard ignore rules apply before traversal; tracked files
remain eligible, and separate nested checkouts are not recursively indexed.
Ignored paths are outside coverage counts. Additional explicit exclusions are
copied, sorted and deduplicated before scanning;
language overrides must use valid root-relative paths. The versioned config hash
contains exclusions, overrides, grammar/extractor/resolver/ranking/ignore and
overview versions. Worker count, timestamps and host paths never enter logical
revision. Empty/nil override maps normalize alike.

Only compatible config/version records enter the scanner cache. Stat reuse keeps
old language/disposition; reread unchanged content reuses facts with the new stat.
Metadata-only nil content and eligible reused nil content are distinguished;
empty source is passed to extraction as nonnil empty bytes. Only complete inventories publish. Changed files and their affected importers
are linked before committing the transaction. Every staged attempt defers Abort, using
a noncancelled cleanup context. The private precommit hook exercises rollback after file staging. Source refresh
preserves captured history scope/policy. There are no watchers or saved snapshots.

Scan counters count discovered non-directory paths, content reads (including
binary reads), reused searchable fact sets (whether read or stat-reused), and
paths removed since the previous publication. Read and Reused can overlap.
Metadata-only facts are cheap to stage and are not counted as reused. JobID is
empty for this blocking engine; it does not invent a job service.

Queries take and close their own snapshot, including failures. Historical Inspect
uses store witness validation followed by the exact Git provider; no live fallback.
Explicit enrichment defaults to HEAD initially, then the cached scope; it collects
against BaseRefs and publishes against the observed source revision. Mode defaults
to merge. Rewrites/scope changes require explicit replace. MaxCommits is a collection
bound; Page.Limit only paginates queries. Shallow/missing/bounded coverage is retained
honestly by provider/store. Replacement can recover completeness after a bounded
collection. Source and history queries do not collect or refresh implicitly.

Open first inspects the indexed ID and rejects nodes without Location before any
host call. Without an injected host, files return host_unavailable. The injected
HostOpener owns current-file existence/hash checking and opened/stale/missing
states. Production Wash host attachment is M2 and is not provided here.

Maintenance-only Go helpers `Facts`, `Manifest`, `GC`, and `Export` do not add
CLI/MCP operations. `Export(ctx)` returns deterministic JSON from one store read
transaction, including manifest, complete extracted facts, persisted resolution
and lookup dependencies, and retained history. It clears Root binding and all
FileRecord.Stat fields; portable modes remain in Manifest. It retains revision,
config/versions, exact chunks, ordered Git parents and historical timestamps.
Fact arrays are sorted by ID; manifest uses model canonical ordering; persisted
resolution/history ordering is supplied by store publication. This is the full
logical clean/incremental and before/after-GC oracle. Raw `store.Export(ctx, Query)`
also preserves local binding/stat for operational inspection and rejects stale
revision/wrong root. `Facts` and `Manifest` individually are convenience helpers;
use Export for consistency across all datasets.

Validation is in engine_test.go and cmd/codeindex/main_test.go. Native tests are
Linux amd64. ARM64 and RISC-V64 cross-builds do not establish native execution.
Corpus-wide performance and independent functional review remain separate gates.

M2 Open now accepts the shared explicit directory selector (`.` for root), using
a scoped snapshot/revision and delegating live existence/type checks to HostOpener.
Regular ID Open carries inventory-derived IndexedText; no filename guessing.
After Scan/History publication succeeds, completion uses a bounded noncancelled
context, so late caller cancellation cannot describe a committed publication as
canceled. Internal before/after hooks have deterministic engine regression tests;
no production hook environment variables or index format changes were added.

## Optional Universal Ctags

A scan looks on PATH for ctags-universal, uctags or ctags with the Universal
Ctags interactive JSON interface. A missing or incompatible executable leaves
Tree-sitter in charge. Scan configuration includes the tool version and its
language list, so changing availability or version triggers a full rebuild
on the next scan. Status and search never launch Ctags.

One interactive process receives the scanner's bytes under synthetic filenames,
with option files disabled. Eligible parsers are C, C++, Rust, Python, Sh for
Bash, Java, Scala, Verilog and SystemVerilog, subject to the tool's language
list. The .v detector looks for module declarations and endmodule to distinguish
Verilog from V. Use a per-file language override for ambiguous inputs.

Only additional definitions are merged. Existing syntax definitions win for the
same name and line. Ctags locations use a matching identifier on the reported
line. They do not establish scopes or calls. Search and inspect mark added
definitions with extractor=ctags. Health and language coverage report their
counts in ctags_symbols. If the stream fails, the transaction rolls back and
the scan retries once without Ctags, reporting ctags_failed on success.
