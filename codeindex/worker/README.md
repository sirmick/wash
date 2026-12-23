# Private Source worker

Launch the separately built binary directly (no shell):

    codeindex serve --worker --root /absolute/checkout --index /absolute/index.sqlite --read-only=true

Both paths are mandatory absolute paths. Pass `--read-only=false` only for an
ordinary binding. Default is true. Policy/native context/tokens remain the host
service's authority and are never worker arguments. The engine retains lexical
root binding and the existing physical opaque identity/default cache semantics.

Stdout is exclusively bounded Source v1 NDJSON; diagnostics go to stderr.
Worker emits Hello first, requires matching version/API/schema hash, then creates
its engine. It owns stdin/stdout, closes them on context cancellation/EOF/protocol
failure, cancels active contexts, waits for operations, and closes its engine.
Engine is created without scans. Requests dispatch through cli.Execute; callback
Location comes from engine-validated Open only. A callback ID uniquely identifies
one pending open in this worker lifetime; unsolicited, duplicate or stale
host_result terminates the stream. Service must bind the callback to its pending
request/native authority as well. Late replies after explicit cancellation are
stale and must not be forwarded by the service.

Admission: at most two active reads (including Open), one mutation (scan/history
enrich), no queued requests. Excess receives retryable busy. Store maintains its
cross-process writer checks; service owns its additional global/binding limits.
Writes are synchronized, requests and outputs capped by hostproto at 16 MiB.
Oversized results produce resource_exhausted without truncating data. Connection
owner must continue draining output; no autonomous replay after transport loss.
Cancellation sends no successful acknowledgement: the final result describes
whether the operation completed or canceled.

Engine directory Open validates the selector and snapshot/revision, returns
kind=directory with no invented file ID/hash/range. It does not invent directory
inventory or assert live existence; native HostOpener must check existence/type,
containment and host availability. Regular ID Open derives indexed_text from the
stored searchable disposition. Scan and History detach completion from caller
cancellation only after successful publication, with a ten-second completion
context. Before-publication cancellation still aborts. A post-publication
completion failure reports io_failure and the published revision, never canceled.
Transport death after commit must be reported by the service as outcome_unknown;
worker cannot retroactively roll back a committed database or replay its result.
