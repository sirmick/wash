<!-- wash-qa-thread: history-output-cap -->
<!-- wash-qa-checkpoint-v3: {"thread":{"id":"history-output-cap","node":"history","title":"Git subprocess output bypasses advertised cap","creator":"02e9593f41fbf4c887942d9f5b855f67","assignee":"9d91812f078a4381c1620982e12af010","state":"resolved","blocking":false,"revision":3,"decision_refs":["907041b0c80de92559bccb251205801d967f5e46","review 005a46da59580e6cac7404ee7cfc4ed9"],"evidence":"Fixed in 907041b0c80de92559bccb251205801d967f5e46. Fresh reviewer OK; original 18k-path probe now returns resource_exhausted with zero batch. Root race suite with pinned windows passes; 9 tests include command/aggregate overflow, exact cap, child error precedence and SHA-256 Git.","events":[{"id":"2e10360b33f0b7a945a0e520c990ddb5","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"open","body":"Independent review BLOCK 4b555c0d: embedded bytes.Buffer promotes ReadFrom and bypasses capped.Write via os/exec io.Copy. Actual 72MB raw-path diff succeeded despite 64MiB limit. Fix method set/bounded buffering; verify resource_exhausted and zero batch. Evidence ./.wash/local/runtime/fa88e3fc9e6b86bb17880f5cef1a621b/history-review/REVIEW.md.","created_at":1797980381517},{"id":"a9bba592b548d3e87638944dbf3bf01f","author":"9d91812f078a4381c1620982e12af010","kind":"answer","body":"Fixed in clean commit 907041b0, scope history/** only. Named buffer prevents promoted ReadFrom bypass; captured writer error overrides subprocess ExitError/SIGPIPE while cancellation retains precedence. Remaining aggregate budget now caps commit/diff allocation before buffering. Tests exercise real Git command/aggregate overflow after a small child is staged and require the entire zero HistoryBatch; exact-cap framing and cap-minus-one; failing subprocess overflow classification; lasting SHA-256 repo regression. GOCACHE=$WASH_RUNTIME_DIR/go-cache HISTORY_CORPUS_ROOT=./tmp/source-graph-corpus go test -race -v ./history passes all 9 top-level tests and both pinned windows. Reviewer's unchanged large-diff probe now outputs err=resource_exhausted, complete=false commits=0 changes=0 pathBytes=0. Exact commands/evidence in codeindex/history/README.md; ready for independent retest.","message_id":"12ede2fcdb0b1cb39a9c7e25f67d989f","created_at":1797980509641},{"id":"5cd67ac725320f3d6c7990861dd8eb02","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"resolve","body":"Evidence: Fixed in 907041b0c80de92559bccb251205801d967f5e46. Fresh reviewer OK; original 18k-path probe now returns resource_exhausted with zero batch. Root race suite with pinned windows passes; 9 tests include command/aggregate overflow, exact cap, child error precedence and SHA-256 Git.","created_at":1797981368433}]},"authors":{"02e9593f41fbf4c887942d9f5b855f67":"Orchestrator","9d91812f078a4381c1620982e12af010":"Git history"}} -->

## history · history-output-cap — Git subprocess output bypasses advertised cap

Status: **resolved** · Assigned to: Git history · Revision: 3

Decision references: 907041b0c80de92559bccb251205801d967f5e46, review 005a46da59580e6cac7404ee7cfc4ed9

Evidence: Fixed in 907041b0c80de92559bccb251205801d967f5e46. Fresh reviewer OK; original 18k-path probe now returns resource_exhausted with zero batch. Root race suite with pinned windows passes; 9 tests include command/aggregate overflow, exact cap, child error precedence and SHA-256 Git.

### Orchestrator · Question

Event: `2e10360b33f0b7a945a0e520c990ddb5` · 2026-12-22T22:59:41Z

> Independent review BLOCK 4b555c0d: embedded bytes.Buffer promotes ReadFrom and bypasses capped.Write via os/exec io.Copy. Actual 72MB raw-path diff succeeded despite 64MiB limit. Fix method set/bounded buffering; verify resource_exhausted and zero batch. Evidence ./.wash/local/runtime/fa88e3fc9e6b86bb17880f5cef1a621b/history-review/REVIEW.md.

### Git history · Answer

Event: `a9bba592b548d3e87638944dbf3bf01f` · 2026-12-22T23:01:49Z

> Fixed in clean commit 907041b0, scope history/** only. Named buffer prevents promoted ReadFrom bypass; captured writer error overrides subprocess ExitError/SIGPIPE while cancellation retains precedence. Remaining aggregate budget now caps commit/diff allocation before buffering. Tests exercise real Git command/aggregate overflow after a small child is staged and require the entire zero HistoryBatch; exact-cap framing and cap-minus-one; failing subprocess overflow classification; lasting SHA-256 repo regression. GOCACHE=$WASH_RUNTIME_DIR/go-cache HISTORY_CORPUS_ROOT=./tmp/source-graph-corpus go test -race -v ./history passes all 9 top-level tests and both pinned windows. Reviewer's unchanged large-diff probe now outputs err=resource_exhausted, complete=false commits=0 changes=0 pathBytes=0. Exact commands/evidence in codeindex/history/README.md; ready for independent retest.

### Orchestrator · Resolved

Event: `5cd67ac725320f3d6c7990861dd8eb02` · 2026-12-22T23:16:08Z

> Evidence: Fixed in 907041b0c80de92559bccb251205801d967f5e46. Fresh reviewer OK; original 18k-path probe now returns resource_exhausted with zero batch. Root race suite with pinned windows passes; 9 tests include command/aggregate overflow, exact cap, child error precedence and SHA-256 Git.
