# Final-candidate case preparation

Supplement to frozen PLAN.md; no previous prep/evidence files changed. Prepared after root checkpoint message `e46cdebdd861f5ca628ce33674e13044`. No integrated test run is authorized yet. Root reports its UI checkpoint `6220e2cb` passed build/search/readable main/related/native Edit line4col1; that is attributed root evidence, not this resident's execution or full M2 acceptance.

## Exact sources inspected

Read with `git show`, without merging product changes into QA checkout:

* `ee740d41:design/code-index/WASH_INTEGRATION.md`: frozen contract; generated SDK/HTTP structs in `codeindex/cmd/gencontract/transport.go.txt`.
* `c9d35fc6`: accepted native integration; `apps/sourcegraphd/be/native.go`, router native tests and registered handlers.
* `e1a2b2ed:apps/agentd/be/source{,_integration_test}.go`: live hosted injection, actual child MCP and provider-free ACP lifecycle fixture. Later `0959911d:apps/agentd/be/source.go` delegates executable resolution to shared sourceclient.
* `61ddbd6c:codeindex/hostclient/timeout_test.go`: proposed polling-timeout regression cases; `2eab6a6f` raw SDK cancellation/kind-bound correction inventory. These are implementation commits awaiting root integration/review, not independently accepted here.

Runtime dependencies now have known supplied caches: `GOMODCACHE=/tmp/codeindex-contract-modcache`, `GOCACHE=/tmp/wash-index-research/cache`, `GOWORK=off`. Root is preparing Go1.25 and pnpm assets privately. Earlier readonly-default-cache failures are environment setup, not product blockers. Preserve exact binary/build provenance at final execution; do not reuse the prior M1 binary for M2 results.

## Prioritized execution cases

| ID | Concrete exercise | Required observation |
|---|---|---|
| F01 | Start private router + app/service and real sibling `codeindex`; select fixture folder; status before Build | Genuine registry IDs `com.wash.sourcegraph` / `com.wash.sourcegraphd`; no implicit scan; real executable, not multicall symlink; root Go deps unchanged |
| F02 | Build; overview; search `M2Needle`; select a node; related; cached history; status | Compare full eight-operation results/errors with standalone CLI and same-bound attached CLI/MCP; node selection inspects without native open. Native `open` parity uses attached adapters, standalone expects host_unavailable |
| F03 | `open {directory:"."}` then `folder with spaces`; reject empty, absolute, dot-dot, alias, ID+directory | Actual Files window shows requested directory; explicit selector errors; repeat uses compatible destination, preserves Places/AI ownership |
| F04 | Open matching source definition and text; image; extensionless indexed text; unknown binary | Actual Edit document/caret, registered Imageview visible pixels, text fallback; unknown binary unsupported; correlate router acknowledgement with UI observation |
| F05 | Matching Unicode/CRLF source with non-BMP characters before target byte offset | Verify exact indexed span and live hash; compute independent one-based UTF16 caret from prefix. Include invalid UTF8 contents and interior UTF8 offset: qualified limitation, no false exact caret |
| F06 | Edit live bytes without scan; open old location; then delete file | opened_stale and no old caret claim; missing_target after deletion. Preserve original indexed Range/hash in result; Inspect remains indexed evidence |
| F07 | Inspect newline/invalidUTF8 filenames; Open whitespace/newline/raw-byte target; history/component nodes; symlink escape | Lossless tagged bytes end-to-end; invalidUTF8 native path may explicitly unsupported before launch; historical contents never silently replaced by current; non-location IDs explicit failure |
| F08 | Missing/wrong/disconnected native context; terminate private destination; repeat | host_unavailable/refusal/unknown acknowledgement correctly surfaced, no random terminal borrowed; exact destination count and reuse after recovery |
| F09 | Start demonstrably active scan, close Source window, reopen/reconnect | Same owned job and eventual publication; unsubscribe does not cancel; no replay or second writer. Capture job IDs, sequence, snapshot and published revision |
| F10 | Cancel before commit; cancel after commit; process loss after commit before response | Before: prior full facts/revision intact. After: success or explicit unknown outcome, never false rollback/canceled. Require controlled barriers from existing private tests for deterministic boundary; browser timing alone insufficient |
| F11 | Internal poll deadline and explicit CLI/MCP cancellation | Internal timeout reports nonretryable unknown outcome without replay; explicit interrupt attempts owned cancellation. Run named correction tests plus actual attached subprocess evidence |
| F12 | Concurrent scan/history writers; unauthorized cancellation; service restart | busy with active job metadata, no authority transfer; interrupted durable record outcome_unknown, existing index usable. Only isolated service/router processes may be stopped |
| F13 | Two real managed worktrees; ordinary/reviewer session; resume | Actual session cwd, distinct DB/root binding; six reviewer tools; forbidden scan/open/enrich/root/index/role rejected; generic external MCP absent; old child token revoked and new one works |
| F14 | UI bus/raw SDK/HTTP proxy data fidelity; pagination during refresh/history publication | Same large integers/tagged bytes/errors; stale_revision/current_revision preserved; no mixed pages, no filter/cursor reuse; 16MiB bound returns error, not truncated successful payload |

