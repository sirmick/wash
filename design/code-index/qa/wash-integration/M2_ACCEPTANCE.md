# M2 acceptance

Accepted: the local Wash Source graph implementation, native navigation and scoped agent/reviewer integration. Tested product commit **4367db9e2480d5f79bd1cad2ca4350dca749994f**, tree `305e97145223aea53609d3a2c4b1d6ec1973bade`. Subsequent acceptance commits add reports and generated plan/QA records, without changing the tested runtime. Independent functional QA is committed at `6faaac14f21bdfc04b04a5fc8fb99ed425fdc649` with driver `371299cd81dcbc6860eab7c9b81f58780a8cb96d`.

## Accepted behavior

- Source graph supplies explicit indexing, overview, Inspect, search, relationships, bounded history, status and native Open through the shared core. Successful results for all eight operations compare exactly across attached CLI, MCP and raw UI transport, including integer metadata.
- Native directories open Files; indexed text/symbols open Edit with verified UTF-16 caret; images render on first open. Stale files open without claiming the old caret. Missing targets, unsupported raw-byte native paths and historical selectors have explicit outcomes.
- Jobs survive window close and reconnect. New windows discover their owned running job and can cancel it without replaying the mutation. Prepublication cancellation preserves the prior revision; terminal success wins over late cancellation. Worker/service failure yields an explicit unknown outcome rather than invented rollback.
- Live agentd supplies per-session Source capabilities in the actual checkout/worktree. Reviewers have six read operations, with independent enforcement of mutation restrictions and owner deny policy. Worktrees, jobs and capabilities stay scoped; stop/revoke/resume rotates access. These tests use deterministic ACP fixtures and actual router/service/worker processes, without paid providers.
- Main Wash remains on Go1.25.10, codeindex on its independent Go1.26.8 module. Final production multicall and worker cross-builds pass for Linux amd64, arm64 and riscv64 with CGO disabled. Actual Source manifest contains the freshly built 43,446-byte frontend.

## Evidence

[Final functional report](FINAL_REPORT.md) and [hashed evidence manifest](FINAL_EVIDENCE.json) describe every executed case, command and qualification. Root independently checked all 178 recorded file hashes and all 11 final command outcomes. The three final-QA defects—agent startup dispatch, image startup target retention and new-window job recovery—were reproduced, repaired, independently reviewed and passed preserved live regressions. Their original failures remain recorded in the batch reports and runtime artifacts.

[Final build report](FINAL_BUILD_REPORT.md), [artifact metadata](FINAL_BUILD_ARTIFACTS.json) and [manifest checks](FINAL_BUILD_SMOKE.json) retain the six final production target builds. Earlier independently reviewed full package/staging evidence remains in [SOURCEGRAPH_BUILD.md](../../../../packaging/SOURCEGRAPH_BUILD.md). Final production binaries and logs are under `/tmp/wash-source-final-build`; functional test-enabled binaries and browser evidence are under `/home/mcloonan/wash/.wash/local/runtime/5167266c1d34edbe196bfe4439c48187/final-4367db9e`.

## Limits retained at acceptance

Only amd64 executes natively here; ARM64/RISC-V evidence is cross-build only. No native package installation, VM/Docker boot, remote-host end-to-end test, 24-hour soak or paid inference is claimed. Native editor ownership uses a real Places-owned editor plus supplied agent-owner refusal tests. Token expiry and postcommit loss use injected-clock/barrier tests; live crashes were tested before publication. Wrong-root errors have the same code and retryability but different adapter-boundary explanation text; successful operation results and shared invalid-limit errors compare exactly.

The M1 full-fact memory limitation and heuristic/unsupported resolution disclosures remain. M1 indexes, corpus pins and reports are preserved; this milestone does not claim a repeat full-corpus run. No changes were pushed, installed system-wide or used to restart the owner's installed Wash.
