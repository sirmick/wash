# Corpus execution and acceptance QA

Final M1 functional QA is complete: see [FINAL_REPORT.md](FINAL_REPORT.md) and
[FINAL_MANIFEST.json](FINAL_MANIFEST.json). The historical preparation workflow below
is supplemented by final_batches.py, final_extras.py and final_manifest.py. The interface reference is immutable commit
`09b9986ce612df3568f0804d983c5e17227e64bf`; it is rejected as an execution candidate
because the assignment identified an extraction identity defect there.

The managed branch need not import product files: builds use an isolated archive
of the explicitly supplied module commit. Existing accepted preparation/scenario
assets are retained unchanged. Nothing is written in the candidate checkout.

## Future invocation after assignment

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/integration/driver.py run \
  --run-root "$WASH_FIXTURES/ingestion-reviewed-1" \
  --module /absolute/clean/reviewed-checkout/codeindex \
  --expected-commit FULL_40_HEX_REVIEWED_COMMIT
```

The run root must be a new child of `/tmp`, WASH_RUNTIME_DIR or WASH_FIXTURES.
All eight roots come from preparation/run-manifest.json and must match corpus.lock.
Indexes are separate external files under RUN_ROOT/indexes/PROJECT/index.sqlite;
these are fresh run-specific counterparts of the prepared external index destinations,
not files placed in any source tree. Reusing a run root is rejected. The report
records actual index paths, physical root IDs, lexical roots and revision tokens.

An existing binary additionally requires `--binary /absolute/codeindex
--binary-sha256 FULL_SHA256`. The driver verifies its digest and Go VCS revision
against the expected module commit, rejects dirty/missing VCS provenance, and still
builds the maintenance bridge from that module. If VCS provenance is absent, use
module-build mode instead. Module-build provenance records the full commit, module
tree, archive command, helper source hash and both executable hashes. Archive builds
use `-buildvcs=false` deliberately: explicit archive provenance replaces ambient
VCS discovery. Build commands, tool versions, host information, failures and timing
are retained. Set GOMODCACHE/GOCACHE as appropriate for the assigned build environment;
this does not authorize live inference or change the candidate.

## Preflight and collection

Preflight validates all eight pins, trees, staged state, exact tracked inventory and
working bytes against Git blob identity. Exhaustive filesystem enumeration catches
ignored installs and untracked files as well. Raw Git porcelain is an observation,
not source truth, following the stat-cache regression. Four curl Windows files have
explicit `eol=crlf` attributes: only declared CRLF conversion whose LF-normalized
blob exactly matches the pin is accepted. Original working-byte hashes/sizes and
transform labels are retained for index reconciliation. No external clean/smudge
filter is run. Other content or executable-mode changes fail. Symlinks are hashed as
link text and not followed; gitlinks require an explicit future boundary policy.
`validate_pack.py` checks all frozen evidence before candidate execution.

Every subprocess gets an immutable command directory with argv/cwd/request, stdout,
stderr, exit status, monotonic elapsed seconds, GNU time RSS/resource output when
available, and output hashes. Timeout kills the process group and retains failure
artifacts. Launch errors and invalid JSON become FAIL records. `--timeout` defaults
to 1800 seconds for corpus commands; synthetic checkpoint commands use 90 seconds
within the existing scenario builder's 120-second adapter budget. Long commands are
not interactive progress streams; command files are inspectable while running.

For each project the driver runs scan/status, captures engine.Export, reconciles
all tracked paths, and records per-language disposition/capability/parse-error rows.
Indexed/text_only/unsupported remain distinct from binary/skipped metadata. A skipped
eligible source fails; exclusions require explicit reasons. Counts, bytes and parsed
versus parse-error coverage are checked against persisted facts, including separately
identified operational records. Root-relative exclusions preserve Vite's tracked
node_modules fixtures and all Redoubt .ex/.exs/.erl sources. Generated files are not
excluded. The prepared manifest supplies generated/build-file candidate labels for
manual interpretation; the runner does not invent an authoritative generated flag.

Overview component IDs are inspected, then up to two evidence/file IDs per component
and up to ten entrypoints are inspected. The first overview page is bounded to 50;
truncation remains visible and is not claimed exhaustive. Seed searches use each
anchor's exact text/path scope, inspect returned chunk IDs, verify the original file
hash, exact excerpt bytes and byte-range coverage of the anchored line. Identical
search requests must return identical ordered JSON. A matching hit without verified
Inspect evidence fails. Historical Redoubt anchors are explicitly BLOCKED in this
current-source corpus pass; no old blob is substituted with live source.

Unchanged and verify scans require persisted Export equality and actual reuse
counters; reads and reuse are reported separately. GC is invoked by the small Go
bridge and followed by another single consistent Export and overview replay. The
full Export contains persisted facts, resolution/dependencies and history, with only
engine-documented local binding/stat normalization. The driver does not stitch Facts
and Manifest from separate snapshots or strip away inconvenient fields. Large exports
are saved as command output before being parsed; Python comparisons currently load
full JSON in memory, so this QA driver is not a bounded-memory production component.

## Existing synthetic scenarios

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/integration/driver.py scenarios \
  --run-root "$WASH_FIXTURES/scenarios-reviewed-1" \
  --module /absolute/clean/reviewed-checkout/codeindex \
  --expected-commit FULL_40_HEX_REVIEWED_COMMIT
```

This uses the accepted scenarios/build.py and recipes, via a generated wrapper and
scenario_adapter.py. All mutations stay in those synthetic repositories. Pinned
corpus roots are only preflighted. The adapter verifies artifact digests at each
checkpoint; checks source bytes/definition names, exclusions, independent root IDs,
HEAD-reachable commits and exact ordered parent deltas; inspects historical alpha.py
blobs; compares incremental and fresh full exports; then checks GC/export/search
invariance. Ref rewind/rewrite explicitly uses replace; ordinary extensions use merge.
Missing-path selectors and negative merge rejection are not yet asserted separately.
No name-only call-resolution claim follows from the syntax checks.

`fail_before_publish` and `cancel_before_publish` remain **BLOCKED**: the reference
engine's injection hook is private, and an uncontrolled process kill cannot prove
pre-publication rollback. The adapter verifies the previous index remains unchanged
before any requested refresh, records the gap, and does not pretend a syntax error
is an aborted scan. Test those gates once a reviewed integration exposes a deterministic
mechanism. Overall adapter results remain BLOCKED for semantic/lifecycle gaps even
when its implemented checks succeed; a failed implemented check returns FAIL.

## Status interpretation and preparation tests

A command exit of 0 records command completion only. Check-level PASS identifies
specific observed evidence. Neither the overall corpus report nor scenario adapter
promotes the project to M1 PASS: semantic answers, unsupported capability judgment,
CLI/MCP parity, host navigation, real rollback and independent review remain separate.
FAIL takes priority for implemented checks. No search/overview result is invented
when an operation fails. The report retains root/index/revision and all gaps.

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/integration/test_driver.py
PYTHONDONTWRITEBYTECODE=1 python3 -O design/code-index/qa/integration/test_driver.py
```

These run synthetic sources and executable response stubs only. QA_TEST_REPORT can
name a JSON summary including retained scratch roots. See REPORT.md and
preparation-evidence.json for executed commands, compile checks, failed attempts and
read-only corpus preflight. No real product scan/query ran during preparation.
