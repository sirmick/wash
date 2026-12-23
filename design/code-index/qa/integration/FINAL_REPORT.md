# Final M1 functional QA — PASS

All eight pinned repositories have separate usable final indexes. All 19,772 tracked
paths were reconciled; all 60 seed anchors and 18 source-grounded claim sets passed
the documented retrieval/manual-review checks. The two observed product blockers
were corrected, independently reviewed, and retested. **M1 acceptance remains the
orchestrator's decision.** No UI or paid inference benchmark result is claimed.

Product: `a8d5c42a1bca33e10bf0629ad6ae71c88a1e3d83`.
Repository tree: `69d208d2830c67e2de9e3a9c61a5333e9fedf481`.
Final collector/QA driver: `2495fa77182f1ba05e72311cb7fee78bc06c667b`.
Per-batch driver identities and exact commands are retained in the evidence.

[FINAL_MANIFEST.json](FINAL_MANIFEST.json) contains every source pin/tree, actual root
identity, full revision, absolute database path, per-language dispositions/capabilities,
diagnostic summary, commands/resources, seed-review mapping and release artifacts.
Its `full_runtime_manifest` points to the complete diagnostic/relationship data and
its SHA-256. Large exports, transcripts and databases remain runtime-only.

## Preserved final indexes and resources

All eight databases are at:
`/home/mcloonan/wash/.wash/local/runtime/146065925327ececa72cd1f9e2656a5d/final-a8d5c42a/indexes/PROJECT/index.sqlite`.

| Project | Tracked paths | Within declared path policy | Searchable text | Initial scan seconds | Peak RSS KiB | Final DB bytes |
|---|---:|---:|---:|---:|---:|---:|
| wash | 2,590 | 2,589 | 2,507 | 10.10 | 1,554,000 | 528,818,176 |
| redoubt | 6,919 | 6,691 | 6,011 | 19.23 | 2,744,456 | 890,101,760 |
| flask | 236 | 236 | 231 | 0.62 | 154,224 | 19,927,040 |
| ripgrep | 231 | 231 | 222 | 0.97 | 230,676 | 52,191,232 |
| curl | 4,779 | 4,779 | 4,779 | 4.48 | 760,644 | 260,603,904 |
| fmt | 148 | 148 | 148 | 1.42 | 361,376 | 58,175,488 |
| vite | 3,069 | 3,069 | 2,973 | 3.22 | 422,748 | 141,180,928 |
| prometheus | 1,800 | 1,800 | 1,791 | 38.08 | 1,235,968 | 495,366,144 |

The 19,543 paths within policy still include binary/symlink metadata; they are not
19,543 parsed source files. The indexed corpus contains 18,662 searchable text files,
871 binary metadata files and 239 skipped paths: 229 configured exclusions and ten
symlinks. Redoubt's 6,919 tracked paths include 228 configured exclusions; its 6,691
within-policy paths comprise 6,011 text, 679 binary and one symlink. Its 126 `.ex`,
44 `.exs` and 588 `.erl` files remain included. Vite's 17 tracked nested node_modules
fixture paths remain included. Tracked generated files are retained; generator
classification/authority evidence is described in the prepared manifest and Wash
protocol seed review, not inferred from a generated filename alone.

There are 14,873 parse-attempted files, 3,788 unsupported-parser text files and one
explicit text-only fallback. The 735 parse-error recoveries are recorded warnings
with language/path diagnostics, not read failures or silently missing files. No
published acquisition-error disposition is accepted. These figures establish coverage
and useful evidence retrieval, not exhaustive parser or compiler-resolution precision.

These are measured single-host Linux amd64 results, not isolated performance SLOs.
Whole-fact resolution/overview materialization remains memory-heavy: Redoubt peaked
at 2,744,456 KiB and its DB is 890,101,760 bytes. No small-device memory bound is claimed.

## Executed functional gates

- Exact pins, tree/content/mode inventory and exclusion reconciliation before/after
  execution. Declared curl CRLF checkout conversions retain actual working-byte hashes;
  other edits fail validation. Owner sources and pinned corpus bytes were unchanged.
- Current full-text search → Inspect verifies source hashes and exact byte spans;
  complete overview pagination repeats stable order and follows source evidence;
  related results retain provenance and candidate/unresolved state.
- Actual CLI and stdio MCP subprocess parity on all eight indexes, wrong-root and
  stale-revision errors, and explicit host-unavailable Open. Independent read-only MCP
  requests preserve the complete export and reject history enrichment.
- Unchanged and verify refreshes, complete consistent engine.Export clean/incremental
  equality, GC/export invariance and ordered searches on all eight. The final collector
  additionally replays a nonempty seed search across GC for each project.
