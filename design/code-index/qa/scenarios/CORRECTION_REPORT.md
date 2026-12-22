# Correction: observational Git status in canonical manifests

**PASS: corrected fixture verification. Actual index acceptance remains BLOCKED.**
Follow-up: `TIMING_REPORT.md` establishes the observed ctime-second boundary cause
and records two additional five-build runs with delayed timing probes.

Correction parent: `8b001d3d6bf8e0346edea1fd795ba1293bbaa054`.

The orchestrator reran verify.py at
`/tmp/sourcegraph-orchestrator-scenarios-1` and reported exit 1 at independent-build
equality. Inspection confirmed the sole difference was
`/scenarios/6/checkpoints/1/roots/primary/git/status`: first reported
`[" M alpha.py"]`, second reported `[]`. Both manifests have the same changed
alpha.py SHA-256, source size/mtime/syntax, HEAD, tree and every other canonical fact.
`git-status-race-evidence.json` retains original manifest paths/hashes and the affected
checkpoints. The original raw files were read only and remain in place. The initial
PASS report is retained and explicitly marked superseded.

Git porcelain depends on index/stat-cache observations and is not a content oracle
for these restored-mtime fixtures. The exact timing trigger was not isolated; the
saved failure proves differing status for identical changed source. The correction
moves exact raw porcelain output (including spacing/newline) to diagnostic metadata,
alongside inode/device/ctime observations. It does not discard changed-source facts.

Canonical schema v2 replaces `git.status` with `git.working_tree_changes`. This reads
HEAD's tree and blob bytes directly, compares their SHA-256 and executable mode with
the live files, and emits sorted added/deleted/modified paths with before/after hashes
and modes. It never asks the Git index whether the working tree is clean. Existing
source bytes, syntax, size, mtime and eligibility remain canonical. This fixture
oracle supports regular files and rejects other tree entry types explicitly. It
compares HEAD to the working tree, not staged versus unstaged changes.

Regression: an isolated synthetic repo marks alpha.py assume-unchanged, then performs
a same-size/restored-mtime edit. Git reports an empty status deterministically; the
new content oracle still reports modified alpha.py. This deliberately forces a
misleading status and tests the boundary; it does not claim to reproduce the exact
original timing race. Additional assertions require preserved modification/deletion
facts in the existing same-size, deletion and independent-checkout scenarios.

Executed twice, exit 0 both times:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-status-correction-1 --repeats 5
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-status-correction-2 --repeats 5
```

Each run passed 46 checks: repeated-build equality, the forced-clean-status regression,
source-transition assertions, root refusal and 13 connectivity checks. Ten independent
builds produced identical canonical manifests, SHA-256:

`dd6ce951ec6c90fd651f9be4e5f8334afdb5bc2b3a82bd5fa9dde460ef52a608`

`correction-verification.json` retains both full reports. The verifier now defaults
to three builds and accepts `--repeats` (minimum 2). Real source/hash changes remain
visible even when raw status reports clean. Old verification-report.json describes
the original run only; correction-verification.json is the current verification.
No index was invoked, no corpus/owner tree was changed, and no rollback, cancellation
or actual ingestion outcome is claimed. Repeated builds establish observed stability
on this toolchain, not a universal cross-platform guarantee.
