# M2 resident functional acceptance preparation

Prepared against `8085b7861e09e6e07093577919eadcff4073c937`. This is a plan and private-fixture smoke, **not M2 acceptance**. M1 reports and eight preserved indexes remain untouched. Authority: project `instructions/SWARM.md` and DESIGN.md “Wash and agent integration” / “Native file navigation”. No paid provider, installed router restart, owner checkout mutation, or product edits.

## Acceptance matrix

All rows await an integrated, reviewed candidate. Record candidate/tree/module/binary and frontend hashes, requests, complete responses, command exits, router logs, browser traces, source bytes, root/revision and assertions. A successful click or nonempty response alone is insufficient.

| Gate | Exercise and required evidence |
|---|---|
| Eight operations | UI overview/inspect/search/related/history/status/scan/open invoke shared operations. Capture requests and compare same revision/parameters with real CLI and MCP. Preserve ordering, IDs, spans, scores, coverage, truncation and errors; normalize only documented transport/job timing fields. Explain absent/deferred; no inference. |
| Folder/build/query | Select private fixture using real picker, build, inspect progress/status/diagnostics, search `M2Needle`, verify source bytes/hash and line. Refresh edited/deleted private files, verify; no automatic refresh on reads. Distinguish unindexed/empty/error. |
| Graph selection | Selecting a node invokes Inspect and displays its exact excerpt/provenance; no native window opens. Explicit path/Open performs navigation. Related does not promote candidate edges to confirmed calls. |
| Directory Open | Directory location routes to Files on correct host/root/path. Repeat Open and record window reuse behavior; no duplicate private file manager. |
| Text/symbol Open | Source text routes to Edit, symbol to defining file at line/column. `M2Needle` starts at line 4; verify actual caret/selection as well as emitted payload. Repeat Open and inspect reuse. |
| Image Open | Metadata-only `pixel.png` dispatches normal image handler. Check visible content and actual target; image need not appear in text search. |
| Stale/missing/no host | Change bytes after scan: stale location is disclosed, old span not claimed exact. Delete target: missing-target response. Unattached CLI/MCP Open: host-unavailable, read queries still usable. Preserve exact typed state/error distinctions. |
| Root/revision/raw paths | Wrong root rejected; obsolete pagination revision rejected after publication; no mixed answers. Spaces, colon, Unicode text, newline and invalid-UTF8 path round-trip losslessly or explicitly reject unsupported host navigation. Never silently change target. Test root escape and remote host identity; remote end-to-end remains blocked without isolated remote fixture. |
| Jobs | Concurrent scan joins/reports existing writer. Cancel a demonstrably active job and compare previous published facts/revision. Close window detaches while job completes; reopen and browser reconnect recover snapshot/job identity without duplicate writer. Separate router-process restart behavior from browser reconnect. Record completion/cancel races honestly; tiny scan finishing first does not prove cancellation. |
| Session worktree | Two actual Git worktrees sharing `.git` use distinct root identities and indexes. Agent session pointed at sibling sees `WorktreeOnly`, not primary `M2Needle`. Inspect captured session configuration and actual bridge responses; remote URL equality must not merge roots. |
| Reviewer bridge | Actual restricted reviewer session can call only agreed read surface; list tools, call every allowed tool, reject scan/gc/history-enrich and root substitution, compare full persisted facts before/after. Keep external MCP restriction intact. Open is explicit host action, not silently added to reviewer reads; exact capability decision awaits contract. Fake ACP may drive transport but must call real index bridge, never synthesize query success. |
| History/parity | Explicit history enrichment only on authorized path; read-only history cannot mutate. Compare exact Git blob excerpts from private fixture, distinguish historical inspection from current-file Open. CLI/MCP/app share typed errors as well as facts. |

## Existing reusable coverage and gaps

* `e2e/fixtures/router.ts`: `startRouter({port, fmRoot, fmSeed, apps, extraEnv})`, `controlRequest`, `sendAppMsg`, `stopRouter`. It stages binaries in a private temp directory, isolates XDG config/state, uses loopback HTTP/no-auth, and tears down only descendants found under its apps directory. Use `TMPDIR=$WASH_RUNTIME_DIR/tmp`; reserve ports 12528–12543, one worker, explicit `port`, no ephemeral default. Inspect teardown/log persistence before launch. Do not use the global-setup suggestion to broadly `pkill` Wash processes.
* `e2e/tests/places.spec.ts`, `commander-places.spec.ts`: desktop tint/bond/close/reopen/navigation patterns. `internal/places/places_test.go`: concurrent opens converge, double-click reuse, failed-spawn cleanup, sender membership, ShowFrom line/col round-trip. These do not yet test Source graph membership or nativeOpen.
* `internal/runner/launch/open.go` supplies manifest/directory dispatch; its tests cover URL/path discrimination, browser argv, extensionless dispatch, not the new attached host context. `apps/edit/be/app.go` emits `cmd.open_file` with Path/Line/Col. Existing edit specs offer content checks, not M2 caret evidence.
* `apps/agentd/be/workspace_capability_test.go`: reviewer adapter metadata/resume and host denial of writes/terminal/configuration/yolo bypass. `adapters_config_test.go`: OpenCode restrictions and MCP conversion. `workspace_test.go`: MCP auth/reserved name and rejected removed tools. `internal/workspacemcp/protocol_test.go`: initialization/discovery/role restrictions. These are preexisting guardrails, not proof of a source-index bridge.
* `e2e/fixtures/agents.ts`, `acp-fake/`, `agent-workspace.spec.ts`, `agent-workspace-plan.spec.ts`: deterministic session/workspace scaffolding. Build fake as `out/e2e/codex-acp`, prepend that directory to isolated router PATH, set fixture-specific fake switches explicitly. Never run live/shakedown provider specs. Extend fake only through product owner if source MCP invocation support is needed.
* `codeindex/mcpserver/history_controls_test.go`: real engine history controls and read-only rejection; retain M1 evidence rather than rerunning its whole suite.

