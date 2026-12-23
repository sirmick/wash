# Binary refresh regression evidence

The scanner may emit a regular binary FileRecord with nil Content on a non-racy
stat cache hit. The engine formerly excluded binary dispositions from reuse and
passed that input to Put. Store's required size/hash validation correctly failed.
Same-content regular binary records now use Reuse, which reloads stored source
and passes it through the existing Put validators. Binary metadata reuse does not
increment ScanResult.Reused (searchable fact reuse). No scanner/store changes.

Regression tests in binary_refresh_test.go cover a synthetic aged cache (explicit
nil-content assertion), real timestamp aging with a non-racy assertion, unchanged
and touched-same-content binary refresh, verify, binary/text transitions,
exclusions and language override invalidation, failed-publication revision and
export preservation, clean/incremental/export/GC equality, binary metadata and
absence from text search, empty regular source, unknown language and shebang.

Evidence directory on this host:
`/home/mcloonan/wash/.wash/local/runtime/b09b32f850a852857eff8dc331b14448`

Commands run from `$WASH_WORKTREE_CODE/codeindex` with
`GOCACHE=/tmp/wash-index-research/cache` and
`GOMODCACHE=/tmp/codeindex-contract-modcache`:

- Before fix: `go test ./engine -run TestBinaryRefresh -count=1`
  Both new tests failed `invalid_argument: source size/hash mismatch`;
  `before-fix.log` records the failures.
- After fix: same command passed (`focused.log`).
- `go test -race ./engine -run TestBinaryRefresh -count=5` passed
  (`focused-race.log`).
- `go test -race ./... -count=1` passed all packages (`full-race.log`).
- `go build -o "$WASH_RUNTIME_DIR/codeindex-fixed" ./cmd/codeindex` passed.
- `python3 "$WASH_RUNTIME_DIR/replay.py"` replayed the QA exclusions/request
  against the pinned Wash source with a new private `wash-private.sqlite`.
  Exact argv/request/status/timings are in `replay-results.json` and each
  invocation's stdout/stderr is retained there.
- `git diff --check` passed.

Real Wash replay: QA's original binary clean scan succeeded in 9.98s, unchanged
scan failed with the expected size/hash mismatch in 1.67s. Fixed unchanged scan
succeeded in 10.20s (2590 discovered, 188 reads, 2507 searchable reuses); fixed
verify succeeded in 12.33s (2587 reads, 2507 searchable reuses). Baseline, fixed
unchanged and verify all returned revision
`5f4d4f531b1f6d9b5e730dd29415c323bb063d72855ecf0a1d11da0735844821`.
The original QA DB and pinned source were not modified. Independent review and
QA retest of the preserved original index remain the orchestrator's next gate.

Adjacent observation, not changed here: shebang-detected language (and `.txt`
detected as vimdoc) can differ from scanner preliminary filename language,
causing rereads despite non-racy stat metadata; equal-content facts still reuse.
The boundary regression explicitly expects the shebang reread. Unknown-language
and empty `.zzz` fixtures exercise actual stat reuse. No performance optimization
or general scanner language-cache fix is claimed.

The initial test attempt with default Go cache paths failed due read-only cache
permissions; the commands above use existing writable caches. Some tool invocations
printed `Failed to create stream fd: Operation not permitted`; Go builds/tests
using the explicit cache paths exited successfully as recorded.
