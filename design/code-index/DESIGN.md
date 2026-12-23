# Standalone source and history index

Status: M1 and M2 are implemented and accepted. All eight pinned repositories have independently validated indexes ([M1 acceptance](qa/integration/M1_ACCEPTANCE.md)); the Wash Source graph app, native navigation and agent integration pass final integrated QA ([M2 acceptance](qa/wash-integration/M2_ACCEPTANCE.md)). MIPS remains out of scope. Targets are Linux amd64, ARM64 and RISC-V64; native execution has been verified only on amd64.

**Adopted design:** a standalone Go executable with a reusable core, SQLite/FTS5, gotreesitter and versioned extraction packs. Wash supplies a manager frontend and connects agents through MCP. The core owns graph publication, invalidation and garbage collection. The experiment descriptions and early command sketches below retain their historical context; [the implemented API](../../codeindex/API.md) and package documentation describe current request fields and behavior.

The priority is straightforward embedded-Linux builds and deployment: no JVM, Node runtime, database server, cloud account or LLM is required. Index storage grows with indexed content and selected history. The standalone module can use a pinned Go 1.26 toolchain while Wash's core remains on its existing toolchain and cgo-free build.

## Product decisions confirmed after discussion

- Index on the machine holding the source. Embedded deployment guides dependency and build choices; it is not a rigid RAM ceiling. Use resources sensibly for the codebase and avoid pathological scaling.
- Assume the system Git executable is available. Do not add a bundled Git implementation for the first release.
- HEAD is the default history root. Load/enrich history on demand, reuse it, and accumulate newly encountered history across incremental refreshes rather than eagerly constructing every historical symbol graph.
- Keep one current index per checkout; do not retain or expose old working-tree snapshots. To investigate older code, use a separate Git checkout/worktree at that revision and build a fresh index.
- Refresh only on request using Git-style freshness checks. A persistent watcher is not part of the first release.
- Optional inference produces a short architecture explanation and starting points for further investigation, stored separately from deterministic facts.
- A dedicated **Source graph** Wash app browses the KG and provides search. Its operations closely match CLI and MCP operations.
- The interactive mock's overall layout is accepted. Keep it simple: the app presents the same operations and results as CLI/MCP. See [the mock](mockups/source-graph.html) and [its operation map](mockups/README.md).

### Accepted interface constraint

The shared operations are overview, inspect, search, related, history, status, scan, open and the deferred explain operation. Open supports the owner’s explicit requirement for native Wash file navigation, available to agents as well as people. Define their typed requests, results, errors, pagination and current-index revision semantics once. CLI, MCP and the Wash backend are adapters over those operations, not independent query implementations. Equivalent requests must return equivalent facts regardless of interface.

The frontend owns presentation, selection and graph layout. Every meaningful action must have a clean MCP operation and matching CLI behavior; a human-only feature is not a reason to expand the product. Source excerpts come from Inspect; native application navigation comes from the shared Open operation. It does not invent graph relationships, apply a separate ranking algorithm or silently refresh/enrich the index. Keep context assembly internal to Explain and existing retrieval operations initially; add another public operation only when a concrete workflow requires it. Maintenance such as reachability collection is engine behavior, not another first-release screen.

## Evidence and resulting choices

The [experiment report](experiments/README.md) and [machine-readable results](experiments/results/) record scope and limitations. These are targeted experiments, not production certification.

