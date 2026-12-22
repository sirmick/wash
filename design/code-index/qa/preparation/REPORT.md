# Corpus preparation report — 2026-12-22

**PASS: preparation and source-level seed consistency review. BLOCKED: integrated
index acceptance, pending an assigned implementation commit.** Reviewed preparation
checkout: `c63eb2c5e7e424675de308fc2568f2c9d6795260`. This report and its adjacent
artifacts are the deliverable; no product changes, indexes or source corpora are committed.

Eight independent, detached, clean checkouts exist under
`/home/mcloonan/wash/tmp/source-graph-corpus/{wash,redoubt,flask,ripgrep,curl,fmt,vite,prometheus}`.
Clones used local Git objects with `--no-hardlinks --no-checkout`, then checked out
the exact lock pin. Wash was seeded from the assigned managed checkout; Redoubt's
Git store was read only. Public seeds were `/tmp/wash-qa-*`. No owner working-tree
files were copied or modified. No network fetch, dependency install, corpus test
execution or inference call was performed. The external corpus directory required
sandbox escalation, which succeeded.

## Observed inventory

| Repository | Tracked | Eligible entries | Excluded | Principal suffix counts | Reachable commits / shallow |
|---|---:|---:|---:|---|---|
| Wash | 2590 | 2589 | 1 | Go 869; TS 499; TSX 138; C 227; C++ 16; headers 204 | 1857 / no |
| Redoubt | 6919 | 6691 | 228 | Rust 2686; Elixir 170 (126 ex + 44 exs); Erlang 588 erl | 12714 / no |
| Flask | 236 | 236 | 0 | Python 83 | 1 / yes |
| ripgrep | 231 | 231 | 0 | Rust 105 | 1 / yes |
| curl | 4779 | 4779 | 0 | C 863; headers 268; Python 53 | 1 / yes |
| fmt | 148 | 148 | 0 | C++ 48; headers 26 | 1 / yes |
| Vite | 3069 | 3069 | 0 | TS 629; JS 1083; TSX 17; JSX 9 | 1 / yes |
| Prometheus | 1800 | 1800 | 0 | Go 790; TS 101; TSX 149; proto 4 | 1 / yes |

These are Git entry counts and suffix heuristics, not parser successes. Full extension
counts, explicit exclusions, symlinks, build manifests, generated-header candidates,
and Elixir/Erlang paths are in `run-manifest.json`. Inventories outside Git retain
per-path mode/blob identity and labels; their SHA-256 values are recorded. No gitlink
boundaries were found. Vendored code remains included. Wash excludes `.wash/plan.toml`;
Redoubt excludes 228 operational entries. Vite's 17 nested tracked node_modules files
remain eligible, including intentional dist/index.js fixtures. No dependency trees
were installed. Header markers identify candidates, not guaranteed generated files;
Wash protocol authority was separately inspected in the Makefile and generated header.

## Exact checks and reproduction

From this managed checkout:

```sh
python3 design/code-index/qa/preparation/prepare.py \
  --corpus /home/mcloonan/wash/tmp/source-graph-corpus \
  --wash-seed "$WASH_WORKTREE_CODE" --redoubt-seed /home/mcloonan/redoubt \
  --output design/code-index/qa/preparation
python3 design/code-index/qa/validate_pack.py \
  --roots design/code-index/qa/preparation/roots.json \
  --report design/code-index/qa/preparation/structural-validation.json
python3 design/code-index/qa/preparation/review-seeds.py
```

Preparation exited 0: all eight HEAD/tree pins, clean status and tracked counts
matched. Structural validator exited 0: eight projects, 18 case digests, 60 full-file
and span hashes, documentation hashes and two exact parent-relative changed-path
windows passed. `connectivity.json` records eight successful
`git fsck --connectivity-only --no-dangling` calls, with no alternates files.
History source witnesses and both parent windows are in `seed-review.json`; each
window's after commit is reachable from its pinned HEAD. Six public repositories
remain shallow one-commit snapshots: older-history questions are unavailable, not
successful negative searches. No full historical benchmark coverage is claimed.

For a witness, use `git -C ROOT show COMMIT:PATH` and inspect the recorded line range.
`review-seeds.py` captures hashes for independently selected supplementary witnesses;
it does not automatically establish semantic correctness. The resident QA worker
read source/document context and the two Git diffs independently of any index.
All 18 required-claim sets were supported within their stated scope; each case has
its own finding and evidence in `seed-review.json`. All corpus tests were **inspected,
not run**. No benchmark gold status or digest was changed.

## Findings for gold review

- Frozen anchors often provide discovery locations rather than complete proof:
  Wash ACP conversion/injection and drift comparison need surrounding code;
  Vite filtering/precedence and hook-order qualification lie beyond the cited spans.
- Flask early-return case cites ordinary request processing at test_basic.py:714;
  the specific early-return regression starts at 736. ripgrep's GUIDE anchor at 15
  is the contents list; the filtering section starts at 173.
- Redoubt history test anchor at line 1 is a module declaration. Added queue-discard
  tests begin at 351 in the history commit. Preserve the distinction between queued
  input discarded at interrupt time and later console reads, and machine-mode rules.
- curl pause is handled specially, but nonnetwork/file transfers reject it. Avoid
  requiring an answer to promise successful pause for every protocol.
- fmt format_as can conflict with another formatter specialization. Prometheus
  anchored/smoothed selectors use extended helpers after funcRate delegates; the
  ordinary reset/extrapolation claim should not become an exhaustive algorithm claim.
- Prometheus WAL's repair-test anchor is weak support for oversized-record behavior.
  The documented rule and writer's pre-record segment rotation/page loop support
  the claim; no oversized-record execution was performed.
- Redoubt's built/partly-tested labels describe the book's evidence, not tests run by
  this QA pass. Build manifests and docs cannot establish target runtime success.

These are review findings, not silent corrections to benchmark truth. They are
nonblocking for preparing retrieval smoke inputs, but should be resolved before
freezing scored gold. `ACCEPTANCE.md` specifies concrete per-project ingestion,
retrieval, history, interface and mutation journeys and their expected observations.

## Gaps

No integrated binary was assigned or run. There is no evidence yet for ingestion
completeness, extraction accuracy, query ranking, refresh correctness, CLI/MCP
parity, host navigation, runtime resource bounds or target execution. Unsupported
languages must be disclosed in the implementation's coverage; preparatory suffix
counts must not be substituted for extraction coverage. Holdout and inference
assessment remain unrun. Resident QA awaits integrated commits and retest assignments.
