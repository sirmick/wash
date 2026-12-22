# Storage/scanner validation handoff

Commands run from the `codeindex` module with private writable caches:

```
GOCACHE=$WASH_RUNTIME_DIR/go-build GOMODCACHE=$WASH_RUNTIME_DIR/go-mod \
  go test -mod=mod -modfile=/tmp/storage-test.mod ./scan ./store
GOCACHE=$WASH_RUNTIME_DIR/go-build GOMODCACHE=$WASH_RUNTIME_DIR/go-mod \
  go test -race -mod=mod -modfile=/tmp/storage-test.mod ./scan ./store
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOCACHE=$WASH_RUNTIME_DIR/go-build \
  GOMODCACHE=$WASH_RUNTIME_DIR/go-mod go test -c -mod=mod \
  -modfile=/tmp/storage-test.mod -o $WASH_RUNTIME_DIR/store-arm64.test ./store
CGO_ENABLED=0 GOOS=linux GOARCH=riscv64 GOCACHE=$WASH_RUNTIME_DIR/go-build \
  GOMODCACHE=$WASH_RUNTIME_DIR/go-mod go test -c -mod=mod \
  -modfile=/tmp/storage-test.mod -o $WASH_RUNTIME_DIR/store-riscv64.test ./store
```

All commands exited zero. Race tests ran natively on Linux amd64. Cross-built
binaries were not executed. Initial default-cache invocation failed because
home caches were read-only and dependency DNS was sandbox-blocked; approved
downloads populated private scratch caches. One initial race command timed out
during compilation at 10 seconds; rerunning with 60 seconds passed. Runtime
sometimes emitted `Failed to create stream fd: Operation not permitted`; test
exit codes remained zero.

Named tests cover root-relative exclusion and nested fixture inclusion, generated
file inclusion, symlink inventory, stat reuse after the persistent racy window,
same-size changes with restored mtime, verify reads, callback abort, invalid globs,
writer contention, aborted publication, concurrent old readers, stale revisions,
cursor/filter validation, GC ranking equality, deletion and clean/incremental
revision equality, immutable history/idempotence, non-fast-forward rejection,
fast-forward acceptance, exact witness blob delegation, replacement history FTS
removal, unchanged source FTS, source refresh after history idempotence, and a
fake resolver replacing an obsolete confirmed edge with a candidate after a new
definition.

Shared go.mod/go.sum are untouched. Scratch /tmp/storage-test.mod adds these
indirect requirements (modernc.org/sqlite v1.46.1 remains the reserved direct pin):

- github.com/dustin/go-humanize v1.0.1
- github.com/google/uuid v1.6.0
- github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec
- golang.org/x/exp v0.0.0-20251023183803-a4bb9ffd2546
- golang.org/x/sys v0.37.0
- modernc.org/libc v1.67.6
- modernc.org/mathutil v1.7.1
- modernc.org/memory v1.11.0

See README.md for API integration and explicit remaining limits. This is package
validation, not the eight-corpus M1 acceptance verdict. Process-kill recovery,
stable-read race fault injection, inaccessible traversal, extraction-parser
integration, corpus resource measurements, and native ARM64/RISC-V64 execution
remain unverified. Historical change completeness for new commits relies on the
provider batch contract; the model supplies no separate per-parent diff manifest.