| Experiment | Finding | Design consequence |
|---|---|---|
| 16 simple language fixtures, plus malformed, Unicode and shadowing examples | Canopy's basic FactAll API captured all expected definitions and calls for 8/16 languages. Parsing succeeded in the other eight without those captures. | Parser support, definition extraction, call extraction and semantic resolution are separate capabilities. Empty results never imply support. |
| gotreesitter resolved tag queries | All required definitions captured in 16/16; required call captures in 9/16 | Use tag queries as the broad definition baseline. Add explicit call/import packs instead of promising uniform semantic support. |
| Cymbal extraction | Required calls captured in 16/16; required definitions in 15/16, missing a C++ class | Useful reference and possible source of adapted extraction logic. It is not a complete correctness oracle. |
| 220 Wash files, 2,897,937 bytes | All three pipelines finished on this host. Native and Go parser error flags agreed on all 220 files, including 19 files with error nodes. | Preserve parser diagnostics; an error node is not automatically a parser defect. More languages/grammar revisions still need validation. |
| Input order, 1 vs 4 workers, relocated fixtures | Canonicalized output matched within each pipeline | Enforce root-relative identity and deterministic sorting at the engine boundary. |
| 10,000 generated Go functions | All three pipelines extracted all 10,000 | Basic larger-input behavior works; this is not a whole-repository memory bound. |
| SQLite/generation/Git model | 117 assertions passed, including 100 edit/rebuild comparisons, pre-commit process exit, reader snapshots, GC, physical vacuum, merge parents and newline filenames | Atomic publication and collection are viable. The experimental retained-generation/pin model exceeds the now-approved scope and will not be carried into production; delta writes and resolvers still require their own tests. |
| FTS historical-row experiment | Filtering old documents from results still changed BM25 scores | Separate current and historical FTS corpora. GC of unreachable facts must not change ranking. |
| Cgo-free SQLite and parser builds | amd64 execution and ARM64/RISC-V64 cross-builds succeeded for the tested components | Go-only is the default. Native hardware execution remains a release gate. |

These sample captures are neither comprehensive precision/recall measurements nor cross-language semantic equivalence. Canopy and Cymbal count different kinds of facts; total extracted counts are not quality rankings. Their tested APIs also return different position representations: Canopy/tag captures use byte ranges, Cymbal primarily uses line/column data. Our adapter must normalize and validate positions.

## Product boundary and dependencies

The core owns scanning, parsing, storage, resolution, queries and history. It has no Wash SDK dependency. The executable exposes CLI/JSON and stdio MCP. A small Wash backend owns indexing jobs and translates progress/state into app messages. The browser frontend has no filesystem or database authority.

Provisional command name `codeindex`:

```text
codeindex scan [folder]                    # defaults to current folder
codeindex scan [folder] --verify            # content verification beyond stat cache
codeindex status [folder] --json
codeindex overview --root FOLDER --json
codeindex search QUERY --root FOLDER --json
codeindex inspect ID --root FOLDER --json
codeindex open ID --root FOLDER
codeindex related ID --direction callers --depth 2
codeindex history --root FOLDER --ref HEAD
codeindex explain --root FOLDER --scope repository
codeindex serve --mcp --root FOLDER
```

