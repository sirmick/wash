# Wash SQLite storage measurements

Measured on Linux amd64 using the 2,671-path Wash checkout and a fresh SQLite
index on tmpfs. Measurements include process startup. These are individual
local timings, not latency guarantees or measurements of writes to flash.
The original data set had 2,669 regular files, two symlinks, 195,907 edges and
155,283 reference lookups. The physical root and public source IDs are stable.
The query projection version and cursors change with the new format.

| Measurement | Previous store | New store |
| --- | ---: | ---: |
| Database after refresh | 483.7 MiB | 111.2 MiB |
| Initial scan | about 10 s | 4.05 s |
| Unchanged scan | 9.49 s | 77 ms |
| Unchanged scan peak process RSS | 1,512 MiB | 35 MiB |
| Unchanged scan WAL | 495.65 MiB | 44 KiB |
| Overview | 1,774 ms | 9 ms |
| Related, Image Viewer main | 721 ms | 9 ms |
| Related, Image Viewer main peak RSS | 471 MiB | 17 MiB |
| Search Launcher, first 40 | 22 ms | 26 ms |
| Inspect main | 9 ms | 9 ms |

The fresh build peaked at 716 MiB RSS. A reader held the published snapshot
across the unchanged scan to make WAL growth observable. The scan read zero
files, reused 2,581 searchable files and returned the same revision. Two-hop
sdk.Main took 20 ms and 22 MiB RSS for 383 edges with a 500-edge limit.
The old traversal accidentally connected missing endpoints through an empty
ID and reached 145,053 edges. Both pages at limit 250 match an independent
walk of the original edges after removing the empty ID from the frontier.

On a separate copy of the checkout, adding a search marker to the Image Viewer
backend took 191 ms to refresh. Editing the shared SDK took 548 ms. Both tests
read one file and reused 2,580 searchable files. Reverting restored the original
revision and removed the marker from search. Single-file tests used the same
storage implementation before the empty diagnostics serialization correction.

## Reproduction and scope

Build the worker using `make out/codeindex`. With a fresh explicit index outside
the project, run `scan` twice, then `overview`, `search Launcher --limit 40`,
`inspect ID` and `related ID --direction both --include-candidates --depth 2 --limit 500`.
Supply the same absolute `--root` and `--index` to each command. Capture elapsed
time and maximum RSS with GNU time. For WAL measurements use a separate SQLite
reader with an open read transaction during refresh. Check `PRAGMA quick_check`
and the dbstat virtual table after closing the reader.

Old/new comparisons covered Overview, two searches, Inspect and two one-hop
queries. Compare payloads without version-bound revisions and cursors or the
per-scan validation watermark. The engine differential tests compare complete
normalized exports, search ranking, full resolution and overview after changes
including missing targets, new ambiguity, deletion and module boundaries.
The no-op test uses SQLite triggers to reject writes to unchanged projections.
The external-content test checks rollback, a held reader and FTS5 integrity.

Initial builds, large connected neighborhoods and full exports can still use
substantial memory. History remains a batch. Architecture checks cross-built
static Wash and codeindex binaries for Linux amd64, arm64 and riscv64. Only
amd64 was executed. No fresh eight-project corpus benchmark was performed.