- Explicit max_commits=64 history. Wash and Redoubt are bounded/incomplete but contain
  both required exact parent windows and changed paths. All six public clones remain
  shallow/incomplete. Historical Inspect excerpts are compared with exact Git blobs;
  no current-source substitution occurs.
- All 31 existing synthetic checkpoints executed against original 2eeaa0db with the
  implemented mutation/history/scope checks passing. Unaffected mechanics are reused;
  the final candidate additionally passes an independent same-module imported-target
  test: one candidate → two ambiguous candidates → one after rename → unresolved after
  deletion, with unchanged caller, no confirmed-call invention, clean-export equality
  and GC invariance. Duplicate Go declarations are intentionally not compiled.
- Exact final engine/extraction suites pass, including aged binary reuse, pinned YAML
  prefix, history and private-hook rollback/cancellation tests. The public CLI has no
  invented fault-injection API; supplied private-hook tests are identified as such.

All 18 required-claim sets remain supported by the independent pinned-source review
and the retrieved witnesses. Qualifications remain recorded: draft anchors can be
narrow discovery locations; tests in corpus files were inspected rather than run;
Redoubt built/planned status, curl's nonnetwork pause restriction, fmt specialization
ambiguity, and PromQL anchored/smoothed helper branches are preserved. No benchmark
gold was silently changed, no held-out score is asserted, and no paid inference ran.

## Retained failures and verified corrections

`ingest-refresh-sizehash` is resolved. Original aged-binary unchanged refresh failed
on 2eeaa0db. Reviewed 72332858 was built fresh and tested against SQLite-backed-up
original Wash, Redoubt, Flask, ripgrep and Vite DBs plus the aged 4,483-byte JPEG.
Unchanged/verify preserved the full normalized Export, revision and history. See
[REFRESH_RETEST_72332858.md](REFRESH_RETEST_72332858.md).

`ingest-prometheus-yaml-prefix` is resolved. Original Prometheus scan aborted on the
1,168,055-byte rules_large.yml. Final v6 retains the full hash/content as `text_only`,
with `parse_accepted_prefix` warning and no partial syntax facts. The parser stopped
at byte 956,217; search for job10000 and exact Inspect confirm bytes 1,163,264 through
1,168,055 (EOF). All 1,800 Prometheus paths publish. v6 intentionally changes global
IDs/revisions; v5-versus-v6 equality was never required.

Original failures, minimal reproductions, pre-retest SQLite backups and v5 indexes
remain under the resident runtime. Harness failures are also retained: empty archive
from the wrong Git cwd, null metadata-definition handling, and an overlapping Redoubt
read sweep that received the correct stale_revision after the original process
continued beyond a tool-level cancellation. Completed replacement/continued evidence
is identified; interrupted work is never counted as a pass.

## Functional and release artifacts

The all-eight functional artifact is **32,440,783 bytes**, `CGO_ENABLED=1`, SHA-256
`55830d05ca298e4f252c1e233ab1b19579aaa3d3c59b9db31844b9f5d2a86d99`.
It is retained unchanged and is not labeled cgo-free/static.

The orchestrator independently verified the following stripped, static CGO_ENABLED=0
artifacts from the exact module archive, using -buildvcs=false/-trimpath/-s/-w.
Resident QA checked the archive/artifact hashes and all 14 saved parity response pairs.

| Linux target | Bytes | Execution evidence | SHA-256 |
|---|---:|---|---|
| amd64 | 24,727,714 | native tests/read parity | `2728436f87272c9f0975e882525519b96974825702a853023fc3a2c9a176873b` |
| arm64 | 23,920,802 | cross-build only | `434868a7bfd6d74a431066591b9027b772d639dfbb5a83e68c91f12ee75f0bf1` |
| riscv64 | 23,199,906 | cross-build only | `bb8b69228bb13cf4b7f067e23550e448a96e9e3259e65616e76c4fdc9952f95b` |

Artifacts/evidence live at
`/home/mcloonan/wash/tmp/source-graph-release/a8d5c42a/`. The manifest includes full
paths, build/ELF reports and source archive provenance. Root's CGO0 full test suite
passed, including real SDK subprocess tests; 14 read-query parity checks against the
finished Prometheus/Wash indexes passed without revision changes. Only amd64 executed;
ARM64/RISC-V are cross-builds. The initial ambient-VCS-stamped attempt was rejected
and retained separately, not presented as a release artifact.

Native Wash host attachment/UI is M2. Paid inference A/B/C benchmarking, sealed gold
promotion and exhaustive semantic/compiler resolution are outside this M1 result.