Use [gotreesitter](https://github.com/odvcencio/gotreesitter) for parsing and its tag-query registry for initial definitions. Place a small adapter around it. Reuse selected [Canopy facts](https://github.com/odvcencio/canopy/tree/main/pkg/facts) for supported calls/imports only after tests establish behavior. Do not take Canopy's CLI, storage or vector subsystem. Inspect and adapt [Cymbal](https://github.com/1broseidon/cymbal) extraction rules where they add coverage, preserving required license notices; do not make a second parser runtime mandatory just for broader calls.

Use SQLite/FTS5 through a pinned compatible cgo-free driver. The experiment used modernc.org/sqlite v1.46.1; this is an evidence pin, not an instruction to ignore later fixes. Dependency upgrades run the same compatibility/target tests. No filesystem watcher dependency is needed for the first release. Evaluate the official Go MCP SDK for protocol handling. Filename/shebang detection comes from the parser registry first; go-enry is optional if ambiguity handling warrants it.

Git history initially uses the installed Git executable with batch object access. Source indexing and source queries work without Git. This is a deliberate exception to a literal one-binary-with-no-other-tools promise. There is no network fetch during history ingestion. A bundled Git reader can be added later behind the same interface if required.

## Deterministic contract

For the same captured source/history manifest, configuration and implementation versions, clean and incremental builds produce the same logical graph, canonical export and ordered query answers. SQLite page layout, local scan times, cache state and job IDs are outside that contract.

The manifest includes relative file identities, exact content hashes, source kind (working-tree bytes or Git blobs), captured ref targets, history policy, language overrides, exclusions, grammar/extractor/resolver versions and query-ranking version. Absolute checkout paths and wall-clock scan times do not enter fact identity. Git timestamps and author fields are original historical data and remain unchanged.

Canonicalization defines sorted fields/rows, deterministic tie-breaks and a lossless escaped representation for path bytes. No random IDs, locale-dependent sorting, implicit filesystem order or worker completion order enter exported facts. Preserve Git parent order. Do not apply user-global mailmap, textconv or external diff configuration implicitly. Record any supported transformation explicitly.

No LLM creates authoritative facts. A deterministic heuristic may still be wrong; store how every inferred edge was derived. Reproducibility and semantic certainty are separate properties.

Timing/resource failures must not silently produce a successful smaller graph. A resource-aborted build retains the prior complete generation. Stable configured exclusions or unsupported languages may produce text-only coverage with explicit reasons. Malformed code may yield deterministic recovered facts plus parse-error status. Timeouts and process-memory pressure are operational failures, not new semantic evidence.

## Scanning and freshness

Adopt Git-style cached stat checks rather than hashing every file on every ordinary scan. Track type/mode, size, mtime, ctime and applicable file identity fields. Preserve a validation watermark and per-entry racy-clean state; do not use the database file's mtime. Metadata mismatches and racy-clean state trigger content reads during an explicit refresh. Equal content hashes reuse parsed facts even if metadata changed.

Entries in the timestamp-resolution race window require content verification. Unrelated later index updates must not clear that suspicion. Stat-before/read/stat-after checks detect a changing file; retry boundedly, otherwise leave the candidate generation unpublished. The explicit verify command hashes all eligible content. Metadata heuristics cannot guarantee detection of arbitrary externally forged or unreliable metadata; the content verification path is the reconciliation mechanism.

Every scan discovers new/deleted paths. Only a completely enumerated subtree authorizes deletion of missing entries. Permission errors and interrupted traversal are not evidence of deletion. Each explicit refresh reconciles the selected root; a future watcher, if added, would only provide hints. Ignore rules are versioned inputs. Exclude the index itself, binary files and configured generated/dependency trees. Decide symlink behavior explicitly; initially index the link identity and do not follow it outside the root.

## Parse and extraction model

1. Detect language from filename/shebang and configured overrides. Ambiguous extensions such as `.h` can require an override; do not claim Tree-sitter discovers the language.
2. Read eligible source once, hash it and form text chunks covering the entire source, including text outside symbols.
3. Parse with the selected grammar and collect diagnostics.
4. Execute versioned definition/reference/import packs.
5. Resolve references using file/module/scope context.

Each language reports `text`, `parse`, `definitions`, `calls`, `imports`, and `resolution` capabilities independently. The initial validated call-pack candidates are Go, JS, TS/TSX, Python, Java, Rust, C/C++ and Kotlin; fixture success alone does not make these production-certified. Other languages can begin with definitions and text while packs are added.

Facts retain exact UTF-8 byte spans and derived line/column positions. A reference site includes its containing definition/scope, written target and receiver/import context. Distinguish containment, import, reference and call edges. Unknown external modules remain explicit external targets. Candidate edges are not returned as confirmed callers by default.

Do not resolve a call to a global definition merely because names match. The `shadow.py` fixture deliberately calls a parameter with the same name as a global function: both extractors identify the call text, but this does not establish a global call edge. Dynamic dispatch, reflection and build-specific imports remain unresolved without additional evidence. Future SCIP ingestion can enrich the graph without changing the syntax-fact schema.

## Current index, publication and invalidation

Use local SQLite with WAL, a bounded connection pool and one writer per index. Parsing uses a bounded worker pool; extracted batches are staged on disk rather than keeping the repository's entire syntax forest in memory. Release trees promptly. A filesystem lock covers CLI/MCP/Wash refresh writers; a competing request joins or reports the existing job rather than launching duplicate writers.

Logical tables:

| Table family | Purpose |
|---|---|
| roots, file_stat_cache | Local root/worktree binding and operational freshness metadata |
| contents, parse_fact_sets | Content-addressed source and context-free syntax extraction |
| file_instances, definitions, reference_sites | Facts instantiated at a particular path and source revision |
| targets, entrypoints, registrations | Build products, conditional startup paths and registration relationships for the deterministic overview |
| scopes, scope_versions, resolution_dependencies | Positive and negative lookup dependencies |
| resolved_edges | Versioned results with provenance and candidate/confirmed state |
| active_manifest, active_files, index_revision | One published state and a revision token identifying it; no historical working-tree snapshot store |
| commits, commit_parents, ref_snapshots, changes | Git history with ordered parents and parent-relative changes |
| current_text_fts, history_text_fts | Separate ranking corpora |
| build_staging, jobs | Unpublished refresh work and recoverable operational state |

Identical content may share parsing templates, but identical blobs at different paths do not share contextual symbol identity or resolved edges. Module/path-dependent resolution includes that context in its cache key.

A build stages changed fact sets and recomputes affected resolution. Publication replaces the active manifest, current edges and current FTS projection in one transaction. Readers use one SQLite read transaction for the entire answer, so graph and text remain consistent during a refresh. SQLite protects those in-flight readers; we do not implement a persistent reader-pin or snapshot-retention subsystem. Each answer carries an index revision token. A later pagination request with an obsolete token must restart rather than pinning or silently mixing old and new states. Aborted refresh work leaves the current published index unchanged.

Definition changes invalidate dependent references in unchanged files. Added definitions can resolve previously unresolved names or introduce ambiguity. Track unsuccessful lookups and scope/name generations as well as existing edges. V1 may conservatively recompute an affected module/package; optimization must preserve clean-build equivalence. Wider or uncertain scope changes fall back to broader resolution, never to reusing questionable edges.

The experiment's resolver is intentionally much smaller than this proposal: it matches only unique global names and recomputes resolution during publication. Its successful tests validate storage/publication ideas, not production incremental dependency analysis.

## Git history

Default scope: commits reachable from the captured HEAD; other refs are explicit configuration. Capture ref names and object IDs before walking. Local history can be shallow; mark its completeness rather than inventing missing parents. After a ref rewrite, export only facts reachable from the newly selected roots, even if old objects remain cached.

Ingest commits, ordered parents, raw author/committer fields and messages. Compare each commit tree to each parent and label changes with the parent ordinal; a root commit compares with an empty tree. Use NUL-delimited machine output and batch blob reads. Preserve arbitrary filenames. Start with exact add/delete/modify facts; rename/copy heuristics are optional, versioned derived edges, not intrinsic Git facts.

File-level history is the first-release scope: commit messages, parent-relative changed paths and before/after source available through Git. Commit messages enter historical full-text search. Historical symbol graphs and symbol lineage are deferred. To query a full graph at an old revision, create a separate disposable Git worktree/check-out and run a fresh build there; never reset or overwrite the owner’s active checkout. That checkout uses the same ordinary scan/query API, not a time-travel index API.

Churn and co-change, if later exposed, are history-derived relationships, not code dependencies. Cached Git metadata reports its coverage and does not silently claim complete history. A reproducible export names the history scope. Symbol rename/move inference is not part of the first release.

## Collection and ranking

Obsolete facts cease to be current at publication, not when vacuum runs. Keep facts referenced by the current index, explicitly cached Git history and in-progress builds; sweep the rest in bounded transactions. Ordinary SQLite read transactions preserve the view of in-flight queries even while rows are deleted. Do not retain previous working-tree manifests merely for browsing or implement persistent snapshot pins. Crashed build staging is reclaimable after recovery determines it has no live owner. Git-history retention follows explicit ref scope, not a hidden wall-clock cutoff.

Current FTS contains only active working-tree documents. Historical FTS contains the declared retained history corpus. Filtering obsolete documents out of results is insufficient because they still affect BM25 document statistics. Keep the two corpora separate and update them transactionally with their manifests. Arbitrary historical-snapshot-specific ranking is not promised by filtering a larger history corpus; that requires a scoped scorer or a materialized corpus.

Collection removes unreachable facts and their auxiliary rows. It cannot alter either logical ranking corpus. WAL checkpointing and incremental page reclamation are operational maintenance; full VACUUM is explicit. Use an index schema configured for incremental vacuum from creation. Physical cleanup may vary in timing without changing exports or answers.

## Wash and agent integration

The standalone tool exposes structured progress and cancellation plus its query APIs. Wash's backend starts/joins jobs and publishes status using the existing subscribe/snapshot pattern. Closing a window detaches it; jobs and completed indexes survive. No production dependency on the unbuilt general Control Bus is needed.

The dedicated Source graph frontend selects a folder, exclusions and history scope; offers build, refresh, verify and cancel; and displays freshness, coverage, diagnostics and storage. Overview, graph browsing, search and a selection inspector are primary views. History loads on demand. Source inspection, native Open and related/history queries provide continuation from each view through the shared API. No meaningful UI action exists only in the frontend.

Agents receive a small read-only MCP query surface: overview, inspect, search, related, history and status. Scan/refresh and architecture explanation are separate explicit operations; Explain may invoke inference and is not automatically included in reviewer tools. Responses include root identity, generation, coverage and relevant source hashes. Internal context assembly uses deterministic search plus bounded graph expansion, explicit truncation and a token/byte budget. A successful query does not imply that unindexed working-tree changes are included.

Agentd resolves the session's actual worktree and passes an explicit root. Do not collapse worktrees by Git remote URL or shared .git storage. Shared parse caches are possible, but current manifests and FTS projections are worktree-specific. Existing restricted reviewers lose ordinary external MCP servers; introduce an explicitly scoped read-only index bridge rather than removing that restriction. Mutating scan/gc operations remain separate from the reviewer tool surface.

### Native file navigation

Expose `source_open` over MCP and `codeindex open ID --root FOLDER` over CLI. They use the same resolver and Wash host adapter as clicking a path. A directory opens Wash Files; source text opens Edit; an image or other registered type uses Wash’s normal handler. A symbol opens its defining file at the available line/column. Do not add another editor, image viewer or file browser inside Source graph.

Graph-node selection inspects a node. Explicit directory/file path links and Open activate native navigation. Images/assets may have metadata-only file nodes without entering the source-text index.

Locations carry root/worktree and host identity, path, optional source span and indexed content hash. Preserve remote origin. If the live file changed, opening it remains possible but the operation reports stale location information and does not assert that the old line/column is exact. Missing files return a missing-target result. Historical links distinguish opening the current file from inspecting old Git source; never silently substitute current contents for historical evidence.

Wash already has manifest-based file dispatch and a directory handler in `internal/runner/launch/open.go`, plus editor line/column navigation through `internal/places` and `apps/edit/be`. Reuse these behaviors through the host adapter. `wash open` currently expects terminal/display context, and Places has a fixed member roster; neither is a ready-made context-free MCP endpoint. Supply the correct host context and test window reuse instead of merely shelling out or assuming Source graph is already a Places member.

The standalone core remains independent of the Wash SDK. Open uses an injected host capability; outside an attached Wash session it reports host-opening unavailable while queries and source-location results continue to work. Open is explicit and separate from read-only inspection, never a side effect of search or graph expansion.

Remote projects are indexed on the host holding the source, using a database local to that host. Do not put a WAL database on a network filesystem or perform all indexing through a mounted remote tree.

## Resource and target policy

Use bounded parsing concurrency, grammar caching and disk-backed staging; make concurrency configurable. Broad grammar availability is acceptable. A small binary alone is not a low-memory guarantee: the mixed 16-language fixture run reached about 153–157 MiB RSS for the Go pipelines, versus about 19 MiB for native Cymbal. On the 220-file corpus, peaks were about 73–81 MiB versus 49 MiB. These single-host observations are workload-dependent. A 128 MiB Go soft limit/cache experiment preserved output but still reached roughly 128–130 MiB RSS; GOMEMLIMIT is not an OS hard cap.

Release profiles: Go-only amd64/ARM64/RISC-V64 first. Use cross-compilation plus actual-device/emulator smoke tests, not cross-compilation alone. MIPS is out of scope. The native parser backend remains an escape hatch if target memory or parser parity makes it worthwhile; a cross C toolchain was unavailable here, so native target builds are unvalidated.

## Documentation-grounded QA benchmark

The [QA test-set design](qa/README.md) adds eight frozen repositories: Wash, Redoubt, Flask, ripgrep, curl, fmt, Vite and Prometheus. Its initial 18 development candidates have 60 commit-checked evidence anchors and two real history windows. They require independent semantic review before scoring. The proposed full set has 96 questions, with separate development and sealed holdout cases.

Evaluate the same candidate model with file search, indexed text, and indexed text plus graph/history. Exact graph/citation checks precede an independent, arm-blinded inference judge. Treat model variability separately from engine determinism. Store costs and retrieval traces, calibrate the judge and require a run budget. No inference scores exist yet. Corpus manifests deliberately include tracked tests and labeled generated files so document-to-code/test questions have complete evidence.

## Implementation work packages after review

1. **Contracts and fixtures:** canonical identities, manifest/schema, capability/status taxonomy, query result types, extraction oracle corpus. Gate: deterministic serialization and stable API fixtures.
2. **Scanner and content cache:** Git-style stat handling, complete-walk deletion rules, explicit refresh reconciliation, content/fact-set cache. Gate: same-size/racy edits, inaccessible paths, renames and configuration changes.
3. **Storage and queries:** generations, staging, atomic publication, active FTS, graph reads and reachability GC for current facts/history caches. Gate: clean/incremental and before/after-GC equivalence, crash/concurrent-reader tests.
4. **Extraction and resolution:** broad definitions plus named language packs, scope/name dependency tracking and unresolved targets. Gate: precision/recall fixtures, new-definition ambiguity, shadowing and parse-error handling.
5. **History:** captured refs, ordered parents, blob deduplication and optional historical symbols. Gate: merges, ref rewrites, shallow histories, unusual paths and batch framing.
6. **CLI/MCP and Wash adapter:** stable headless interface, job lifecycle, correct worktree selection, reviewer bridge, minimal UI. Gate: restart/reconnect, concurrent requests and root scoping.
7. **Release validation:** target execution, resource budgets, large-repository runs, dependency/license inventory and reproducible build metadata.

After the contracts package, scanner, extraction and history can proceed in parallel against agreed types. Storage/publication owns the canonical acceptance oracle. Review should include an independent determinism/invalidation pass and an embedded build/resource pass. The swarm should be created only after this design is reviewed.

The experiments reduce dependency uncertainty but do not eliminate the hard work: complete semantic packs, Git-compatible freshness under real filesystems, crash-safe staged delta publication, lifecycle integration and target-device validation. A planning range remains roughly 8–13 engineer-weeks for the scoped initial release; swarm parallelism is not a proportional reduction in calendar time.
