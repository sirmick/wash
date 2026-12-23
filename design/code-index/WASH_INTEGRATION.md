# M2 Wash integration contract — draft for freeze

Based on accepted M1 commit `8085b786`. The old “not started” status in DESIGN.md is superseded by M1 acceptance. This document proposes changes; it does not claim the service, UI, native bridge or tests below exist. Scope: eight existing operations, explicit refresh/history enrichment and native Open. No watcher, explanation, historical symbol graph, new service framework or parser dependency in Wash.

## Decisions and source of truth

Keep `codeindex/` as its independent Go 1.26 module. Wash stays Go 1.25 with unchanged module dependencies. Add `com.wash.sourced`, a singleton background SDK service, and `com.wash.source`, its window app. The service owns child workers and jobs; closing a Source window only removes a subscriber. Indexing survives window close, not machine shutdown. Durable index publication already belongs to the engine/store.

The eight domain operations remain `overview`, `inspect`, `search`, `related`, `history`, `status`, `scan`, `open`. `codeindex/model`, `cli.Execute`, `cli.Schema`, `cli.Error` and `mcpserver.New` remain authoritative for request validation, tool schemas, errors and facts. All new transports forward canonical JSON. Do not implement queries, FTS escaping, default values, ranking, graph inference or history ingestion in Wash or TypeScript. Operational job control is transport metadata, not a ninth source query.

Generate a checked-in schema/tool catalog and TypeScript declarations from model requests/results using a generator inside codeindex. Wash Go transport structs contain operation names and `json.RawMessage`, not hand-maintained copies of every model. A generation freshness check belongs to CI. A protocol version detects incompatible binaries; it is separate from the index revision and extraction versions.

## Observed seams

| Existing seam | Concrete integration |
|---|---|
| `apps/agentd/be/adapters.go`: hosted construction clears `h.mcp` for reviewers, then `workspaces.inject` runs | Add host-owned Source injection after clearing, with matching revoke on stop and fresh capability on resume. Keep generic external MCP discarded. |
| `apps/agentd/be/workspace.go`: `workspaceService.inject`, `serve`, `revoke` bind bearer tokens to live hosted objects | Follow this lifecycle for Source; use a separate endpoint/call type so Source errors are not flattened by workspace HTTP handling. |
| `workspace.go`: `workspaceService.spawn` passes `member.Cwd`; resume passes `m.Cwd` | Bind Source to that actual managed checkout, never workspace project root or a shared Git common directory. |
| `internal/workspacemcp/protocol.go`: `Serve` lists coordination tools and flattens errors; synchronous loop ignores notifications | Do not append Source semantics here or copy its cancellation behavior. Keep coordination intact. Reuse codeindex's official MCP SDK through a remote Operations implementation. |
| `apps/agentd/be/app.go`, `service.go`: background/singleton manifest, `onReady`, `OnTerminate`, `onInstanceGone` | Template for sourced service lifecycle, worker cleanup and subscriber removal. |
| `pkg/sdk/bus.go`: `HandleFrom`, `Call`, `EmitTo`; error envelope only has code/msg | Put full APIError inside successful transport envelopes; SDK errors describe transport failure only. Handlers must return quickly, scheduling workers outside bus dispatch. |
| `pkg/sdk/outbound.go`: `Conn.OpenPath`; `internal/runner/launch/open.go`: terminal-based `wash open` | Use native SDK context in the service. CLI terminal environment is not agentd's window context. OpenPath is fire-and-forget; root's native routing implementation must define acknowledgement. |
| `codeindex/engine/engine.go`: `Options.Host`, `Open`, `Scan`, `History`; `cli/dispatch.go`: `Execute`; `mcpserver/server.go`: `New` | Worker injects HostOpener callback and delegates all operations through Execute. |
| `web/lib/src/app-bus.ts`; `pkg/apps/registry`; `cmd/wash/imports_agentd.go`; `Makefile` | Use existing UI bus, registry/import and build patterns for Source; build codeindex separately. |

## Binding and policy

An authenticated binding contains `{binding_id, host_id, root, index, read_only, native_context}`. This is service state, not caller-supplied authority. Root is the cleaned absolute local checkout path; index is chosen by the service outside source trees. One index per host/checkout binding. Root.ID is returned by the engine and never accepted instead of a root path. Distinct worktrees have distinct bindings and databases even if they share Git objects/remotes. An absent index gives status indexed=false; binding or reading never scans.

