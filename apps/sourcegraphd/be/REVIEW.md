# Service implementation checkpoint

This is a review checkpoint, not M2 acceptance.

Implementation commits: `ffb5bd10` (executor/auth/transports), `e5273759`
(lifecycle/framing/callback hardening), `5ce69f41` (real native adapter wiring).
Dependency merge `7a581e40` includes protocol `ae763f4a` and native `583cbcb0`.
Generated protocol, core, router and native adapter source were consumed unchanged.
Main-module dependencies and Go toolchain are unchanged.

Fresh validation command:

```
GOTOOLCHAIN=go1.25.10 GOMODCACHE=/tmp/codeindex-contract-modcache GOCACHE=/tmp/wash-m2-go-build go test -race -count=1 -v ./apps/sourcegraphd/be/...
```

PASS: manager authorization/admission, read-only grant enforcement, forged roots
and bindings, expired/revoked HTTP credentials, cross-instance job/cancel denial,
SDK sender attestation and req_id correlation, genuine SDK native context, real
private Unix socket HTTP call/get/revoke, concurrent read during blocked mutation,
read/worker caps and idle eviction, detach/rejoin without cancellation, success
retained after late cancel, transient expiry, interrupted metadata recovery,
exclusive state ownership, malformed/oversized/unsolicited callback streams,
worker crash/handshake failure, lexical/physical callback scope. Native owner's
merged tests also pass. Process tests use the test executable as a fixture worker.

The socket test initially failed under the restricted sandbox at listener setup
(`setsockopt: operation not permitted`); the isolated Unix socket test passed with
sandbox escalation. No installed Wash process was touched.

SKIP: `TestRealWorkerScanQueryCancelReopen`, because CODEINDEX_TEST_WORKER was not
provided and the checked-out core has no `serve --worker`. The test is ready for
an independently built worker; it checks scan, meaningful search evidence,
overview, an injected native callback, cancellation outcome, service reopen and
published index usability. It does not replace real router/display QA.

Outstanding dependencies and acceptance gaps:

- Actual worker/engine tests, including deterministic death before publication
  and after publication/before response, require the core worker implementation.
- Independent clean review is still required.
- Shared SDK Conn/Bus decodes app messages to map[string]any before HandleFrom.
  Original duplicate JSON keys and precision above 2^53 are lost at that boundary.
  Service rejects malformed security values it receives; HTTP and worker strict
  framing reject duplicate fields, but original SDK duplicate/number preservation
  requires an owner-provided SDK seam. This was reported to the orchestrator.
- Provisioning currently accepts only Source UI and agentd. A distinct attached
  terminal backend provisioning sender requires an explicit ownership contract;
  UI provisioning deliberately returns no bearer credentials.
- This checkpoint does not claim end-to-end browser or real native display
  routing, no-UI attached CLI parity, or cancellation barrier coverage.
