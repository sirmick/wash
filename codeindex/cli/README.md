# CLI adapter integration

This package is a thin adapter over `model.Operations`. It does not create an
engine, index, host opener, or synthetic successful operation. `cmd/codeindex`
wiring belongs to the integration owner.

```go
type Config struct { Root, Index string }
type Factory func(context.Context, Config) (model.Operations, func() error, error)
func Run(context.Context, []string, io.Reader, io.Writer, io.Writer, Factory) int
```

The executable passes arguments without argv[0], stdin, stdout, stderr and a
factory. The factory receives a cleaned absolute checkout root and optional
cleaned absolute external index path. Empty Index delegates index placement to
the factory. It returns operations and an optional close function, called once
after the operation (including failures). Factory initialization must not scan or
enrich history. Supply cancellation from the executable's signal context. The
factory owns construction/configuration of the real engine and host capability.

All results are JSON on stdout; failures are `{"error": APIError}` on stderr.
Exit 0 means success, 2 invalid arguments, 1 operation/transport failure. `--json`
is accepted explicitly; JSON is also the default. Core APIError values preserve
all fields. Cancellation/deadline errors map to `canceled`; untyped errors map to
`internal`. A missing factory fails. A missing host must be reported by core as
`host_unavailable`, never simulated as a successful open. `help`/`--help` provides
brief usage.

Examples (once the executable is wired):

```sh
codeindex search 'foo.bar fmt::runtime' --root /checkout --index /indexes/repo
codeindex --root /checkout inspect DEFINITION_ID --max-bytes 4096
codeindex related DEFINITION_ID --direction incoming --include-candidates
codeindex scan /checkout --verify
codeindex scan --root /checkout --verify
codeindex history --root /checkout --ref refs/heads/main
codeindex inspect --root /checkout --request - < exact-selector.json
```

Global flags may precede or follow the operation; request flags may precede or
follow its positional argument. Search accepts one quoted text positional;
inspect/related/open accept one ID. Other operations have no positional argument.
Use `--` before positional strings beginning with `--`. Request field names use
kebab-case flags (`--context-lines`, `--path-prefix`). Boolean flags imply true;
use `--enrich=false` to set false. Integers require decimal integer values.
Complex fields (historical selectors, exclusion/kind arrays, language overrides)
use `--request JSON` or `--request -` for stdin (maximum 4 MiB). Do not mix
`--request` with request-field flags or positionals. Root/index/JSON flags remain
available with `--request`. Without --root, a JSON root supplies the binding;
otherwise cwd is used. Conflicting roots are rejected. Roots are made absolute
without resolving symlinks or worktree aliases.

Example exact deleted-source selector:

```json
{"historical":{"commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","parent_ordinal":0,"side":"before","blob":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","path":{"base64":"/w=="},"start_byte":0},"max_bytes":4096}
```

The object IDs above are illustrative: core must verify a retained change and
its exact selected blob. `path`/`path_prefix`/`ref` flags and model JSON retain raw
bytes. Valid UTF-8 appears as ordinary text; invalid UTF-8 uses the shared tagged
base64 representation. JSON input must itself be valid UTF-8. Unknown fields,
case-mismatched names, duplicates, nulls and trailing JSON values fail. Optional
fields should be omitted, not set to null.

`Execute` is shared with MCP. It validates ingress, root confinement, page bounds,
inspect limits and historical selector syntax. Zero defaults pass unchanged to
core (limit 50, inspect bytes 16384, related depth 1/outgoing). Related depth must be 0..model.MaxRelatedDepth (32), also advertised in MCP
schemas. Core still validates traversal limits. Cursor/revision
consistency, exact retained history authorization,
ranking, search normalization and traversal budgets remain core responsibilities.

Tests use `clitest.Fake`, which is explicitly test support and never a production
factory. No real scanner/store/history/host integration is claimed here.
