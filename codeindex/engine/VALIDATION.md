# Integration evidence

Environment: Linux amd64, Go 1.26.8 module toolchain. All commands run from
`$WASH_WORKTREE_CODE/codeindex`, with
`GOMODCACHE=/tmp/codeindex-contract-modcache` and
`GOCACHE=/tmp/wash-index-research/cache`. No dependency upgrades.

Before integrating resolver ca8b6913, these exact commands passed:

```sh
go test -race ./engine ./store ./cmd/codeindex ./cli/... ./mcpserver/...
go test ./...
```

Tests exercise real scanner/extractor/resolver/SQLite/Git, not fake Operations:

- lifecycle scan/search/inspect/overview/related; metadata and empty source;
  repeated/reread/stat reuse; config invalidation; deletion and full clean versus
  incremental export equality; GC equality of export and search.
- injected failure and context cancellation after complete extraction/resolution,
  immediately before real publication; prior revision remains queryable.
- nil-location Open never calls host; injected opened/stale/missing states and
  actual no-host error; source/index symlink-parent placement with no source writes.
- lexical parent alias preserved and repeated failed queries release snapshots.
- history HEAD/default merge, fast-forward, exact deleted blob inspection, cached
  reads without enrichment, source-refresh retention; bounded collection versus
  full replacement, rewrite rejection/rollback and explicit replacement.
- actual built subprocess over SDK CommandTransport; identical CLI/MCP JSON for
  all six read operations, six-tool read-only listing, rejected mutations.
- store Export reads persisted negative dependencies, checks root/stale/canceled
  errors and zero results, GC invariance, and snapshot consistency while another
  transaction publishes. Engine Export normalizes local/stat fields only.

Cgo-free executable cross-build command (run separately per target):

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$WASH_RUNTIME_DIR/codeindex-linux-amd64" ./cmd/codeindex
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o "$WASH_RUNTIME_DIR/codeindex-linux-arm64" ./cmd/codeindex
CGO_ENABLED=0 GOOS=linux GOARCH=riscv64 go build -o "$WASH_RUNTIME_DIR/codeindex-linux-riscv64" ./cmd/codeindex
```

All exited 0; `file` confirmed statically linked ELF x86-64, AArch64 and RISC-V64.
The runtime emitted `Failed to create stream fd: Operation not permitted` three
times per build despite exit 0 and valid executable artifacts. amd64 `--help`
ran successfully. ARM64/RISC-V64 native execution is not claimed.

## Resolver integration checkpoint

After merging ca8b6913, `go test -race ./...` exposed a real integration defect:
initial Go scan failed `invalid_argument: noncanonical or duplicate fact ID` in
TestLifecycle, TestStatReuse, and TestSubprocessParity. extract/linkmeta.go fileMeta
changed file Scope.Name after ScopeID creation; store correctly rejected the
noncanonical scope. Reported to orchestrator for extractor-owner correction.
This document will record the corrected commit and final checks before handoff.

## Next independent QA

After final green integration, use the binary from the assigned runtime directory:

```sh
"$WASH_RUNTIME_DIR/codeindex-linux-amd64" scan \
 --root /home/mcloonan/wash/tmp/source-graph-corpus/flask \
 --index "$WASH_RUNTIME_DIR/qa-flask.sqlite"
"$WASH_RUNTIME_DIR/codeindex-linux-amd64" overview \
 --root /home/mcloonan/wash/tmp/source-graph-corpus/flask \
 --index "$WASH_RUNTIME_DIR/qa-flask.sqlite"
```

Then repeat for the other seven pinned corpora, verify full inventory and useful
answers against QA seeds, and measure resources. This assignment does not claim
whole-corpus QA, semantic precision/recall, process-kill recovery, physical
filesystem power-failure testing, hostile concurrent symlink resistance, production
Wash host attachment, or native non-amd64 execution. The engine supports one
worker and loads complete facts for resolution/overview/export; no memory bound
has been established for large corpora. Shared history controls and the narrowly
authorized store export delta require independent review with the engine.
