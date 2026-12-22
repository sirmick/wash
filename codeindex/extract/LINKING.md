# Current relationship linking

Extraction `tags-scopes-links-v3`, resolution `syntactic-links-v2`.
Only current batch facts participate. Every resolution replaces all relationships
and lookup dependencies; no retained generations or cross-refresh mutable cache.
Candidate edges require the shared query API's `IncludeCandidates` opt-in. The
resolver emits all states; query filtering belongs to storage, outside this package.

## Encoding v1

`Reference.ImportContext` carries compact JSON with `v:1`. Absent, malformed or
unknown versions have no linking authority. `WrittenTarget`, byte range, receiver,
container and scope retain their syntax meanings. The JSON is deterministic and
uses these forms:

- `go-import`: decoded literal `path`, optional explicit `alias` (including `_`/`.`).
- `js-import`: literal static import source `path`; escaped strings are omitted.
- `lexical`: `definitions` contains same-file lexical definition IDs.
- `go-selector`: `alias` is the unbound receiver identifier and `path` is the
  exported member name. Lexically shadowed receivers never receive this form.
- `blocked`: unsupported, uncertain or shadowed binding; no candidate inference.

For Go, the existing file `Scope.Name` carries v1 JSON with `form:go-file`,
`package` from its package clause and `definitions` listing exported nonreceiver
function IDs. Other scope names and parent/range relationships are unchanged.
Go's standard parser supplies lexical object bindings; JS/TS syntax traversal
supplies declaration/parameter/import bindings and enclosing function/block scopes.
Only the binding result needed by resolution is serialized, not a compiler scope
model. Definitions/scopes/references keep the existing stable identity recipe,
with the bumped extraction version preventing stale metadata reuse.

## Guarantees and deliberate limits

Go reads go.mod from current text chunks. The nearest module boundary wins,
including an unrecognized/empty module declaration; an outer module never claims
files under a nested module. Imports under that module's literal path map to all
indexed Go files in the exact package directory as **candidates**. Build tags,
GOOS/GOARCH, test selection, vendor, replace, go.work and compiler package validity
are not evaluated. Default import bindings use actual indexed package names;
explicit aliases are respected. Imports outside the known module stay external.
Without module metadata, imports remain unresolved. `_` and `.` never seed calls.

JS/TS static relative imports with an explicit extension resolve only to a unique
exact indexed path after root-relative normalization. These **confirmed syntactic
imports** say only that the written path identifies that indexed file. No compiler
extension substitution, package/alias/exports lookup, extensionless lookup,
escaped-specifier decoding, query/fragment or dynamic-import resolution is claimed.
Export statements are not currently extracted as import references by the pack.

Calls are **always candidates or unresolved**, including a unique lexical name.
Only Go function declarations and JS/TS lexical function declarations participate;
Go imported-package exported functions add candidate targets. Receiver methods,
function-valued variables, callbacks, generics and dynamic expressions remain
unresolved. Parameter/local/import bindings suppress outer function matches.
JS variable bindings conservatively suppress across their entire enclosing
function (including block locals); assignments suppress the name file-wide;
with/eval suppress lexical calls file-wide. This sacrifices recall. Optional calls
and calls containing optional-chain syntax remain unresolved. Generator declarations
and TS signatures block outer bindings but do not provide candidates. Parse-diagnostic
files do not receive binding metadata; their syntax references remain unresolved.
Other languages retain their previous unresolved call/import behavior.

Each reference gets a lookup record, including misses. Matches are sorted sets;
ScopeVersion hashes the resolver version and sorted full-batch file IDs, content
hashes and extraction versions. This is an invalidation token, not compiler scope
identity. Full recomputation handles additions, deletion, changed ambiguity and
negative lookups. Edges/dependencies are sorted independently of file input order.

## Validation on 2026-12-22

Commands from the codeindex module, with
`GOMODCACHE=/tmp/codeindex-contract-modcache` and
`GOCACHE=$WASH_RUNTIME_DIR/go-build`:

- `go test ./...` passed (extract, model, overview at baseline a0ca952a plus this work).
- `go vet ./extract` passed.
- `CODEINDEX_LINK_CORPUS=1 go test ./extract -run TestPinnedLinks -count=1 -v`
  passed. Sources read via immutable `git cat-file` objects, never owner worktree bytes.
- `git diff --check` passed.

Focused tests cover module aliases/package names, nearest/nested boundaries,
duplicate basenames, build-ambiguous duplicate functions, missing/new/deleted
imports, parameter/local/import shadowing, nested functions, dynamic calls,
file-order equality and clean extraction versus reused-facts recomputation.
These are package tests, not integrated database/query acceptance or precision QA.

Pinned measurements select tracked regular .go/.js/.jsx/.ts/.tsx and go.mod files;
they are not a full eligible-source ingestion claim. Counts are edges, so one
Go import can yield many candidate file links. No compiler precision is measured.

| Corpus pin | Files | Files with diagnostics | Call candidates | Import candidates | Syntactic import links | External imports | Unresolved calls | Unresolved imports |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Wash a9c2fd4ddf08a39b4406f38f59d0da512c952ebc | 1524 | 2 | 9779 | 13352 | 215 | 3922 | 106008 | 1808 |
| Vite 9bf54fbb0d5b51cafc6032c589d466df2a3f1021 | 1697 | 7 | 1891 | 0 | 145 | 0 | 33375 | 3618 |

Both runs had zero operational extraction failures. The final measured run took
9.782s in Go's test report (Wash subtest 6.48s, Vite 3.28s), including per-object Git
processes; this is not a standalone resolver benchmark. Independent baseline
review and package review remain acceptance gates owned by the orchestrator.
