# Experiment record

Date: 2026-12-22. These probes informed the [review design](../DESIGN.md). They are not a production indexer and do not modify Wash application code. MIPS was explored before the owner removed it from scope; it is not a proposed release target.

**Reproduction:** `python3 reproduce.py --wash /path/to/wash --work /tmp/code-index-repeat` uses a new isolated directory, clones pinned public source revisions and builds the probes. Network access for Go modules/toolchains is required. Host tools: Go 1.26.8+, Python 3, Git, a C compiler and `/usr/bin/time`. The native comparison automatically selects Go 1.26.11. This directory's minimal go.mod keeps experimental Go/fixture files out of the parent Wash module; use the script rather than `go test ./...` here.

The reproduction script itself was syntax-checked; its individual build/run operations were executed during the experiment. A second clean end-to-end run of the final convenience script has not been performed.

Pinned snapshots:

| Dependency | Revision/version |
|---|---|
| gotreesitter | da7c6cf2afe6bcfca15fb53df9dd430fdb5afe07 |
| Canopy | 666be2a20be17f7c9d1a0dfec20d5abfe0d0a610 |
| Cymbal | bbc71bb57d78d61ce9d087e0661d13a0d9fea414 |
| modernc.org/sqlite | v1.46.1, reporting SQLite 3.51.2 |
| Wash corpus | See per-file hashes in results/corpus.json |

Canopy was tested against the explicitly replaced gotreesitter snapshot above, not exactly its declared prerelease. Native extraction uses Cymbal's pinned grammar dependencies and vendored grammars. This is a comparison of available pipelines, not a controlled benchmark of identical grammars.

## Extraction coverage

Fixtures contain small named definitions and direct calls in 16 languages, plus malformed Go, Unicode Python identifiers and a Python shadowing example. Expected names are in experiment.py. Results measure required captures on these particular examples; they are not exhaustive language coverage or precision/recall scores.

| Pipeline | Languages with all required definitions | Languages with all required calls |
|---|---:|---:|
| Canopy basic FactAll over gotreesitter | 8/16 | 8/16 |
| gotreesitter ResolveTagsQuery captures | 16/16 | 9/16 |
| Cymbal high-level native extraction | 15/16 | 16/16 |

Canopy's basic fact API missed the required definitions and calls in C, C++, C#, Ruby, PHP, Lua, Bash and Swift, even though those fixture trees parsed without syntax errors. This does not claim every Canopy API has the same coverage. Tags captured their definitions; the tag query route missed call captures in C#, Kotlin, Lua, PHP, Ruby, Bash and Swift. Cymbal missed the C++ `Service` class while finding its method and calls. All probes retained the intact definition in malformed Go; the native high-level result does not expose parse-error status, so a second native parse was used for separate diagnostics.

The shadowing fixture intentionally passes a parameter named `helper` to a function while a global `helper` also exists. Capturing the call spelling is not evidence that it targets the global definition. None of these experiments certifies cross-file semantic resolution.

## Corpus and resource observations

The corpus has 220 tracked Wash files totaling 2,897,937 bytes. Selection takes up to 40 files per extension and excludes named third_party/node_modules/testdata/generated/test patterns and files larger than 500,000 bytes. This heuristic does not remove every vendored file: firmware and tinyemu paths remain in the corpus manifest. Runs used the same input list.

Linux amd64 host, Go 1.26.8 for Go-only probes and Go 1.26.11 for native, stripped builds, sequential parsing unless noted. Times are single illustrative runs with warm filesystem/build caches; do not infer statistically significant speed ratios.

| Pipeline | Executable bytes | Corpus elapsed | Corpus peak RSS | Mixed-language fixture peak RSS | Stress definitions |
|---|---:|---:|---:|---:|---:|
| Canopy | 17,166,498 | 0.33 s | 74,484 KiB | 156,084 KiB | 10,000/10,000 |
| Tags | 17,416,354 | 0.30 s | 83,316 KiB | 160,500 KiB | 10,000/10,000 |
| Cymbal | 37,408,976 | 0.74 s | 49,860 KiB | 19,852 KiB | 10,000/10,000 |

The native probe was subsequently extended with optional diagnostic parsing; timings above use the ordinary one-parse path. Executable size can change after this extension. The stress input is 327,795 bytes containing 10,000 Go functions. These are parse/extraction measurements, not complete scanning/resolution/database benchmarks. The pipelines emit different fact kinds and position formats, so comparing total fact counts as accuracy would be invalid.

Both Go and native parser diagnostics reported error nodes in the same 19/220 source files, with no disagreements in the boolean error flag. This is not full-tree parity. Macro-heavy C/C++ can legitimately contain error nodes under syntax-only parsing.

Setting GOMEMLIMIT=128MiB and grammar cache limit=2 preserved fixture outputs but peaks remained 131,316 KiB for Canopy and 132,848 KiB for tags. A soft Go memory limit is not an OS RSS cap. This prevents treating cgo-free as synonymous with low-memory.

## Determinism and concurrency

For each pipeline, fixture and corpus results were canonicalized by file path and capture order. Reversing/shuffling input and changing from one to four workers produced identical bytes within that pipeline. Relocated fixtures produced identical results after normalizing the root path. A Canopy run built with the Go race detector processed the corpus with four workers, emitted the same canonical output and reported no race. This is sample-specific evidence; it is not proof against all races or configuration-dependent output.

## Storage and Git model

`storage_history.py` passed 117 assertions using Python SQLite, including 100 seeded edit/rebuild comparisons. It exercises:

- New definitions making an unchanged caller ambiguous, then deletion restoring uniqueness.
- Atomic publication of a manifest, active edges and FTS projection.
- A reader retaining an earlier snapshot during a committed update.
- Retained/pinned generations surviving collection and becoming collectible after unpinning.
- Exception rollback and actual child-process exit before commit.
- Unchanged canonical exports and search scores after logical GC and physical VACUUM.
- Historical documents affecting BM25 even when filtered out of returned rows.
- Repeated Git capture, ordered merge parents, parent-relative changes, newline filenames, batch blob framing, blob deduplication and exclusion of unreachable commits after a ref rewrite.

The resolver is deliberately synthetic: unique global names only. It recomputes active resolution during publication. The experiment does NOT validate production semantic resolution, incremental dependency selection, disk-backed staging, parallel GC, partial-scan deletion rules, or the Go driver's concurrency behavior. Its purpose is to validate the architectural invariants and expose failure modes before implementation.

## Builds and portability

A separate cgo-free modernc SQLite probe created an FTS5 table and queried it successfully on amd64 (SQLite 3.51.2, 6,131,874-byte executable). It cross-compiled for ARM64 and RISC-V64. MIPS failed on missing platform build files; MIPS is now excluded by owner instruction.

The combined tags/parser plus SQLite probe also executes an FTS5 insert/query at startup. Target build results are recorded in results/builds.json. Cross-compilation is not execution: no ARM64 or RISC-V hardware/emulator run occurred. Native C cross-compilers were unavailable, so Cymbal was only built/run on amd64.

## Remaining release gates

Broader language fixtures including aliases, receivers, imports, overloaded names, nested scopes, dynamic dispatch and embedded languages; complete source-range checks; production clean/incremental equivalence; Git-style stat race tests on actual filesystems; watcher overflow and inaccessible subtrees; production crash/recovery tests; MCP conformance and session root isolation; target execution; large-repository peak memory and query latency. Limits on input size and parser work must be deterministic; resource interruption must not silently publish an incomplete graph.