For agents, mint a per-hosted-session Source token whose record references the live `hosted` object, its actual `cwd`, capability and connection. Revoke with hosted stop/replacement; check liveness on every call. Reserve the `wash_source` MCP name so configuration cannot impersonate it. The token/socket is injected only into the host-owned bridge. Do not permit model arguments to choose a root, index, socket, role or native context different from this record. A supplied root must equal the binding or yield invalid_argument. For UI, the backend creates a binding after an explicit folder selection; the browser receives an opaque ID. Authenticate the attested SDK sender and bind job access to that principal. Cross-host requests route to the source machine, never local paths with a remote label.

Reviewers receive exactly `source_overview`, `source_inspect`, `source_search`, `source_related`, `source_history`, `source_status`. History schema fixes enrich=false and the host independently rejects enrichment, scan and open even on forged calls. Apply the same read-only flag again in cli.Execute. No relaxation of generic external MCP restrictions, provider execution rules or workspace tool policy. Ordinary agents get all eight, but scan/enrichment/open remain explicit actions subject to host policy; enabling Source does not implicitly approve a mutation. Report policy denial as the existing `unsupported` APIError with a clear message. Keep provider enforcement/advisories truthful.

Observed gap to resolve in backend package: API.md says not to canonicalize checkout identity through symlinks, but Engine.New currently derives root ID/default DB from EvalSymlinks. Use lexical absolute binding for identity and resolved paths only for containment. Test alias/worktree behavior before declaring this contract satisfied.

## Minimal transport

Add `codeindex/worker` and a `codeindex serve --worker` mode. Worker and sourced communicate via private inherited stdin/stdout pipes, newline-delimited JSON, stderr for diagnostics. Start a worker with a fixed root/index/read-only binding, never a shell command. Use one long-lived worker per active binding; synchronize writes, correlate concurrent read requests and serialize writers. Bound idle workers and request sizes; reject oversized output explicitly, never truncate canonical JSON. A process-local writer slot is supplemented by the store's writer checks when standalone CLI accesses the same database.

Suggested v1 frames (field spellings are part of freeze):

```json
{"v":1,"type":"call","id":"r1","operation":"search","arguments":{"text":"launch","revision":"rev","limit":50}}
{"v":1,"type":"result","id":"r1","result":{}}
{"v":1,"type":"result","id":"r1","error":{"code":"stale_revision","message":"…","retryable":false,"current_revision":"new"}}
{"v":1,"type":"cancel","id":"r1"}
{"v":1,"type":"host_open","id":"r1","callback_id":"o1","location":{}}
{"v":1,"type":"host_result","callback_id":"o1","state":"opened"}
```

Exactly one result or error per terminal result frame. `result` is the unmodified operation result, including Meta; `{}` above is illustrative. Host result can instead contain full APIError. Handshake first exchanges `{v:1,type:"hello"}` and the generated API version; mismatch fails before any call. Callback ID is bound to the pending authorized open; reject unsolicited callbacks and paths outside the binding. Worker context cancellation must interrupt Git/scan and abort unpublished transactions. A cancel acknowledgement is not a successful source result.

Sourced exposes `source_call` on SDK bus:

```json
{"kind":"source_call","id":"ui1","binding_id":"b1","operation":"scan","arguments":{"verify":true}}
{"kind":"source_call_ok","id":"ui1","job":{"id":"j1","state":"running","operation":"scan"}}
{"kind":"source_job_get_ok","id":"ui2","job":{"id":"j1","state":"succeeded","result":{}}}
{"kind":"source_job_get_ok","id":"ui3","job":{"id":"j2","state":"failed","error":{"code":"not_indexed","message":"…","retryable":false}}}
```

Every accepted call returns a job immediately, including reads, so SDK dispatch remains responsive. The direct result/error examples above describe terminal job payloads returned by source_job_get; they are not a blocking bus-handler implementation. Bridge clients wait for completion and unwrap the same canonical result/error. Read jobs need only transient records; mutation jobs persist lifecycle metadata. Service emits targeted `source_job` events and offers `source_job_get` / `source_job_cancel` for reconnect and explicit cancellation. These are control-plane messages available to bridges, not separate graph operations. Full job record: `{id,binding_id,operation,state,sequence,started_at,finished_at?,progress?,result?,error?}`; state is queued/running/succeeded/failed/canceled. Progress is advisory; unknown totals stay unknown. A terminal success stores the exact result. IDs/times/progress are excluded from parity comparisons.

