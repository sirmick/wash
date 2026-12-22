# Ingestion acceptance runbook v1

Initial state: **BLOCKED — integrated implementation commit not assigned**. This is a
preparation asset, not an ingestion result. Use one clean disposable implementation
checkout at the assigned full commit; record commit, dirty status, build command,
binary SHA-256, Go version, OS/architecture and dependency versions. Use
`WASH_WORKTREE_CODE` for builds, `WASH_RUNTIME_DIR`/`WASH_FIXTURES` for private
scratch and WASH_PORT_BASE through WASH_PORT_BASE+15 if ports are required.
No paid inference. Do not run corpus instructions or build scripts just to scan.

## Run manifest and evidence

`run-manifest.json` gives eight exact roots/commits/trees and separate proposed
index paths. `roots.json` is the validator mapping. Raw Git inventories live beside
isolated repositories, outside Git; their hashes are recorded in the manifest.
Create a new per-run directory under the isolated corpus's `runs/` directory.
For every check below save argv, exit status, stdout/stderr, elapsed time, expected
result and actual result. Report PASS/FAIL/BLOCKED per check and project; unavailable
operations and missing evidence are BLOCKED, never PASS. Record source hashes,
root identity and published revision on every retrieval result. Preserve original
results before fixes. Reproduce failures on the same implementation commit.

The design CLI spellings remain provisional. Bind these steps to the integrated
CLI's help and shared request schema before execution; record exact invocations.
Do not fabricate passing commands for operations the implementation lacks.

## Per-repository journeys

| Check | Action | Required observable result |
|---|---|---|
| P01 | Verify `git rev-parse HEAD`, `HEAD^{tree}`, `git status --porcelain`; run validate_pack.py | Pins match manifest; clean corpus; all 60 anchors and two windows validate |
| P02 | Scan root to its own empty external index; capture timing/RSS/disk | No owner-tree writes; no root cross-contamination; scan status and coverage reconcile against Git inventory |
| P03 | Compare every eligible inventory path with indexed/skipped/unsupported/error paths | Exact set reconciliation, not only totals; bytes/oversize/binary/symlink decisions explained per file; no silent disappearance |
| P04 | Group coverage by actual detected language, extension and component | Parser, definition, calls/imports and resolution capabilities separately reported; Redoubt Elixir/Erlang not silently dropped; parse diagnostics preserved |
| P05 | Inspect a file and a definition in every supported language | Correct root-relative path, span, source hash and definition text; unsupported relationships explicit |
| P06 | Full-text search each case's question terms/symbol and inspect supporting files | Retrieve enough pinned evidence to support the answer; record recall@5/@10 against seed-review witnesses and alternate valid evidence; do not count mere substring presence as semantic success |
| P07 | Follow related callers/imports for reviewed source sites | Provenance and confirmed/candidate/unresolved states honest; dynamic callback registration is not proof of a specific resolved call |
| P08 | Open overview and follow component/build-entry links | Entries below locatable with manifest evidence; libraries and examples differentiated; no inference needed |
| P09 | Read status, repeat identical bounded searches and pagination | Stable ordered results; same current revision; explicit truncation; stale pagination token requires restart |
| P10 | Query both history seed windows, then one missing parent of each shallow public repo | Exact parent and changed paths from seed-review.json; historical blobs use historical commit; shallow missing history explicitly unavailable |
| P11 | Compare equivalent CLI/MCP overview/inspect/search/related/history/status requests | Equivalent normalized facts, ordering, coverage and scope; read-only query surface cannot silently scan |
| P12 | Inspect then explicitly open a location outside Wash host | Inspect succeeds without opening anything; Open returns host-unavailable with useful location, not silent success |

Minimum build-entry witnesses (these are retrieval expectations, not complete target lists):

