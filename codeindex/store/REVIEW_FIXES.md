# Storage review corrections

Review inputs: `/home/mcloonan/wash/.wash/local/runtime/b3bf412a6dde01fbdb5bfb5d09effe20/storage-review.md`
and `storage-review-followup.md`. Shared model/go.mod/go.sum remain unchanged.

Before editing, both original external probes ran against 5b656fc6 in this
worktree. All six failures reproduced exactly: missing neighboring line,
searchable source accepted without chunks, missing blob marked complete, host
rebinding accepted, final-callback cancellation marked complete, unknown
disposition published. Four unquoted punctuation searches returned invalid_argument.

After correction, `/tmp/storage-review-after.go` uses canonical definition IDs
and supplies complete chunks after first verifying that their absence is rejected;
it restores the original host before the independent disposition probe. Output:

```
searchable source with no chunks rejected: invalid_argument: searchable source has incomplete chunk coverage
context1 excerpt="before\nselected tail\nafter\n" (expected includes after line)
valid searchable source with full chunks; hits=1
missing blob coverage: Complete=false MissingObjects=[aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa]
changed host Begin error=invalid_argument: root does not match index
cancel in final callback: Complete=false error=canceled: scan canceled
unknown disposition Put error=invalid_argument: invalid file kind, source, disposition or metadata
```

`/tmp/storage-followup-after.go` keeps the same synthetic 10,000-edge state and
20 sequential Snapshot+Status calls. The held-reader loop is reduced from 40 to
the configured eight-reader capacity; a separate regression verifies a ninth
reader waits/cancels while a writer still starts. Measurements are single-run
Go TotalAlloc deltas after GC, not RSS, retained heap or a corpus acceptance claim:

| Measurement | Original reproduced | Corrected final run |
|---|---:|---:|
| Total allocation, 20 calls | 193,037,960 B | 149,616 B |
| Allocation per call | 9,651,898 B | 7,480 B |
| Time, 20 calls | 367.56 ms | 1.62 ms |
| Held readers | 40 (unbounded pool) | 8 (bounded pool) |
| `/proc/self/fd` before/after holding readers | 9 / 87 | 11 / 25 |

FD baselines vary with runtime/environment. The enforced bounds are eight read
connections and one separately reserved write connection, not a promised absolute
process FD count. Earlier corrected measurement before the explicit Status live-
transaction check was 6,296 B/call; final measurement above includes that check.
All eight quoted/unquoted punctuation probe searches returned one hit and nil
error. Extra regressions cover literal embedded quotes, AND semantics, path-only
and name-only matching, and inspection of the resulting chunk ID.

Commands (from codeindex):

```
GOCACHE=$WASH_RUNTIME_DIR/go-build GOMODCACHE=$WASH_RUNTIME_DIR/go-mod \
  go test -race -mod=mod -modfile=/tmp/storage-test.mod ./scan ./store
GOCACHE=$WASH_RUNTIME_DIR/go-build GOMODCACHE=$WASH_RUNTIME_DIR/go-mod \
  go run -mod=mod -modfile=/tmp/storage-test.mod /tmp/storage-review-after.go
GOCACHE=$WASH_RUNTIME_DIR/go-build GOMODCACHE=$WASH_RUNTIME_DIR/go-mod \
  go run -mod=mod -modfile=/tmp/storage-test.mod /tmp/storage-followup-after.go
```

All exit zero. The environment intermittently reports its existing stream-fd
permission warnings. No new module requirements. Added named TestReviewed*
regressions cover enum/combinations, error diagnostics, chunk gaps/identities/
coordinates/sizes/duplicates, metadata text rejection, whole-line context and
budgets, missing blob evidence across merge, immutable root binding, cancellation,
I/O error classification, bounded-reader writer availability, and overview
errors/diagnostic deduplication. Additional tests prove Status/targeted Inspect
need not decode graph/history, search hits are inspectable, and legacy schema
migration preserves binding/source while invalidating old revisions.

Retained limits: Commit/Overview/Facts materialize all file facts; graph and
history operations still load their respective payloads, and Begin loads writer
payloads. Current Inspect is indexed by fact ID but retains one full source file.
Summary memory still scales with coverage/diagnostics. Scanner checks cancellation
between 64 KiB reads but cannot forcibly interrupt a blocked OS filesystem read.
The history model has no positive blob-availability witness, so merge conservatively
retains missing blob evidence until authoritative replacement. Source validation
and schema migration can reject formerly accepted invalid indexes; rebuild those.
No process-kill test, actual corpus memory acceptance or native ARM64/RISC-V64
execution is claimed by this follow-up. Independent re-review remains required.

## Navigation composition follow-up

The narrow authorized model extension adds optional InspectResult.Component and
Commit and changes Location to *Location/omitempty. Existing readable-text and
historical-selector model tests were adapted to pointer construction. Source
Search chunk-ID inspection was already covered by TestSearchHitCanBeInspected;
new tests exercise all 60 Overview components across two pages, History and
history-Search commit IDs, exact node payloads, omitted JSON locations for non-file
nodes, and removal after history replacement. Run `go test -race ... ./model
./scan ./store` for this follow-up. Open is implemented by the orchestrator's
adapter outside this checkout; its owner was notified to reject nil Location
before HostOpener, and that integration must be checked there.

The new assigned completion adds explicit non-file root mismatch, stale revision,
old-reader/new-publication scope, and file/definition/reference compatibility
regressions. API.md documents composable IDs, optional Location, and invalid_argument
for Open on a non-file node. The adapters member received this exact requirement
directly. This checkout still has no Open adapter, so adapter enforcement is an
integration check, not a claimed local test result.
