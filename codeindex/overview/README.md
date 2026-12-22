# Pure overview

`Build([]model.FileFacts) model.OverviewResult` consumes facts/chunks only and
leaves root/revision/coverage metadata to the caller. Components carry file and
chunk evidence. Component IDs use `(Version, file ID, kind, declared name)` in
the `overview.component` domain. Results sort by ID and do not mutate inputs.

Recognized declarations: Go module/main and the argv0 dispatch pattern used by
Wash, Cargo workspace/package/lib/bin, syntax-checked Rust no_main/_start, Python project console
scripts, npm package/bin/main, and comment/string-aware CMake library/executable calls. TOML declarations use
BurntSushi/toml v1.6.0, including quoted keys and multiline values. Malformed
TOML produces no declarations.
Build conditions are not evaluated; CMake variable targets remain written text.
Manifest/script entries are components: no synthetic definition is invented to
populate EntryPoint.Definition. In particular Flask/Vite mappings remain visible
without claiming module/import resolution. Redoubt's no_main is a component;
its custom boot/linker route to init/kmain is not inferred. fmt remains a library
without a fake main. Overview is an inventory of declared candidates, not a
build-system interpreter. CMake macro expansion,
registration graphs and automatic component membership are incomplete.

V2 requires manifest-backed Rust binary paths and top-level function syntax for
main. Library/nested main functions are excluded. Go entries are checked with
the Go parser and preserve explicit build constraints; test/example paths are
labeled candidates. C/C++ main and Rust _start remain candidates because target
selection is not known. Evidence includes the source file and applicable Cargo
manifest in addition to the definition. Source syntax errors conservatively
suppress Rust/Go entrypoint classification.

V3 role and filename conditions (no model/API changes):

- Every entry includes `role=example`, `role=test-helper`, or `role=unknown` in
  Condition. No entry is automatically labeled primary. Recognized `example/`
  and `examples/` path segments imply an example candidate; `test/`, `tests/`,
  `e2e/fixtures/`, or a `_test.go` suffix imply a test helper candidate. Test helper
  takes precedence. These are path heuristics, not compiler or product intent.
- Recognized roles include `role_basis=path-heuristic` and provenance method
  `declared-syntax+path-role-heuristic`; file evidence identifies the path.
  Unknown roles use `role_basis=unclassified`. Existing candidate Kind suffixes
  remain, while Condition separates examples from helpers explicitly.
- Go filename suffixes use fixed Go 1.26 known OS/architecture name sets, version
  `go1.26-known-platforms-v1`, including retired names recognized by Go's filename
  rules. They preserve `_GOOS`, `_GOARCH`, `_GOOS_GOARCH` and optional `_test`
  constraints as `filename build tags=...`; the provenance method adds
  `+filename-build-tags`. These are tag expressions, not GOOS equality (e.g.
  Android can satisfy the linux tag). Unknown suffixes, including `unix`, are not
  platform names. Explicit build comments are retained alongside filename tags.
- Build conditions are never evaluated against the host. Results remain ordered
  by definition ID, so file arrival order cannot affect role/condition output.

`roles-review-check.txt` records pinned corpus assertions for all three Wash
paths, filename and role regression tests, and existing manifest/entry assertions.

V4 preserves all applicable Cargo manifest witnesses for a shared binary source
path, sorted and deduplicated before entrypoint construction. An explicit bin
and a conventional bin in another manifest cannot overwrite one another.

Only effective Go header directives appear in Condition: `//go:build` controls
when present, while legacy `// +build` directives require placement in the
initial line-comment header before a separating blank line. Block-comment text
and ignored package documentation comments are not active conditions. Invalid or
multiple modern directives suppress entrypoint classification conservatively.
`goheader_test.go` compares expressions to `go/build.Context.MatchFile` with fixed
Linux/amd64 and Windows/arm64 contexts; production does not evaluate build tags.
`header-target-review-check.txt` records these and the pinned corpus regressions.
