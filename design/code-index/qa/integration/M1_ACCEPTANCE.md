# M1 accepted

The milestone is complete: Wash, Redoubt, Flask, ripgrep, curl, fmt, Vite and
Prometheus have separate usable indexes built from their pinned source checkouts.
The accepted product is `a8d5c42a1bca33e10bf0629ad6ae71c88a1e3d83`.
Independent functional QA was reported at `774de7dc2088fab5e4690ff38aa32b2e12976f9d`.
Subsequent integration commits record evidence and acceptance without changing
the tested product module.

[FINAL_REPORT.md](FINAL_REPORT.md) records the checks and limitations.
[FINAL_MANIFEST.json](FINAL_MANIFEST.json) maps every source pin, index path,
revision, coverage result, resource measurement and artifact digest.

All eight project gates passed, including 60 source anchors and 18 source-grounded
claim sets, search/Inspect, overview pagination, conservative relationships,
CLI/MCP parity, bounded Git history and exact historical blobs, unchanged/verify
refresh, clean/incremental fact equality, and GC/query-order invariance. Both
corpus-discovered defects have independent review and resident-QA retest evidence.
The root agent additionally verified all eight saved index roots/revisions through
the static CLI, source HEAD pins, and manifest/artifact hashes. Its check is at
`/home/mcloonan/wash/tmp/source-graph-release/a8d5c42a/owner-acceptance-check.json`.

## Use the Wash test index

```sh
SOURCEGRAPH_BIN=/home/mcloonan/wash/tmp/source-graph-release/a8d5c42a/codeindex-linux-amd64
SOURCEGRAPH_INDEX_ROOT=/home/mcloonan/wash/.wash/local/runtime/146065925327ececa72cd1f9e2656a5d/final-a8d5c42a/indexes
"$SOURCEGRAPH_BIN" overview \
  --root /home/mcloonan/wash/tmp/source-graph-corpus/wash \
  --index "$SOURCEGRAPH_INDEX_ROOT/wash/index.sqlite"
"$SOURCEGRAPH_BIN" search main \
  --root /home/mcloonan/wash/tmp/source-graph-corpus/wash \
  --index "$SOURCEGRAPH_INDEX_ROOT/wash/index.sqlite"
```

The same binary exposes stdio MCP with `serve --mcp --root ROOT --index DB`;
serving defaults to read-only. The standalone Go module is `codeindex/` on the
local `source-graph` branch. No installed Wash process or owner source checkout
was changed, and nothing was pushed or published.

## Practical limits

- Stripped, static cgo-free artifacts are 23.2–24.7 MB for Linux amd64, arm64
  and riscv64. Only amd64 was executed; the others were cross-built.
- Initial corpus scans took 0.62–38.08 seconds on this host. Redoubt peaked at
  2.62 GiB RSS and its index is 890 MB. Full-fact resolution and overview remain
  memory-heavy; this is not yet a small-memory implementation.
- Parser support and recovery warnings remain explicit. The large Prometheus
  YAML fixture retains full searchable text, with incomplete syntax marked
  `text_only`. Candidate relationships are not compiler-confirmed calls.
- History is explicitly bounded to 64 collected commits in these indexes;
  six public source clones are shallow. No paid inference benchmark or sealed
  semantic gold score is claimed.
- M2, the Wash Source graph app and native Files/Edit/image navigation, remains
  separate work. M1 verifies the standalone CLI/MCP and host-unavailable behavior.
