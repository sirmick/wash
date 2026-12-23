# Service implementation checkpoint

This is a review checkpoint, not M2 acceptance.

Implementation commits: `ffb5bd10` (executor/auth/transports), `e5273759`
(lifecycle/framing/callback hardening), `5ce69f41` (real native adapter wiring).
Dependency merge `7a581e40` includes protocol `ae763f4a` and native `583cbcb0`.
Generated protocol, core, router and native adapter source were consumed unchanged.
Main-module dependencies and Go toolchain are unchanged.

Fresh validation command:

```
CODEINDEX_TEST_WORKER=/home/mcloonan/wash/.wash/local/runtime/84782a704322ad64cb45ae80c7c71313/codeindex-reviewed GOTOOLCHAIN=go1.25.10 GOMODCACHE=/tmp/codeindex-contract-modcache GOCACHE=/tmp/wash-m2-go-build go test -race -count=1 -v ./apps/sourcegraphd/be/...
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

Actual runtime follow-up: merged `1a218191` (engine/worker/hostclient plus final
UTF-8 wire hash `de6be3c4`). The independently built real worker artifact is:
`/home/mcloonan/wash/.wash/local/runtime/84782a704322ad64cb45ae80c7c71313/codeindex-reviewed`.

PASS with CODEINDEX_TEST_WORKER set to that exact binary:
`TestRealWorkerScanQueryCancelReopen` covers all eight operations, meaningful
search evidence, history enrichment, injected native callback, cancellation,
service restart/result-unavailable metadata, and published index usability.
Standalone engine defaults produce the exact service-selected M1 index path and
root identity. `TestRealWorkerLostResponsePreservesPublication` uses a test-only
pipe relay around the actual binary: death before dispatch leaves the baseline
revision; dropping an observed successful scan result leaves the newly published
revision. Service reports nonretryable io_failure/outcome_unknown for both,
without deleting or replaying the index. No engine result is simulated in these
real-worker tests. These tests do not replace real router/display QA.

Outstanding dependencies and acceptance gaps:

- Real-worker tests now pass. Cancellation inside the engine transaction uses
  core owner barrier tests; service fault-injection tests cover before dispatch
  and loss of an actual published success response.
- Independent clean review is still required.
- Raw SDK dependency `6f699a01` is integrated. Service control routes use
  HandleFromRaw; events use EmitRawTo. Actual SDK pipe + fixture worker roundtrip
  preserves 2^53+1, int64 maximum, null arrays and tagged paths in results/events;
  original duplicate policy fields reach strict validation and are rejected with
  full APIError. This closes the service-side map-normalization gap. Consumer
  app/agent migrations and integrated parity remain their respective owners.
- Provisioning currently accepts only Source UI and agentd. A distinct attached
  terminal backend provisioning sender requires an explicit ownership contract;
  UI provisioning deliberately returns no bearer credentials.
- This checkpoint does not claim end-to-end browser or real native display
  routing or no-UI attached CLI parity.

Final service evidence is retained under the assigned runtime directory as
`service-final-tests.txt`; the test log includes fixture tests, real worker
integration and no real-worker skips. The clean commit is reported separately to
the orchestrator so review can bind its verdict to an immutable checkout.

Resolver follow-up after frozen `633083ad`: shared `internal/sourceclient`
lookup now advances only past absent candidates. Lstat distinguishes absent
paths from existing dangling links; following Stat failures, directories,
nonregular/nonexecutable files and inspection errors are final. Explicit absolute
overrides remain the sole candidate and now fail during lookup if invalid or
absent. PATH scanning follows the same rule and retains Go ErrDot protection.
Tests include actual dangling/valid symlinks and FIFO, injected permission/I/O
errors at sibling/parent/first-PATH positions with a valid later PATH candidate,
legitimate absent-to-parent/PATH lookup, and paths containing spaces/literal `$`.
Full real-worker/raw-SDK service race regression is retained separately as
`service-resolver-followup-tests.txt` in the assigned runtime directory. No other
service implementation, engine, M1 index or packaging files changed.

Revocation/state correction after dependency `31595e89`: reproduced both original
reviewer overlay probes before editing (revoked instance received terminal data;
legacy jobs.json.tmp symlink overwrote the unrelated sentinel). The unchanged
probes pass after correction. Retained logs: `revocation-state-before.txt` and
`revocation-state-after.txt` in the service runtime directory.

New tests cover revocation during a running operation, denied get/cancel and HTTP
tokens, legitimate other-window access, explicit reprovision/resubscribe,
ForgetInstance cleanup, stale-authorization defense, and a barrier showing a
blocked already-inflight event does not hold the manager lock. The in-flight
boundary is documented in README; no retroactive withdrawal is claimed.
State tests cover untouched legacy temp links/sentinels, regular0600 replacement,
rejected symlink/dangling/directory/FIFO jobs and lock leaves, valid reopen, and
injected rename failure preserving old bytes with no unique-temp residue.
`service-revocation-state-tests.txt` records the full helper/service race suite
using the exact corrected `codeindex-timeout-reviewed` binary, without real-worker
skips. Independent fresh service review and upstream/package acceptance remain
separate gates.
