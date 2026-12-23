# M2 functional QA — PASS within the recorded scope

Tested product **4367db9e2480d5f79bd1cad2ca4350dca749994f**, product tree `305e97145223aea53609d3a2c4b1d6ec1973bade`. Tested QA driver snapshot **371299cd81dcbc6860eab7c9b81f58780a8cb96d**. The managed QA merge differs from that product only under this QA directory. Milestone acceptance and release/build acceptance remain the orchestrator's decisions.

All three independently found integration blockers pass actual final live retests: agentd Source injection; first image Open/decode; reopened-window active-job discovery/cancel. Original failures on35c853ab and harness corrections remain in BATCH_01–03 and their runtime evidence. No product fixes were made by QA.

Runtime root: `/home/mcloonan/wash/.wash/local/runtime/5167266c1d34edbe196bfe4439c48187/final-4367db9e`. FINAL_EVIDENCE.json records file hashes, source/build provenance, commands, outcomes and limits. Large logs, browser traces, screenshots and binaries remain runtime-only. Short private temporary paths avoid Unix socket length limits; deterministic fixture sources and request drivers are committed here. Per-test source/config/process directories are disposable and may be removed by normal fixture teardown; retained query responses, scripts and cache/index paths describe them without claiming those source directories remain live.

## Build provenance

Fresh actual FE assets and multicall Wash were built with Go1.25.10; codeindex remains a separately built Go1.26.8 regular executable. Both builds disabled cgo and VCS stamping through the real Makefile. Supplied caches: `/tmp/codeindex-contract-modcache`, `/tmp/wash-m2-go-build`, `/tmp/wash-m2-pnpm-store`; `GOWORK=off`. No stale out directory was substituted. Root go.mod/go.sum are unchanged from accepted M1 `8085b786`.

| Artifact | Bytes | SHA256 |
|---|---:|---|
| out/wash | 44,499,128 | da877d12f35e2230117f2c9cba26cc9f390f11f651b5969518afda68718987b4 |
| out/codeindex | 26,820,770 | 28e03d40d812df71f149d99058bad61b0c2f7a5007a41076cd42fad9816463d6 |
| apps/sourcegraph/be/assets/index.js | 43,446 | 19f2af5476d27afe80a20da710c4899c16e17b13f67db878adc62ea4ae55ca99 |

Build command: `env GOMODCACHE=/tmp/codeindex-contract-modcache GOCACHE=/tmp/wash-m2-go-build GOWORK=off GOTOOLCHAIN=go1.25.10 npm_config_store_dir=/tmp/wash-m2-pnpm-store make -j4 TEST_APP=1 out/wash out/codeindex out/e2e/codex-acp`. Version/module settings and the exact artifact sizes/hashes are in runtime provenance.json. Packaging and updated architecture cross-builds belong to the build owner; no duplicate cross work was done.

## Executed acceptance

All final browser groups exited0: `blockers` (attached/native/jobs,3 tests); `affected` (baseline/crash/native-extra/reconnect/root-state,5 tests); `live-agent-final` (1 comprehensive test); `raw-path-final` (tightened exact path-byte assertion). They use real private routers, sourcegraphd, separate codeindex workers and Chromium on assigned ports12528–12536. No installed service was restarted.

| Cases | Final evidence and disposition |
|---|---|
| F01–02 build, eight operations, parity | PASS. Actual folder picker, explicit Build, readable overview, search snippets, Inspect and related UI. All8 successful attached CLI/MCP results compare exactly in Python, preserving int64 integers. Actual Source backend→browser WebSocket JSON captured before JavaScript decoding; all8 operation results compare exactly with attached CLI, including scan verify counters and source/stat metadata. Scan comparisons use verify=true to hold acquisition behavior constant. No fake Source responses. |
| F03 directories and selectors | PASS. `directory:"."` and descendant folder open actual Files with correct entries; empty/absolute/dot-dot/noncanonical selectors and symlink escape rejected. |
| F04–05 native file/symbol/image | PASS. Actual matching LF and CRLF/non-BMP source opens Edit Ln3Col9, with independent byte-offset/content hash assertions. Baseline main opens Ln4Col1. Image thumbnail and decoded naturalWidth are required BEFORE repeat Open. Repeated opens reuse compatible destination. Unknown binary is unsupported; extensionless indexed text and newline filename open actual Edit. |
| Owned editor | PASS actual Places-group ownership: Source spawns a second unowned editor without stealing first editor's group/document. Agent-owned refusal additionally passes supplied SDK regression; actual AI-owned editor is not independently claimed. |
| F06 stale/missing | PASS. Changed file returns opened_stale, preserves indexed Range, actual cmd.open_file omits line/col, visible new document caret is Ln1Col1. Deleted file returns missing_target. |
| F07 historical/raw paths | PASS. InvalidUTF8 filename's exact base64 tag and indexed excerpt verified; native Open explicitly unsupported. Exact Git blob Inspect remains historical after live edit; History UI hides Open. Invalid historical Open selector rejected without current substitution. |
| F08 host context | PASS standalone Open host_unavailable; real attached CLI/MCP/UI Open use actual router host. Wrong/disconnected display/context, invalid encoded spans and malformed content positioning have supplied regression coverage, not independent browser claims. |
| F09 jobs/reconnect | PASS. Stop only verified private worker before scan, prove prior publication unchanged, accept running job, close/reopen window and discover same job, actual Cancel job becomes available. Full browser reload and actual WebSocket disconnect reconnect to the same running job; resume worker and observe completion. |
| F10–12 cancel/death/admission | PASS live prepublication cancel retains prior revision; cancel after success retains success; competing writer returns busy plus correct active ID. Kill verified private worker or private service with pending job: nonretryable io_failure/unknown outcome, intact prior revision, no replay; service restart recovers durable job metadata. Deterministic postcommit/cancel/lost-response boundaries are covered by supplied hooks, not timing claims from browser. |
| F13 actual sessions/worktrees/reviewer | PASS. Live ordinary session plus actual managed implementer/reviewer in separate Git worktrees. Distinct root/binding/index; writer-only edit searchable only in writer checkout. Reviewer lists exactly6 reads, CLI/MCP reads agree, full DB/WAL byte hashes unchanged across reads and rejected writes. Direct scan/gc/open/enrich/forged root/index/role/binding rejected; another owner's job-get/cancel rejected. Generic foreign MCP is absent; actual ACP foreign read permission returns deny. Explicit owner deny blocks ordinary scan; allow restores access. Stop revokes old child token; resume produces new capability, preserves reviewer root, keeps6 tools and rejects old token. |
| F14 pagination/raw/security | PASS complete UI paging40→65, stale page refused after refresh without mixing prior40, explicit reload→66, filter changes, root switch clears inspection, browser restore retains root/query/selection. Full raw wire int64 values match Python CLI parsing. Browser-visible credentials absent, index/native context stripped. Invalid search limit has identical full typed error across UI/CLI; wrong-root boundary explanation difference is recorded below. |

