# Source service backend

`com.wash.sourcegraphd` is a singleton SDK background app. It passes domain JSON
unchanged to the independent `codeindex serve --worker` executable. It has no
engine/parser dependencies and never performs a query or starts a scan on bind.

`NewManager(ManagerOptions)` creates a private state owner. `Register(*sdk.Bus)`
installs generated Source envelopes through opt-in raw SDK handlers; `ServeHTTP` serves the generated binding,
call, job-get and cancel envelopes on its mode-0600 Unix socket. The state
directory is mode 0700 and exclusively locked for the manager lifetime. The
standalone shim is `apps/sourcegraphd/be/cmd`.

Provisioning accepts only router-attested `com.wash.sourcegraph` and
`com.wash.agentd` senders. Source UI supplies a root within SDK Session.Root and
uses service-derived writable UI policy. Generated zero values (ReadOnly=false,
OwnerSession="") are accepted; nonzero policy/owner assertions are rejected. UI provisioning returns no
bearer credentials. Agentd supplies its stable hosted owner key and actual
capability-derived ReadOnly flag. Agentd must retain credentials server-side,
check hosted liveness/policy before forwarding, and revoke on hosted stop.
Credentials expire after 24 hours and are never persisted. Instance disappearance
revokes agent credentials and detaches subscribers; it does not cancel work.

The UI owner is stable for the same lexical root in the same native context.
Reprovisioning from another Source window restores access to that binding's jobs.
Hosted agent owners are isolated by agentd instance and hosted key. Joining a
busy job is possible only for its existing owner. Unrelated owners cannot see or
cancel it. Subscribers receive targeted events for authorized bindings only.

Defaults: four child processes, two concurrent reads per process, one mutation
globally (therefore also one writer per database), no admission queue. Idle
workers expire after two minutes; admitting a new binding may evict the oldest
idle worker. Results are transient: at most 256 jobs, ten minutes for completed
reads/results. At most 64 mutation lifecycle records persist for 24 hours, without
arguments, excerpts, progress or operation results. Large durable error messages
are replaced by an explicit unavailable-detail message. Settings and a clock are
injectable for tests. Completed result loss is explicit `result_unavailable`.

Mutation admission syncs lifecycle metadata before execution. Interrupted running
records become failed `io_failure`, `retryable:false`, `outcome_unknown:true`.
Transport loss has the same conservative outcome; published databases are never
deleted or replayed. Cancellation sends a cancel frame and waits for the actual
terminal result. A cancel after success preserves success. Service exit kills
and reaps children. Window close merely detaches.

Workers resolve from the real executable's sibling `codeindex`, then its parent
(for `out/single`), then PATH. Only absent candidates allow lookup to continue. An existing dangling symlink,
directory, nonregular/nonexecutable file or inspection error fails immediately,
even if a later PATH entry is usable. A selected executable startup or handshake
failure never falls through to another candidate. Tests may inject an absolute
executable as the sole candidate; an invalid or missing override fails. Child stdin/stdout
use bounded generated framing and version/API/schema handshake; stderr is drained
without storing source or diagnostics. Source credential environment variables
are removed from the worker environment. Native callbacks require a pending Open,
a single callback, matching root, and lexical/physical path containment before
calling the injected NativeOpen adapter.

Run the fixture-process tests with the main module Go toolchain:

```
GOTOOLCHAIN=go1.25.10 GOMODCACHE=/tmp/codeindex-contract-modcache GOCACHE=/tmp/wash-m2-go-build go test -race ./apps/sourcegraphd/be/...
```

Fixture-process tests are not evidence of actual engine integration. Acceptance
also requires the separately built real worker and native/router integration.

Real worker tests require an independently built matching-hash binary:

```
CODEINDEX_TEST_WORKER=/absolute/path/codeindex go test -race -run TestRealWorker ./apps/sourcegraphd/be
```

They exercise all eight operations (Open with an injected host callback), verify
M1 default cache placement/root identity against standalone engine defaults,
cancel/reopen, and drop real worker traffic before dispatch and after an observed
successful publication. These do not claim actual display routing.

Service control replies and targeted events retain raw domain JSON through the
SDK. Duplicate security fields are rejected before typed decoding. SDK framing
capacity errors are explicit resource_exhausted envelopes; results are never
truncated into apparent successes. Browser precision/display constraints belong
to the Source frontend consumer, not this domain executor.

Revocation removes the caller's subscription as well as its grant and bearer
credentials. Reprovision restores access but requires a separate subscribe to
resume pushes. ForgetInstance likewise removes all that instance's subscriptions;
HTTP credential expiry removes only the bearer credential, not the independently
attested SDK instance grant. Agentd still owns hosted liveness/revocation.
Delivery eligibility is checked under the manager lock immediately before passing
an event to the transport. A send already authorized at that check is in flight
and can arrive after concurrent revocation returns; it cannot be recalled. Events
not yet selected recheck current grant/subscription eligibility. Event and idle
inhibit callbacks run outside the manager lock. Revoke/window closure never
cancel the operation or retract a published database.

Lifecycle replacement uses a unique exclusively created mode-0600 temporary file
in the private state directory, with checked write, sync, close, rename and
cleanup. Existing jobs.json.tmp links are never opened, promoted or deleted.
State and lock leaves must be regular files; opens reject symlinks and nonregular
leaves without blocking on FIFOs. A failed rename preserves the prior state and
cleans its own temporary file. A directory-sync failure after successful rename
is reported as an uncertain durability outcome, not a claim that replacement
was rolled back. This protects state leaves against preexisting/swap symlinks;
it is not a general filesystem sandbox against another process controlling all
parent directories or the same user account.
