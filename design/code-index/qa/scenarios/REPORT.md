# Mutation/history preparation report

**Superseded reproducibility verdict:** the orchestrator found a Git-status race
after this initial run. See `CORRECTION_REPORT.md` and `git-status-race-evidence.json`.
The original observations below remain as historical evidence, not the current verdict.

**PASS: fixture preparation. BLOCKED: actual index acceptance.** Work starts from
clean preparation commit `ff361960ca22a210dc0da7945e96d88b718e9dae`; only
`design/code-index/qa/scenarios/**` is changed. No pinned corpus or owner tree was
mutated. Generated repositories and raw manifests stay under supplied scratch roots.
No network access, paid inference, product code or guessed index command was used.

The declarative pack has 12 scenarios and 31 before/intermediate/after checkpoints:
unchanged/touch, equal-size restored-mtime edit, rename/deletion, same-name/shadowing
addition, import redirect, move/exclusion, independent checkouts, two-parent merge,
fast-forward extension, rewind/rewrite, historical missing/deleted path, and
failed/cancelled refresh setup. `README.md` documents replay and the adapter contract.

Executed:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-scenario-verification
```

Exit 0, **37 checks passed**, including complete equality across two independent
builds, specific source/mtime/definition/import changes, ordered merge-parent deltas,
fast-forward ancestry, retained-but-unreachable abandoned commit, historical path
availability, root refusal, and 13 Git connectivity checks. Check names, toolchain,
exit statuses and counts are preserved in `verification-report.json`. Both canonical
manifests hash to:

`1f0f01751075e52c9700846fec8af64a0906537b32f6f47fb23856caf44c6c8c`

The raw verification report and generated repositories remain at
`/tmp/sourcegraph-scenario-verification`. Earlier exploratory first build is under
`/tmp/sourcegraph-scenarios-first`; use the verification pair as authoritative.

Adapter transport checks used two temporary Python executables under /tmp. A JSON
reader returning BLOCKED received all 31 checkpoints and produced a canonical manifest
identical to the adapter-free build, at `/tmp/sourcegraph-adapter-protocol`. A stub
printing `invalid-json` caused exit 1 on the first checkpoint and saved FAIL plus the
checkpoint manifest at `/tmp/sourcegraph-adapter-invalid-result/unchanged_touch`.
These tested the adapter protocol only; no product was invoked. The adapter can now
be supplied without editing recipes or guessing a future CLI's syntax.

Source facts are syntactic and independently checked with Python AST. Calls carry
text/line, not resolved targets. A parameter named `value` is not a confirmed global
call; adding another module with `value` does not alone make an explicit import
ambiguous. Invalid Python produces an explicit parse-error record rather than empty
successful extraction. All observations are rooted to primary or peer.

Same-size edits preserve exact nanosecond mtime and byte length while changing
SHA-256. ctime, inode and device are saved as actual observations outside canonical
comparison; no claim is made that ctime can be restored. Touch changes mtime only.
Git identity, dates, branch and object format are fixed; global/system configuration,
hooks and signing are disabled for fixture Git operations.

Gaps: no index generation, refresh, retrieval, history API, GC or rollback has run.
The failure/cancel setup offers changed bytes and explicit adapter requests; it cannot
prove pre-publication failure without implementation synchronization/fault injection.
Syntax errors alone do not imply a failed scan. Missing historical paths are covered;
physically missing/corrupt Git objects are not simulated. Repeated builds establish
same-toolchain reproducibility, not universal cross-version Git/Python byte stability.
Adapter timeout, successful rollback, cancellation and real product failures remain
untested. All integration outcomes stay BLOCKED pending the integrated CLI/adapter.
