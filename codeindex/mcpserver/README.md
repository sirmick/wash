# Root-bound stdio MCP adapter

`New(root string, readOnly bool, ops model.Operations) (*mcp.Server, error)`
requires an explicit root and injected operations. Relative configured roots are
made absolute once. `Run(ctx, root, readOnly, ops)` serves the SDK stdio transport;
the caller owns operations cleanup. To use an external index, construct operations
with that index before calling New/Run. No HTTP listener or network service is
created. Context cancellation shuts down serving; SDK request cancellation reaches
Operations contexts. Do not print logs to stdout in the executable.

Tools are `source_scan`, `source_status`, `source_overview`, `source_inspect`,
`source_search`, `source_related`, `source_history`, `source_open`. Explain is
absent. Read-only mode omits scan/open entirely and advertises history.enrich as
constant false; dispatch independently rejects enrichment. Each request uses the
configured root when omitted. Standalone engines and workers require that exact
root. In an attached Wash session a tool can select a descendant folder, e.g.
`source_status(root="hw")`. Repeat the selector on follow-up calls. The service
checks physical confinement and chooses the child cache. Permissions and job
ownership stay with the session. No call changes the session default.

Status, scan and overview include `health` for a published index. Parse coverage
counts files with recovery warnings once, as a subset of parsed files. Check
`zero_symbols` for observed gaps and `no_definitions` / `no_calls` for unsupported
extraction. Per-language coverage includes one representative issue with a file
ID for inspect. Older caches need a refresh for symbol counts and examples.
Last scan records publication time. Change detection since then is unverified.

Input schemas reflect shared request fields and explicitly describe Path/RefName
as either normal strings or objects with exactly one base64 string. Semantic
constraints and conditional selectors are enforced at dispatch/core. Results use
the model's own JSON serializers, with ordinary UTF-8 and lossless byte fallback.
No inferred output schema is advertised: inference on Go byte slices would
misdescribe Text as an array/base64-only string. Each result includes identical
JSON in text content and structuredContent. Shared operation errors use
`isError: true` and `{"error": APIError}`; unknown tools are protocol errors.
There is no independent adapter query normalization or fake production engine.

Dependency proposal: official `github.com/modelcontextprotocol/go-sdk v1.2.0`,
MIT, minimum Go 1.23, compatible with this module's Go 1.26.8 toolchain.
Source: https://github.com/modelcontextprotocol/go-sdk/tree/v1.2.0
Its compiled adapter dependency closure adds google/jsonschema-go v0.3.0 and
yosida95/uritemplate/v3 v3.0.2. The SDK provides initialization/negotiation,
tools/list, tools/call, framing and cancellation. Module files are coordinated by
the root owner; the approved shared dependency commit is now included.

Validation from the codeindex directory using the approved shared module pins:

```sh
GOCACHE=/tmp/adapters-build-cache GOWORK=off go test -race ./cli/... ./mcpserver/...
```

`TestProtocolParity` initializes actual SDK client/server sessions over in-memory
JSON-RPC transports, lists eight tools, and checks identical CLI/MCP request
structs and result JSON for all operations and exact historical selectors.
`TestReadOnlyConfinementAndErrors` lists six read tools, rejects hidden operations,
root changes, malformed/unknown fields and enrichment, and checks API error codes.
`TestProtocolCancellation` confirms a canceled client request cancels Operations.
CLI tests cover factory configuration/close, positional ordering, defaults passed
unchanged, literal search terms, raw paths, UTF-8/fallback excerpts, malformed
selectors, page/excerpt bounds, cancellation and host-unavailable errors.

Limits: these are fake-Operations adapter checks. No real engine, subprocess stdio
executable, attached Wash host, corpus ingestion, architecture execution, or
end-to-end historical authorization has been exercised here. The SDK stdio entry
point compiles; protocol integration tests use the SDK in-memory transport.