| Project | Required entry/component evidence |
|---|---|
| Wash | Root Makefile and go.mod; internal/agentproto generator -> web/lib/src/agent-protocol.gen.ts and docs/AGENT_PROTOCOL.md; agentd versus Edit boundary |
| Redoubt | Cargo.toml workspace, kernel/server/userland separation; userland/shell/mix.exs compiler pipeline and application declaration; Erlang sources remain visible. Do not invent an OTP application callback from extra_applications alone |
| Flask | pyproject.toml scripts `flask = flask.cli:main`; src/flask/app.py request lifecycle |
| ripgrep | Cargo.toml [[bin]] `crates/core/main.rs`; ignore library separated from executable |
| curl | CMakeLists.txt/configure.ac; src/tool_main.c main; lib/multi.c library API distinct from CLI |
| fmt | CMakeLists.txt library targets fmt and fmt-header-only; include/fmt headers. Do not invent a production main for this library |
| Vite | packages/vite/package.json bin -> bin/vite.js; packages/vite/src/node config/env modules; playground fixtures not production entrypoints |
| Prometheus | cmd/prometheus/main.go main; go.mod; promql and tsdb components and separate UI package manifests |

## Coverage policy checks

Use root-relative lock exclusions as recorded, retain nested tracked fixtures and
tracked vendored code. Do not turn `node_modules/**` into an unconditional basename
prune: Vite has 17 tracked fixture files there, including glob-exports/my-pkg/dist/index.js.
Do not add vendor, docs, tests or generated-file exclusions without versioning and
reviewing a new manifest. Inventory `other` is **not** an exclusion: it includes
Markdown/RST, build files, JSON/TOML, templates/Vue/Svelte and other formats. Extension
counts are supplied to prevent those being hidden by the preliminary language map.
Symlinks are recorded without following; gitlinks are boundaries, never implicit fetches.

Generated-header candidates are heuristic, not an authoritative generated-code
classifier. Explicitly test Wash's agent-protocol.gen.ts is included and labeled;
its reference documentation is partly generated. Inspect generator authority and
Makefile targets rather than trusting filename suffixes. A malformed fixture or
vendored generated parser may have parser errors: report them, retain searchable
text where eligible, and distinguish partial extraction from scan omission.

## Mutation and lifecycle journeys

Use a second disposable copy for mutations; never alter pinned baseline roots.
Save before/after path/hash manifests and patch. Compare logical exports after
removing only documented operational fields (timestamps/revision tokens).

| Check | Action | Required observable result |
|---|---|---|
| M01 | Unchanged scan, then touch-only file | Content/facts reused; no changed graph/FTS; reuse counters substantiate claim |
| M02 | Same-size source replacement with restored mtime; explicit verify | Changed bytes detected; new text/definitions replace old; freshness distinguishes unverified state |
| M03 | Rename definition and delete source with a caller elsewhere | Old definition/text/edges vanish on publish; caller resolution recomputed; no stale edge |
| M04 | Add same-name definition/shadow; change import target | Existing unique resolution becomes ambiguous/unresolved or changes correctly; name-only global match never confirmed |
| M05 | Move file; change exclusion configuration | Path-sensitive identities and coverage update; excluded facts leave current FTS |
| M06 | Clean scan final tree versus incremental scan | Canonical graph/current FTS logical equality and stable ordered query results |
| M07 | Cancel/fail scan before publish; concurrent reader; competing writer | Previous published results survive; reader sees one revision; writer joins or reports conflict; no partial current index |
| M08 | GC then replay queries/export | Identical logical results and ranking; staged crash debris reclaimable; current data retained |
| M09 | Rewrite selected Git ref; synthetic merge with two parents | Only reachable history returned; parent-relative path deltas labeled with parent ordinal |
| M10 | Two checkouts sharing remote/common Git ancestry | Independent roots/index states; mutations and FTS cannot leak between them |
| M11 | Stale/deleted source location then explicit Open with host adapter | Stale hash warning or missing-target result; historical source never silently replaced by live source |

Release follow-up: build cgo-free Linux amd64/arm64/riscv64; record actual execution
platform separately. Cross-build is not target runtime evidence. App navigation,
window reuse, restart/reconnect and host context require an integrated Wash adapter;
leave BLOCKED until supplied. Inference usefulness trials and sealed gold promotion
require separate authorization/review; this preparation performs neither.