## Build and launch recipe (pending prerequisites)

Work from `$WASH_WORKTREE_CODE`, with `GOWORK=off`; use private `GOCACHE=$WASH_RUNTIME_DIR/go-cache` and populated private `GOMODCACHE=$WASH_RUNTIME_DIR/go-mod`. Main module declares Go 1.25.0/toolchain 1.25.10; standalone codeindex declares 1.26.0/toolchain 1.26.8. Available `go version` is 1.26.8, node v22.23.3, pnpm 11.1.3. Do not stamp ambient VCS; record explicit commit/tree and `go version -m`.

```sh
# Build recipe only; not executed in prep (writes generated build assets).
cd "$WASH_WORKTREE_CODE"
pnpm install --frozen-lockfile
make TEST_APP=1 out/wash out/e2e/codex-acp
cd e2e
pnpm install --ignore-workspace --frozen-lockfile
pnpm exec playwright --version
```

`make` stages Vite FE dist into `apps/*/be/assets` and shell dist into `internal/shellassets/assets`; clean mainmodule Go builds/tests importing those packages fail until embeds exist. `out/wash` is multicall; `WASH_E2E_MULTICALL=1` tells router fixture to copy it and stage app-name symlinks. Standalone default instead requires `out/singlecall/wash-*`. The fixture requires router/session/about/test/term/fm/bulk/edit/launch/fswatch and unconditionally stages service helpers; use the real Makefile graph rather than dummy embed files. Build-time generated files outside assigned QA paths require build-owner coordination under this assignment's ownership limit.

The exact router argv used by fixture is `wash-router --listen 127.0.0.1:PORT --no-auth --http --apps-dir PRIVATE_APPS --control-socket PRIVATE_SOCKET --screenshot-dir PRIVATE_SCREENSHOTS`. It must come from this checkout's build, not installed Wash. Its `APP_BINS` has no Source graph entry at inspected commit: product owner must add it before integration launch. Native C++ compositor is not needed for browser Files/Edit/Imageview tests.

For the owned future Playwright config, import existing router helpers, set testDir to this QA directory, workers=1/retries=0, trace retain-on-failure, screenshot only-on-failure, outputDir under runtime, and call startRouter with explicit assigned port. Then run `WASH_E2E_MULTICALL=1 TMPDIR="$WASH_RUNTIME_DIR/tmp" pnpm --dir e2e exec playwright test -c ../design/code-index/qa/wash-integration/playwright.config.ts`. **Config/spec do not exist yet**: bind selectors/envelope/host capability/job subscriptions only after contract lands. Existing stock specs must be adapted to explicit ports before running here.

## Observed prerequisites and preparation checks

No `out/`, root `node_modules/`, or `e2e/node_modules/` in checkout. Chromium/headless-shell 1223 and ffmpeg1011 directories exist under `/home/mcloonan/.cache/ms-playwright`; installed Playwright revision compatibility and browser launch have not been checked. Pnpm store exists at `/home/mcloonan/.local/share/pnpm/store`; completeness unknown. Default Go module cache lacks pinned gotreesitter/modernc SQLite; default build cache is read-only. Network downloads were not attempted. Prefer dependency staging coordinated by build owner; do not assume caches are sufficient.

`prepare.py NAME [--binary PATH]` creates fresh private source + real sibling worktree, refuses reused run paths, records byte/base64 filename/hash inventory and exact command output. With a real binary it checks scan, status, nonempty search and inspect. This is independent of unchosen app/host contracts; no mock query results. Use separate indexes per worktree at integrated acceptance. Add cancellation workload only once job contract exposes a reliable running boundary.

Executed: `python3 design/code-index/qa/wash-integration/prepare.py prep-01 --binary /home/mcloonan/wash/tmp/source-graph-release/a8d5c42a/codeindex-linux-amd64` passed eight subprocesses (four Git, four real CLI), with real nonempty search and Inspect. Binary SHA is recorded in PREP_EVIDENCE.json and matches preserved M1 amd64 release. No M1 DB was opened. Raw paths and image were scanned; native Open was not tested.

Attempted fresh codeindex build failed before compilation: read-only default build cache, then missing module cache dependencies. Attempted `GOCACHE="$WASH_RUNTIME_DIR/go-cache" GOMODCACHE="$WASH_RUNTIME_DIR/go-mod" GOWORK=off GOPROXY=off go test -count=1 ./internal/places ./internal/workspacemcp`: Places blocked on missing x/sys; workspacemcp passed in 0.005s (combined command exit 1). Python bytecode compilation and `git diff --check` passed. No browser, session bridge, job lifecycle, app parity or new nativeOpen gate executed. All remain pending integrated candidate/build.

Runtime evidence root: `/home/mcloonan/wash/.wash/local/runtime/5167266c1d34edbe196bfe4439c48187`. Build failures under `m2-prep/`; fixture/CLI logs under `prep-01/`. PREP_EVIDENCE.json hashes these files for review; runtime files/indexes remain uncommitted.