The live probe is a deterministic ACP adapter and private mode0600 Unix-socket controller. It executes only actual injected wash_source/wash_workspace children. Tokens remain in controller memory, never argv or evidence; outputs are redacted. Workspace calls create only private fake-provider test members; no inference/provider or foreign MCP executable is invoked. The no-Source-UI attached CLI test uses live agentd-issued child credentials and actual session cwd, not copied service grants or terminal auto-attachment.

## Provided final regressions, separately labeled

All exited0 on final product: Source window/backend service, Image Viewer, SDK and router packages with actual CODEINDEX_TEST_WORKER; scoped agentd Source/Reviewer/launch tests; scoped codeindex hostclient/worker/hostproto/engine cancellation and timeout tests. Exact argv/results appear in FINAL_EVIDENCE.json. Source FE18 tests passed; frontend typecheck and generated schema freshness passed. Python AST parse and git diff --check passed.

These tests supply deterministic internal deadlines, blocked SDK writes, response-kind limits, true before/after commit barriers, expired service-grant clock behavior, bounded metadata/worker admission, invalid native context/span and direct agent-owned editor rejection. The live browser tests complement them; they are not interchangeable evidence. No full M1 corpus or parser regression run was repeated.

## Exact qualifications and retained failures

* Wrong-root CLI and UI both return invalid_argument, retryable=false, but explanation text differs: CLI `supplied root/index differs from attached binding`; UI `root differs from binding`. This adapter-boundary message difference is not normalized away or called literal error equality. Shared invalid-limit errors and all8 successful operation results do compare exactly.
* Actual24-hour wall-clock token expiry was not waited out. Expiry coverage uses the supplied injected-clock integration test. Actual stop/revoke/resume and old-token denial are independently executed.
* Live crash evidence stops work before publication. Postpublication response-loss and cancellation outcome correctness use supplied deterministic hooks. Browser cancellation checks revision preservation, while deeper fact/export invariants come from supplied engine tests.
* The initial managed-fixture attempts hit existing workspace prerequisites (review_of requires an implementer and clean recorded result). Final fixture follows the real workflow: assignment baseline recorded by its injected workspace MCP before launching reviewer. These were harness setup failures, not Source defects.
* Sequential nonverify scan counts differed2→1 as the stat cache warmed; equivalent verify scans compare all result fields. Early alias-based sandbox/native Open attempts did not establish successful navigation; final managed/native host test uses a real short, unaliased temp root. No alias-native interoperability guarantee is added.
* Early control messages sent directly to background agentd lacked sender attestation and were correctly ignored; final lifecycle tests route through the real AI backend. A string ACP request ID was rejected by the existing adapter codec; final fixture uses numeric IDs. All failed attempts remain separately labeled in runtime logs.
* Earlier35c image/agent/window-rejoin failures and QA selector/path/fixture errors remain preserved in batch reports. Final Source JS is43,446 bytes; the old42,110-byte asset was not reused.
* No native ARM64/RISC-V execution, remote-host end-to-end test, 24-hour soak, paid inference, installed-Wash mutation, owner-source mutation or M1-index mutation is claimed. Build owner supplies final cross-build/packaging evidence.

Resident QA is ready for targeted retests if the reviewed product changes. The orchestrator owns thread resolution and final milestone acceptance.
