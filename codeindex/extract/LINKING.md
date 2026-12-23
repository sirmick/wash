# Current relationship linking

Extraction `tags-scopes-links-v7`, resolution `syntactic-links-v3`.
Version 7 excludes declarations without a lexical object from the Go call
lookup, preventing unbound names and built-ins from matching `init`.
Refresh an older index to recompute the links.
Only current batch facts participate. The full resolver is the clean-build oracle. Incremental projection replaces
relationships and dependency keys for changed files and affected importers.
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
function (including block locals). For-in/of let/const bindings block within the
loop scope; var bindings block within the enclosing function. Assignment-form loop
targets and other assignments suppress the name file-wide. Destructuring targets
are included. Named class expressions block their inner name within the class.
Identifier `\uXXXX` and `\u{...}` escapes are decoded before binding comparison;
unsupported identifier encodings conservatively suppress lexical calls file-wide;
call-target expressions are not decoded as identifiers. Written source remains
unchanged. Type identifiers found in binding traversals may conservatively block
value-name candidates. As before,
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

- `go test ./... -count=1` passed (extract, model, overview at baseline 398d10e5 plus this fix).
- `go test ./extract -run 'TestJSShadowingReview|TestJSIdentifierUncertainty' -count=1` passed.
- `go test -race ./extract -count=1` passed.
- `go vet ./extract` passed.
- `CODEINDEX_LINK_CORPUS=1 go test ./extract -run TestPinnedLinks -count=1 -v`
  passed. Sources read via immutable `git cat-file` objects, never owner worktree bytes.
- `git diff --check` passed.

Focused tests cover module aliases/package names, nearest/nested boundaries,
duplicate basenames, build-ambiguous duplicate functions, missing/new/deleted
imports, parameter/local/import shadowing, nested functions, dynamic calls,
file-order equality and clean extraction versus reused-facts recomputation.
The shadowing review regressions cover 24 scenarios in each of JavaScript,
TypeScript and TSX. Each asserts no diagnostic recovery, exact candidate counts
for the target and an unrelated neighboring function, no confirmed calls, reversed
file order, and fresh extraction versus reused facts. The original independent
review's five false-candidate probes now each emit one unresolved call and zero
candidates, with zero diagnostics. Explicit-path import probes retain their prior
behavior. Review probe source lives at
`/home/mcloonan/wash/.wash/local/runtime/46d15ed2df3646c7843877eb428ea6a8/review/probe.go`.
Output and rerun measurements are `shadow-probe.txt` and `shadow-pinned-links.txt`
in this member's `WASH_RUNTIME_DIR`.
These are package tests, not integrated database/query acceptance or precision QA.

Pinned measurements select tracked regular .go/.js/.jsx/.ts/.tsx and go.mod files;
they are not a full eligible-source ingestion claim. Counts are edges, so one
Go import can yield many candidate file links. No compiler precision is measured.

| Corpus pin | Files | Files with diagnostics | Call candidates | Import candidates | Syntactic import links | External imports | Unresolved calls | Unresolved imports |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Wash a9c2fd4ddf08a39b4406f38f59d0da512c952ebc | 1524 | 2 | 9779 | 13352 | 215 | 3922 | 106008 | 1808 |
| Vite 9bf54fbb0d5b51cafc6032c589d466df2a3f1021 | 1697 | 7 | 1891 | 0 | 145 | 0 | 33375 | 3618 |

Both runs had zero operational extraction failures. The final measured run took
10.342s in Go's test report (Wash subtest 6.78s, Vite 3.55s), including per-object Git
processes; this is not a standalone resolver benchmark. Independent baseline
review and package review remain acceptance gates owned by the orchestrator.
