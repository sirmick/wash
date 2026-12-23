# Preserved-index binary-refresh retest

**PASS — the scoped `ingest-refresh-sizehash` regression.** This is batch 1 of
resident assignment `7c55a3db9be14ff668c37a4ea9484d25`, not final M1 acceptance.

Fresh reviewed product: `7233285855a4e77245a242529ce37d33e7812e33`.
Source tree: `e49ab5c0a5174bcc6f30151175587971d78fb46d`.
Execution driver: `2cff355c0ffdf1892800e3ae98d386a9edbb9181`.
Fresh CLI SHA-256: `3f5a64f096a01c3e8edb70fef92efb2ea8d3b03c5b1c20ab173afd8e2c9287cd`.
CLI size: **32,436,103 bytes**. Build info, module tree, helper digest and commands
are recorded in the runtime candidate.json. The isolated product checkout remained clean.

The original published Wash, Redoubt, Flask, ripgrep and Vite indexes and original
aged midnight.jpg reproduction were tested in place, without rebuilding them.
Before writes, each database was backed up using SQLite's backup API (including any
live WAL state), and the backup's complete persisted Export digest matched the
original. Both unchanged and verify scans then succeeded with original exclusions.
Every resulting complete Export SHA-256 and revision matched the baseline, including
cached history and resolution dependencies. Only engine.Export's documented local
root/stat normalization was used. No v5-versus-v6 comparison was performed.

| Preserved index | Unchanged Read / searchable Reused | Verify Read / searchable Reused | Full Export + revision |
|---|---:|---:|---|
| Wash | 188 / 2507 | 2587 / 2507 | unchanged |
| Redoubt | 1055 / 6011 | 6690 / 6011 | unchanged |
| Flask | 130 / 231 | 236 / 231 | unchanged |
| ripgrep | 44 / 222 | 230 / 222 | unchanged |
| Vite | 545 / 2973 | 3063 / 2973 | unchanged |
| Aged 4483-byte midnight.jpg | 0 / 0 | 1 / 0 | unchanged |

The metadata-only binary is not counted as searchable reuse. Its unchanged Read=0
and successful refresh exercise the previously failing stat-reuse path; verify
reads its bytes again. Original 2eeaa0db failure logs and pre-retest backup databases
are retained. No pinned source or owner working tree was changed.

Runtime base:
`/home/mcloonan/wash/.wash/local/runtime/146065925327ececa72cd1f9e2656a5d/refresh-retest-72332858`

- `report.json`: complete scan/history results and export pointers.
- `candidate.json`: exact build provenance, binary/helper hashes and build info pointers.
- `commands/`: exact argv, JSON requests, stdout/stderr, exits, elapsed time and RSS.
- `backups/`: verified pre-write SQLite backups for all six cases.

The committed `refresh-retest-72332858.json` provides the compact machine-readable
results, root/index/backup paths, revisions and full-export digests. Large exports
and databases remain runtime-only.

Executed with GOWORK=off and the prepared Go module/build caches:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/integration/retest_refresh.py \
  --runtime "$WASH_RUNTIME_DIR" \
  --output "$WASH_RUNTIME_DIR/refresh-retest-72332858" \
  --module "$WASH_RUNTIME_DIR/product-72332858/codeindex"
```

Exit 0; all six cases PASS. The process finished before this batch checkpoint.
Final combined product `a8d5c42a1bca33e10bf0629ad6ae71c88a1e3d83` has not been
built or run yet. Next batch must create new final-version indexes; extractor v6
intentionally changes IDs/revisions. Prometheus prefix fallback, all-eight final
acceptance and M1 decision remain pending.
