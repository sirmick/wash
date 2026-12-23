# Source v1 transport foundation

Generate from `codeindex` with `go run ./cmd/gencontract`; CI/checks use
`go run ./cmd/gencontract -check`. `-root` accepts an explicit repository root.
`cmd/gencontract/transport.go.txt` and `helpers.go.txt` define both stdlib-only
Go outputs. `cli.Schema` generates the operation catalog; reflection of actual
model request/result fields generates TS declarations. The schema hash covers
transport source, catalog and model declarations. No module replacement or
cross-module import is used. `CatalogJSON` is the eight operation request schemas.

Concrete shared exports in both Go packages:

- `Version`, `APIVersion`, `SchemaHash`, `MaxFrameBytes`, `CatalogJSON`.
- `Frame`, `Hello`, `Frame.ValidateHello`, `Frame.Validate`, `DecodeFrame`,
  `ReadFrame(*bufio.Reader)`, `WriteFrame(io.Writer, Frame)`.
- `APIError` preserves code, message, retryable and current_revision.
- `Location` carries raw JSON Root/Path/Range; Content/GitObject/Kind strings
  and IndexedText bool. Kind absent means regular. Engine inventory alone
  authorizes indexed_text. The model has typed equivalents, with contextual
  directory-root Path support. Native code rejects unsafe/unrepresentable paths.
- `Binding`, `Job`, `CallRequest`, `CallResponse`, `JobResponse`, `BindingResponse`,
  `SDKRequest`, `SDKResponse`, `ProvisionRequest`, `Credentials`.

Pipe hello is `{v:1,type:"hello",api_version:"source-v1",schema_hash:SchemaHash}`.
Both directions validate it before calls. Call/result/cancel use request `id`;
host_open uses both `id` and `callback_id`; host_result uses `callback_id`.
Result/Error and State/Error are exclusive. Typed error fields code, message and
retryable are required (false is valid); callback Location requires non-null root
and path. Domain Arguments/Result remain opaque, including legitimate null
slices and arbitrary source strings. Transport serialization may compact JSON
and escape strings; it preserves JSON values, not original encoded bytes. Maximum encoded frame is 16MiB,
excluding newline. Readers reject unterminated/oversized/unknown/duplicate/null
frame fields, recursively through typed APIError/Location objects; frame errors end the stream. Connection owners synchronize writes
and authenticate/correlate callbacks. Helpers do not implement authorization.

SDK request Kind values: source_call, source_job_get, source_job_cancel,
source_subscribe, source_unsubscribe, source_binding_get,
source_binding_provision, source_binding_revoke. Responses append `_ok` and
preserve structured Error inside the transport envelope. Targeted source_job
events use SDKResponse.Job. SDKRequest.Provision is a ProvisionRequest. Service
attests the sender; browser fields never grant root/policy/native authority.
ProvisionRequest.Root, OwnerSession and ReadOnly describe backend intent, not
proof of permission. ReadOnly (`read_only`, always encoded, including false) is
accepted only from router-attested `com.wash.agentd`, which derives it from the
actual hosted capability. UI/browser/model arguments cannot grant policy.
Sourcegraph provisions its own ordinary UI binding using service-derived policy;
it cannot assert agentd's trusted read-only grant. No arbitrary role or display
selector is introduced.

OwnerSession is the stable hosted key available before ACP `session/new`, not
necessarily the provider session ID. Agentd injects its own revocable HTTP proxy
token and enforces per-session policy before forwarding SDK/service calls. The
service keeps its sealed read-only grant; worker `--read-only` independently
enforces that grant. These are consumer implementation requirements, not runtime
behavior implemented by the wire declarations. Credentials are secrets supplied
only to the authorized child. Binding.NativeContext is the router-attested opaque per-lifetime string; it is independent of index Root.Host/Root.ID.

Private HTTP: GET /source/binding returns BindingResponse; POST /source/call
accepts CallRequest and returns CallResponse; GET /source/jobs/{id} and POST
/source/jobs/{id}/cancel return JobResponse. Cancellation has no request body.
HTTP bearer authentication supplies authority. Every accepted call returns Job;
terminal Job.Result or Job.Error unwraps the canonical domain reply. Job timestamps
are RFC3339 UTC strings; sequence is monotonically increasing within one job.
OutcomeUnknown and ResultUnavailable qualify transport outcomes, never facts.

TS exports model names plus `Wire`-prefixed transport names, and version,
apiVersion, schemaHash, maxFrameBytes, catalog. Path/Text/RefName retain readable
strings or tagged base64 objects. Raw transport payloads are unknown; consumers
use model result types only after operation dispatch. Optional slice/map values
account for Go's null encoding; byte slices outside Text are base64 strings.

This package supplies the contract only. Worker, proxy, admission, token
lifecycle, subscription implementation and native acknowledgement are separate
assignments. Directory resolution and IndexedText population are not implemented
by these model declarations. No M1 index identity/schema/placement changes.
