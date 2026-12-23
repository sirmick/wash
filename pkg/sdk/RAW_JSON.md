# Opt-in raw JSON bus routes

Use these APIs when domain JSON must retain integer precision, tagged byte
values, null arrays, or duplicate fields for strict application validation:

```go
sdk.RawCall(ctx, bus, recipient, kind, payload) (json.RawMessage, error)
sdk.HandleRaw(bus, kind, func(*sdk.Conn, string, json.RawMessage) (json.RawMessage, error))
sdk.HandleFromRaw(bus, kind, func(*sdk.Conn, string, json.RawMessage, wire.Sender) (json.RawMessage, error))
sdk.HandleRawVoid(bus, kind, func(*sdk.Conn, string, json.RawMessage) error)
sdk.HandleFromRawVoid(bus, kind, func(*sdk.Conn, string, json.RawMessage, wire.Sender) error)
bus.EmitRaw(kind, payload) error
bus.EmitRawTo(recipient, kind, payload) error
```

The string argument to a handler is the request's `id`. Handlers receive the
complete original `EvtAppMsg.Data`, including `kind`, `id` and `req_id`. The
cross-app sender is separate, router-attested `wire.Sender`. Validate the domain
before decoding it into maps: the SDK rejects duplicate routing fields but
intentionally preserves duplicate domain fields for the application's validator.
An application schema that excludes `req_id` must handle that transport field
separately without normalizing domain JSON first.

A handler returns a JSON object for the success envelope. Nil means an empty
object. Kind and id may be present only if they match the SDK-generated reply.
`req_id` must not appear in an outbound payload; the SDK supplies and echoes it.
Handler errors produce SDK `<kind>_err` with `code`/`msg`. Structured domain
errors belong inside a successful `<kind>_ok` object and are not Go errors.

`RawCall` returns the full original successful reply envelope. It checks the
router-attested sender against the addressed AppID or InstanceID, checks kind,
id and req_id correlation, and ignores own-FE/spoofed replies. A caller must
provide a bounded context and call outside the SDK dispatch goroutine. Cancel,
disconnect and write failures remove waiters; late replies are discarded. A
transport failure does not establish whether a remote operation executed.

Raw envelopes are UTF-8 JSON objects bounded by `sdk.RawMessageLimit`; final
wrapped frames also obey `wire.MaxPayload`. Outgoing top-level duplicate fields
are rejected rather than collapsed. Nested values are composed using
`json.RawMessage`, preserving their semantics and duplicate fields. Whitespace,
object ordering and JSON escape spellings are not identity guarantees.

Register a raw handler instead of a legacy handler for a given kind; registering
both is an error. Raw handlers run only for their selected kinds and transport
(origin own-FE or cross-app). All unselected routes continue through existing
legacy `any`/map decoding. No application is migrated automatically.

Use `HandleRawVoid` for an asynchronous FE request and `HandleFromRawVoid` for
cross-app pushes such as `source_job`. These handlers never send an automatic
reply, including on error (errors are logged, as with legacy void handlers).
An asynchronous request handler must spawn a goroutine before `RawCall`, return
promptly, and later use `EmitRaw` to send its explicit correlated FE result.
Keep the original FE id and compose a fresh reply envelope; do not copy the
remote SDK-owned req_id or its different kind into the FE reply. Void handlers
receive the same original raw data and attested sender as non-void handlers.
Returning nil from the non-void handlers still means an empty success response.

Request kinds used by `RawCall`, `HandleRaw`, and `HandleFromRaw` are limited to
252 UTF-8 bytes, reserving room for `_ok`/`_err` within the 256-byte routing field
limit. Void handler and emitted event kinds may use all 256 bytes. Invalid
request kinds are rejected before a send or registration; a failed handler
response is replaced by a checked error envelope, never JSON null.

All SDK writes share an admission gate. A canceled `RawCall` waiting behind
another SDK writer returns without starting a write or closing the connection.
Once its own transport write is committed, cancellation/deadline expiry may
close the **shared SDK connection** to interrupt a blocked or partially written
frame. This also disconnects unrelated calls using that connection. The write
and its cancellation callback finish before `RawCall` returns, so no writer or
pending waiter is abandoned. Cancellation racing write completion may have this
same connection-wide effect; the remote operation's outcome is not established.
After the send completes, cancellation while awaiting a reply removes only that
call's waiter. The transport supplied to `ConnectWith` must release blocked I/O
on `Close`, and callers must not write to that transport behind the SDK's gate.
The standard stream and in-memory SDK test transports satisfy that requirement.