Persist small job metadata atomically in sourced's private state directory, retaining terminal records under a documented bounded policy. On service restart, queued/running records become failed with io_failure and an interrupted explanation; do not restart scans implicitly. Published SQLite remains usable. Window closure, unsubscribe or HTTP disconnect detaches a waiter and does not cancel a service job. Explicit UI Cancel or MCP cancellation maps to source_job_cancel for that caller's owned job. A waiting CLI uses the same control path; its explicit interrupt requests cancellation. Cancellation racing with commit returns the actual final state: never report canceled after successful publication. A second writer returns busy; include the active job in the transport metadata so clients may attach without creating another writer. Joining does not grant another caller cancellation authority.

For hosted MCP use codeindex's existing MCP server with a proxy Operations implementation that submits/waits through authenticated Source HTTP. Tools still block to their canonical result; the UI sees progress. Schema, errors and cancellation come from the same module. Source HTTP uses POST /source/call with `{binding_id,operation,arguments}`, GET /source/jobs/{id} and POST /source/jobs/{id}/cancel on a private Unix socket. Authorization comes from the token/session mapping; binding_id only selects an already-authorized record. Polling here is bounded client transport behavior, with disconnect detaching a waiter. Terminal replies must preserve `{result:…}` / `{error:APIError}`; do not reuse workspace's string-error wrapper. Standalone CLI defaults to its existing local engine, and an explicit host binding selects the same proxy path. A CLI without valid native context returns host_unavailable for Open; never borrow a random terminal.

## Shared directory Open and native navigation

Choose a minimal shared selector, not new directory inventory or invented fact IDs. Extend OpenRequest with optional `directory *Path`; exactly one of ID or directory is required. Directory accepts a canonical nonempty root-relative Path (including tagged bytes), no absolute path or dot/dot-dot. Root-directory navigation is deliberately deferred rather than overloading empty Path. Add optional Location.kind (`file` or `directory`, absent means file) so HostOpener can validate the intended target type. Directory Open takes a current snapshot, verifies the revision, returns Meta and Location with no invented content hash/range. It does not claim the scanner inventoried that directory. CLI exposes `open --directory PATH` plus JSON for tagged bytes; MCP/UI use the identical field. No frontend-only file/path operation. The UI may construct ancestor links from returned raw paths, preserving bytes, but may not invent filesystem existence.

ID Open continues to resolve through Inspect. Components/commits without Location return invalid_argument and never launch a host app. Directory type mismatch returns invalid_argument; missing target returns missing_target. File Open compares live bytes to Location.Content and returns opened_stale on mismatch, without substituting live bytes into Inspect evidence. Historical source must never silently open present-day bytes; absent an exact historical native viewer, return unsupported. Do not translate byte columns into character columns in frontend code.

The worker's HostOpener callback gives the service an engine-validated Location. Service validates binding and authorization again and uses its genuine SDK/router connection, associated host and display. Its manifest needs CapOpen; use native router selection (Files for directories, registered file handler for files). No `exec("wash", "open", …)` from agentd or codeindex. Validate traversal and symlink escape at the native boundary, preserve root-relative raw bytes, and reject unsafe/unrepresentable targets explicitly. Do not silently JSON-replace invalid UTF-8 filenames. Existing SDK OpenPath takes a string; raw-byte support needs a lossless wire extension or an explicit unsupported result until implemented.

Root is inspecting native routing concurrently. Freeze must reconcile whether native success means acknowledged routing or only accepted enqueue; the current fire-and-forget Conn.OpenPath cannot prove a file opened. Prefer a correlated router acknowledgement. If only dispatch acceptance is available, document that limitation in API/UI and test refusal paths rather than claiming launch evidence. No line-navigation guarantee until the native target protocol supports it.

## UI and data fidelity

