# Hosted Source bridge

Agentd reserves `wash_source` before configured MCP servers reach a provider,
then adds its own `codeindex serve --mcp --host wash` entry after the reviewer
external-MCP removal. The child receives only the private agentd socket, an
agentd token and the sealed binding ID. Service credentials stay in agentd.
The executable uses the shared sibling/parent/PATH resolver; an existing bad
candidate fails rather than selecting another executable.

Provisioning uses raw SDK calls from agentd, with the actual hosted cwd, stable
hosted key and capability-derived read-only bit. A service binding handshake
checks its root, policy, protocol and schema before injection. Provisioning
failure produces a session note without aborting unrelated provider startup.
The private socket directory is mode 0700 and socket 0600; a short private /tmp
directory is used when the managed TMPDIR exceeds Unix socket address limits.

Every HTTP request checks the token's live hosted object, connection, cwd and
capability. Only binding discovery is available before session/new completes.
The proxy rejects cross-binding/root/index/policy selectors and duplicate JSON
keys before policy interpretation. Reviewer calls are limited independently to
six reads, including history without enrichment. The worker enforces the sealed
read-only bit again. Calls/results stay raw JSON through the proxy.

Ordinary mutations use the existing permission decision and human-question
queue. Explicit policy denial precedes host auto-approval. Recognized provider
permission requests approve only dispatch to this guarded bridge, avoiding a
second human question. Claude's dynamic-server metadata and Codex's recorded
`is_mcp_tool_call` plus server/tool/arguments wrapper are recognized only for
the reserved injected Source server. No foreign MCP read-kind exception is
added. Unknown provider metadata keeps the existing conservative behavior.

Stop/replacement removes the local token synchronously and revokes the service
binding asynchronously with a bounded SDK call. Normal resume creates a new
hosted key, binding and token. Losing an HTTP waiter does not cancel an accepted
job; the shared MCP client sends explicit cancellation through the job endpoint.
Transport loss is reported as io_failure with possible unknown outcome and
never causes automatic mutation replay.

## Verification

The final main-module checks used Go 1.25.10 without dependency changes:

```
CODEINDEX_TEST_WORKER=/home/mcloonan/wash/.wash/local/runtime/84782a704322ad64cb45ae80c7c71313/codeindex-reviewed \
GIT_CEILING_DIRECTORIES="$WASH_RUNTIME_DIR" \
GOTOOLCHAIN=go1.25.10 GOMODCACHE=/tmp/codeindex-contract-modcache \
GOCACHE=/tmp/wash-m2-go-build \
go test -race ./apps/agentd/be ./internal/sourceclient -count=1
```

PASS. Worker artifact is core commit `1a21819147b2cd30a48f208a09f798c2671ab84d`,
including the final de6be3c4 schema. Service checkpoint is `633083ad1f37a25c0e3b0714357b4af3be2d2fb2`,
with coordinated resolver fix `dc3d7bb34a36628e844c8258dc51912312b1d77c`.

`TestSourceRealEngineWorktreeMCP` uses a fake ACP provider with real session/new
and session/load, real injected MCP subprocesses, actual service manager/HTTP
and the actual engine worker. It verifies two Git worktrees sharing objects,
distinct root IDs/indexes/bindings, no implicit indexing on initial status,
exact six reviewer tools, every allowed read, direct forbidden mutations,
forged root/index/policy/binding rejection, byte-identical full SQLite and WAL
before/after reviewer activity, automatic stop revocation, resume rotation and
service credential expiration. It runs without inference or installed runtime
changes. The fake provider consumes the injected MCP list during ACP session
setup, before sessionReady, and checks that reviewer foreign MCP was removed.

Unit tests cover replacement of the live hosted object, changed cwd/capability,
closing/revoked tokens, reserved names, duplicate keys, canonical error fields,
ordinary auto-approval and explicit denial, disabled desktop prompting, startup
handshake versus calls, and Claude/Codex permission metadata.

Limits: the SDK pipe fixture supplies router attestation and invokes the real
service manager; it does not exercise an installed router or real provider
binary. Native Open/display routing and controlled cancel/commit races remain
the native/core/service integration suites' responsibility. This agent test
asserts host rejection of reviewer Open, not native window success. No paid
provider was used. The integration test explicitly skips without the worker
artifact, so a default test pass alone is not real-engine evidence.

Initial sandbox runs could not open test sockets. With socket permission the
only remaining full-suite failure was TestLookupGitNonRepo: the managed TMPDIR
is beneath a Git repository. Setting the Git discovery ceiling at WASH_RUNTIME_DIR
makes that existing fixture genuinely non-repository; the full race suite then
passes. An initial integration run also exposed overlong UDS paths, leading to
the short private socket-directory handling above.