Use existing native and service tests for malformed ranges, protocol limits, resource expiry and deterministic failure boundaries, then actual browser cases for native windows/caret. Record which layer each assertion exercises. No mock HostOpener or synthetic Source response counts as actual native acceptance. Do not rerun full M1 corpus ingestion.

## Attached CLI without a Source UI

The existing provisioning route is sufficient in design: live agentd issues `source_binding_provision` over Raw SDK, validates the returned binding/HTTP handshake, and injects `wash_source` into ACP `session/new` / `session/load`. That injected command is real `codeindex serve --mcp --host wash`. Its environment contains `WASH_SOURCE_SOCKET`, `WASH_SOURCE_TOKEN`, `WASH_SOURCE_BINDING`; these refer to agentd's revocable child proxy. Service grant credentials stay private in agentd.

New QA-only `acp_attached_probe.py` is a provider-free ACP adapter fixture. Configure an isolated agent adapter to execute `python3 /absolute/QA/path/acp_attached_probe.py`, with `WASH_RUNTIME_DIR` and `M2_ACP_PROBE_DIR=$WASH_RUNTIME_DIR/attached-probe`. Start a real ordinary or reviewer session in the private worktree using agentd's existing session API. During new/load it uses ONLY the actual injected child environment to execute real `codeindex status --host wash`, checks the actual session root, and writes mode0600 redacted evidence. It never creates grants, copies service credentials, performs a scan, or fabricates a query result. It remains alive speaking ACP so agentd's hosted connection remains live. No Source window is required for this status case; the private router and live agentd/service are still required.

For complete CLI/MCP/app parity, extend this fixture after final candidate is named to call explicitly authorized operations against the same live binding. Capture credentials only in process memory, never argv/reports. Use ordinary session for Open/Scan; reviewer for the six reads and rejected writes. Control-provisioning directly from a test pretending to be agentd would not satisfy actual-session acceptance.

**Availability boundary:** no final integrated candidate or candidate-specific isolated adapter config has yet been supplied to this resident. Therefore fixture is syntax/handshake checked only; actual injected CLI status is unexecuted. Existing agent tests establish a concrete analogous injection seam but use a pipe-router attestation fixture, not a live router/browser. If actual session launch fails to inject `wash_source`, report exact `sourceUnavailable`, missing sibling executable/schema/SDK failure or policy denial, rather than substitute service credentials. Generic shell/terminal auto-attachment is not promised or tested.

## Prep validation

Python AST parse, ACP initialize, missing-injected-bridge fail-closed check and `git diff --check` passed. Evidence: `/home/mcloonan/wash/.wash/local/runtime/5167266c1d34edbe196bfe4439c48187/final-case-prep/checks.json` (fixture hash and exact responses). Native/worker/service/provider code was not run. Previous prep commit and runtime M1 evidence are preserved. Final candidate availability will trigger fresh provenance, build checks and integrated execution; this supplement claims no M2 PASS.