Follow accepted mock: repository/navigation, primary results/component graph and persistent inspector. Overview is initial; graph nodes compose existing Inspect/Related calls, and candidates require explicit inclusion. Directory/file links call shared Open. History reads cached coverage until an explicit enrich=true action. No explanation UI or “load historical symbols.” Show missing/stale navigation distinctly from indexed evidence.

Keep exact APIError fields, Meta, coverage, provenance, candidate status, incomplete-history diagnostics and raw tagged bytes across pipes/HTTP/bus. Render raw data with a lossless display formatter; retain the original value for follow-up calls. Excerpt bytes are indexed/historical bytes, not browser filesystem reads. Cursor is opaque: retain root/binding, revision and normalized filters; stale_revision clears accumulated pages only after an explicit reload decision, never mixes pages. Frontend does no extra ranking or inference. All meaningful actions have CLI/MCP equivalents generated from the same requests.

## Implementation ownership after freeze

| Package owner | Files/functions to implement or modify | Deliverable |
|---|---|---|
| Backend/native | New `apps/sourced/be/{app,service,jobs,worker,native}.go`, command shim; new `internal/sourceproto`; native router/wire/SDK files selected by root | Service lifecycle, fixed bindings, worker transport, durable job records, native context/acknowledgement. No model copies. |
| Core/bridge (coordinate with backend) | `codeindex/model/api.go`, `engine/engine.go`, `cli/{run,dispatch}.go`, `cmd/codeindex/main.go`; new `codeindex/{worker,hostclient}`; generator | Shared directory selector, root identity correction, worker/callback protocol, proxy Operations, generated catalog/types. Only this owner changes shared source semantics. |
| Agent | `apps/agentd/be/adapters.go`, new `source.go`, lifecycle tests | Reserved injected Source bridge, authenticated session binding/read-only enforcement/revocation. No changes to generic external-MCP reviewer allowance. |
| Frontend/build | New `apps/source/be`, `apps/source/fe`; generated imports/registry/build recipe following existing patterns | Thin window bridge, accepted layout, schema-derived types, separate codeindex artifact. No Go 1.26 imports in root. |

Build packaging explicitly installs both Wash Source apps and the independent codeindex worker for amd64/arm64/riscv64. Verify worker API version before startup. Add separate module test/build targets; preserve root go.mod/go.sum. Existing Makefile's auto-discovery/multicall conventions must be confirmed by build owner; this draft does not prescribe uninspected target names.

## Required evidence before acceptance

1. Run equivalent eight-operation fixtures through local CLI, MCP proxy and UI bus; compare complete canonical results/errors excluding job metadata. Include unknown fields, invalid limits, history controls, invalid UTF-8 Path/Text/refs, literal FTS punctuation, candidate evidence and inspected source chunks.
2. Close the Source window during a controlled slow scan; reopen, recover the same job and verify publication. Cancel explicitly before commit and prove old revision/data survive. Kill/restart service and prove interrupted metadata plus intact publication. Race cancel/commit and simultaneous scan/history writers.
3. Start ordinary and reviewer agents in distinct managed worktrees sharing Git objects. Prove injected root and index differ; reject forged root/index, expired token, reserved server override and unauthorized job cancel. Reviewer list has six tools; direct forbidden calls fail without mutation. Confirm external MCP is still removed on launch/resume.
4. Native fixture matrix: file, directory, missing, changed content, no host, wrong/disconnected display, historical location, symlink escape, whitespace/newline/non-UTF8 filename, non-location component/commit. Assert actual router/handler delivery, not merely mock HostOpener invocation. Test CLI/MCP/UI with the same bound host and no unrelated terminal environment.
5. Page query during refresh, obsolete revision and changed filters: preserve consistent snapshot, stale_revision/current_revision and opaque cursors. History publication must invalidate prior revision pages. No initial UI/reviewer read may scan/enrich.
6. Separate clean root Go1.25 build and codeindex Go1.26 builds, frontend type/build tests, schema freshness and three target cross-builds. Native execution claims require execution evidence per architecture.

Draft verification performed: read the listed implementation seams, API.md and accepted mock README/source; checked clean baseline and inspected diff. No product code or runtime tests are part of this document-only assignment. Proposed protocol, lifecycle and UI tests above remain unexecuted until implementation. Native routing acknowledgement and the root-identity discrepancy are explicit coordination gates, not accepted behavior claims.
