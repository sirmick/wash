# Attached Source CLI/MCP

Standalone commands still use the local engine. Explicit `--host wash` selects
ProxyOperations for ordinary commands and `serve --mcp`. The authenticated
launcher provisions WASH_SOURCE_SOCKET, WASH_SOURCE_TOKEN and WASH_SOURCE_BINDING
in the child environment. Missing/revoked credentials never fall back locally.
Tokens are not argv options and are not included in errors or request URLs.

Public construction:

    p, err := hostclient.New(ctx, hostclient.Config{
        Socket: socket, Token: token, BindingID: id,
        Root: optionalSuppliedRoot, Index: optionalSuppliedIndex,
    })
    // On success, defer p.Close().
    binding := p.Binding()
    server, err := mcpserver.New(binding.Root, binding.ReadOnly, p)

FromEnv(ctx, root, index) reads the three environment values. Binding description
GET /source/binding?binding_id=... uses Authorization: Bearer. Validate matching
binding ID, API version, schema hash, canonical absolute root/index; explicitly
supplied root/index must match. Attached omission uses the authoritative binding,
not cwd. CLI updates its Execute binding before dispatch. Proxy methods also
check root and read-only policy, including direct scan/open/history-enrich calls.
Attached MCP tool requests may select a descendant root within the session.
The session grant stays fixed and the host chooses the index for each root.
Attached MCP lists six tools for reviewers, eight for ordinary bindings.

POST /source/call returns CallResponse.Job (all calls, including reads). Poll GET
/source/jobs/{id}; every job must retain ID, binding_id and operation. Full domain
result/error unwraps without rebuilding queries or flattening errors. Unknown
outcomes and expired results are nonretryable io_failure, never fabricated
success. Requests/responses are capped at 16 MiB; each HTTP exchange has a ten
second bound (Config.ExchangeTimeout can select a shorter local exchange
budget; zero keeps ten seconds). This deadline is independent of source-job
cancellation. With a live caller, an exchange timeout or interrupted response
returns nonretryable io_failure with an unknown-outcome explanation, without
sending cancel or replaying the operation. Binding-handshake transport failure
is host_unavailable because no operation has been submitted. Unix transport never
uses an HTTP proxy or follows redirects.

Explicit caller cancellation sends POST /source/jobs/{id}/cancel once, then
observes the actual terminal state for at most three seconds. If commit won,
return the successful result even though the caller context is canceled. If
terminal cancellation cannot be established, report io_failure/outcome unknown,
not rollback. Submission itself uses a bounded detached context after checking
initial cancellation, so it can obtain an accepted job ID even if cancellation
arrives during the exchange. An ambiguous failed submission cannot be canceled
without a job ID; do not retry it. HTTP disconnect itself does not send cancel.

Tests use a temporary private Unix HTTP adapter backed by a real Engine, actual
attached CLI/MCP subprocesses and official MCP SDK. The adapter is a test stand-in,
not sourcegraphd acceptance. Actual native window acknowledgement remains native
integration/functional QA. Tests use short private /tmp socket directories to
fit Unix path-length limits; source/index fixtures remain test-owned. No existing
M1 corpus indexes are mutated.

Timeout regressions cover binding, submission, stalled poll headers/body, and
cancellation cleanup with a short injected exchange budget. Actual attached CLI
and official MCP subprocess tests also use the production ten-second budget: a
real scan publishes before polling is deliberately stalled, both adapters report
io_failure with the caller still live, and counters verify one submission and no
cancel requests. Explicit caller cancellation still sends cancel once and the
existing commit-wins regression retains successful terminal results.
