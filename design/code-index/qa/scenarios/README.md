# Executable acceptance scenarios

These fixtures exercise source/Git transitions without depending on a product CLI.
All 12 recipes are declarative in `recipes.json`. `build.py` creates a new root and
refuses existing output, owner trees and pinned corpus roots. Use a fresh child of
`/tmp`, `WASH_FIXTURES` or `WASH_RUNTIME_DIR`. No existing repository is reset; only
newly created synthetic repositories receive destructive Git transitions.

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root "$WASH_FIXTURES/scenarios-verification-1"
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/build.py \
  --root "$WASH_FIXTURES/scenarios-run-1"
```

Add `--timing` to observe same-second and delayed ctime-boundary behavior; see
`TIMING_REPORT.md` for the reproduced stat-cache cause and exact evidence.

The verifier performs three independent builds by default (`--repeats N`, minimum 2) and compares complete canonical
manifests, then checks expected transitions and Git connectivity. It writes its
report beneath the supplied root. A successful build is not an index acceptance
result: every checkpoint defaults to **BLOCKED** without an adapter.

Each scenario contains a live `primary/` repo, optional `peer/`, `manifest.json`,
`metadata-observations.json` and `adapter-results.json`. `canonical.json` combines
31 checkpoints across 12 scenarios, with relative root names and no scratch paths.
Before/intermediate/after manifests capture SHA-256, size, mode, nanosecond mtime,
source syntax, eligibility, HEAD/tree/refs, ordered parents, parent-relative changes,
known-object presence and historical path probes. Root commits have an empty-tree
delta with null parent/ordinal and `base: empty_tree`; this is not a synthetic parent. Canonical schema v2 uses
`git.working_tree_changes`, computed from actual file bytes/modes against HEAD blobs;
it bypasses Git index stat-cache decisions. Recipes preserve every source
version needed to replay transitions. Re-run into a new root to inspect earlier
live states via the adapter; the final tree alone does not preserve uncommitted states.

Metadata observations retain actual ctime, inode and device separately, plus exact
raw porcelain output under `roots.NAME.git_status_porcelain` (file metadata is under
`roots.NAME.files`). Git status is diagnostic only: restored mtimes and real stat-cache
timing can report differing cleanliness for identical changed bytes. These fields
are intentionally excluded from reproducibility equality: an in-place same-size
edit restores mtime but does not promise to restore ctime. Commit author/committer,
identity, timestamp, branch, SHA-1 object format and source mtimes are fixed. Git
system/global config and hooks/signing are disabled for fixture operations. Raw diagnostic status preserves original porcelain spacing and trailing newline. Git/Python version can still affect
formatting: repeated builds establish repeatability on the recorded toolchain, not across
all versions. Only Python stdlib and system Git are needed; no network or inference.

## Index adapter contract

Supply an absolute executable path with `--adapter /path/to/adapter`. The builder
invokes it once at each checkpoint with one JSON request on stdin, synchronously
while the live source tree is at that checkpoint. No shell or guessed CLI commands
are used. The executable is integration-owned and must restrict its writes to the
provided `index_root`; it must not mutate the live sources. The request supplies:

- `scenario`, full `checkpoint` manifest and expected observations;
- `live_roots` mapping primary/peer to absolute paths, plus external `index_root`;
- `history_scope` = captured HEAD only;
- checkpoint `exclude_patterns` (currently literal beta.py exclusion) and
  `refresh_request`: normal, fail_before_publish or cancel_before_publish.

Return a JSON object `{ "status": "PASS|FAIL|BLOCKED", "evidence": [...], "gaps": [...] }`
and exit 0. `evidence` must be a list of strings or objects; `gaps` must be a list
of strings. Validation uses explicit exceptions and remains enabled under Python `-O`. Launch OSError (recorded as exit 127), nonzero exit, malformed JSON/shape, FAIL or
120-second timeout aborts replay,
retaining checkpoint and adapter evidence for diagnosis. PASS must be grounded in
saved exact CLI/API calls, outputs, source/index revisions and comparisons; merely
accepting the request does not pass acceptance. BLOCKED is a legitimate gap result.
The builder stores adapter declarations but does not certify their truth.

At `before`, publish the baseline and save canonical query/export results. At each
later checkpoint apply the real scan/verify/config API, compare with expected source
facts, and compare incremental versus a fresh index of the same live tree. Persist
index state between checkpoints within the scenario. Use distinct indexes for peer
and primary. A same-size/restored-mtime step requires explicit verification, with
normal freshness behavior recorded separately. Exclusion is a request for product
configuration; there is no invented config file in the source repository.

For fail/cancel requests, inject failure or pause and terminate **before publication**,
then assert unchanged published index and queryability. If no deterministic injection
or publication synchronization exists, return BLOCKED. `broken.py` only creates a
parse-error input; syntax errors may legitimately publish partial coverage and do
not themselves prove failed refresh. Builder does not kill a product it cannot identify.
The default setup creates no interrupted transaction and tests no rollback.

Syntax facts come from Python AST inspection of generated source, independent of
any index. Definition names, parameters, imports and call text do not assert resolved
edges. In particular `invoke(value): return value()` is parameter shadowing, not a
confirmed call to a global `value`. Adding an unrelated module's same-name definition
does not by itself invalidate explicit `from alpha import value` resolution.

The history scenarios distinguish absent paths at valid revisions from missing Git
objects. Physically missing/corrupted object handling and shallow ancestors are not
simulated here (the prepared public corpus already supplies shallow-history cases).
Ref rewind retains abandoned objects, allowing reachability filtering to be tested
without relying on pruning or reflog expiry. Merge changes retain parent ordinals.

Adapter regression command (normal and optimized builder subprocesses):

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify-adapter.py \
  --root "$WASH_FIXTURES/adapter-verification-1"
```

See `REVIEW_FOLLOWUP_REPORT.md` for the current verification after root-delta and
adapter fixes; prior reports preserve the original failures and intermediate results.
