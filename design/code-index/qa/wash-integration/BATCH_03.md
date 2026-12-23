# Integrated QA batch 3 — bounded remaining-native and reconnect checks

Exact tested product is still `35c853ab27989f2c1892e67b4ef2264e7590ceb7`, using unchanged fresh batch1 Wash/worker artifacts. This batch does not include or retest the proposed agent/image/UI recovery fixes. No product files changed; no known attached/image failure was rerun.

Runtime evidence base: `/home/mcloonan/wash/.wash/local/runtime/5167266c1d34edbe196bfe4439c48187/final-35c853ab`. Invocation from managed checkout: `env M2_RUN=RUN WASH_E2E_MULTICALL=1 TMPDIR=/tmp/m2qa516 pnpm --dir e2e exec playwright test -c ../design/code-index/qa/wash-integration/playwright.config.ts SPEC`.

## Native extra: PASS

`RUN=native-extra-2 SPEC=native-extra.spec.ts`, exit0; assigned port12534, real router/service/worker/Edit/Files:

* LF source with non-BMP emoji and accented text before `func main` opens actual Edit at **Ln3 Col9**. Independent fixture byte-offset and SHA256 assertions match real Inspect; this supplements earlier CRLF case.
* Bind first editor into a real Places group using its Files button. Native Open of extensionless README spawns a second unowned editor; first editor remains on main source. Repeated subsequent Source opens reuse the second editor. This independently proves **Places-group ownership**, not an actual agent-owned editor; direct agent-owner refusal remains covered by the supplied SDK regression.
* Change main.go bytes after indexing, then Open its original definition. Result is opened_stale with original indexed Range preserved. Capture actual second editor's cmd.open_file message: no line/col fields, and actual visible caret defaults to Ln1 Col1 in the changed document. Exact old position is not claimed.
* Explicit history enrichment over the private Git fixture; real Inspect with HistoricalSource returns exact original Git blob bytes despite changed live file. UI History → Inspect after displays original M2Needle text and hides Open in Wash. Forged historical Open selector returns invalid_argument, so current-file substitution is not silently offered.
* Standalone real codeindex Open against same private cache returns exit1, host_unavailable. CLI stdout/stderr captured in requests.json.
* Native newline filename Open displays exact expected contents in second editor; total editor count remains2.

Evidence: `browser-native-extra-2/native-extra-LF-caret-Plac-f8261-le-and-historical-locations/{requests.json,native-history-stale.png,router.log}` and command stdout/stderr. Initial native-extra-1 reached caret/ownership/stale assertions, then QA attempted History behind an overlapping editor; corrected test raises Source via its actual taskbar button before interacting. This was harness occlusion, not product navigation failure.

## Actual WebSocket reconnect: PASS

`RUN=reconnect-2 SPEC=reconnect.spec.ts`, exit0; assigned port12535. Wrap the page's real WebSocket constructor only to retain handles; do not replace responses or transport. Close the actual open socket with browser-allowed4000 code. Router log proves a new shell connection after the recorded cursor. During this interruption, the verified private worker is SIGSTOPped before a submitted scan; prior revision is independently checked through real standalone status. After reconnect the existing Source window shows the same running job and actual job-get returns the same ID. Resume only that worker; the job succeeds and revision advances. Concurrent second scan while paused reports busy and the original active_job_id. No provider calls or production process restart.

Evidence: `browser-reconnect-2/reconnect-actual-websocket-7c575-g-Source-job-without-replay/{jobs.json,websocket-rejoined.png,router.log}`. Initial reconnect-1 used close code1001, which browser JavaScript forbids; it failed before disconnect. Corrected4000 run is authoritative. No automatic second scan was observed; the same accepted mutation reached its one terminal success. This is distinct from the prior full-page reload test.

## Outstanding acceptance

Three reported blockers remain open pending reviewed integrated retest: live agentd Source injection; first image Open rendering; reopened Source window active-job discovery/cancel. Actual ordinary/reviewer sessions, full live MCP/attached CLI parity, revoke/resume/expiry/approval behavior remain gated by agent fix (provided regressions already run). Actual agent-owned editor, malformed UTF8 content/inside-byte-offset positioning and disconnected native display use supplied native regressions, not independent browser claims. Remote-host execution and architecture cross-build/package validation remain separate owner/build gates. Do not interpret this bounded passing batch as overall M2 acceptance.
