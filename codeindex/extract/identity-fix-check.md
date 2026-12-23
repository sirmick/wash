# File scope identity publication regression

Base: `ca8b6913fc30bf307ba425a0bc466c9b9526bfa3`.

Root cause: `assignScopes` computed the file ScopeID using an empty name.
`fileMeta` subsequently stored encoded Go package/export metadata in Scope.Name
without changing that ID. Store validation correctly recomputed the ID from the
final name and rejected publication. Child scope parents and root-level
Definition.Scope/Reference.Scope also retained the old identity.

Fix: recompute metadata-bearing scope IDs and replace all inbound scope links
before returning extraction results. Definition/reference IDs do not include
scope IDs and need no further remapping. Resolver receives only final scope
identities; its positive and negative dependencies copy Reference.Scope.
Metadata remains intact. Extractor version advances to tags-scopes-links-v5;
resolver algorithm/version and grammar pin are unchanged. Existing extraction
reuse must use the new version. No model, store validation, or engine changes.

## Evidence

All commands ran from this checkout using the committed public module pins,
`GOMODCACHE=/tmp/codeindex-contract-modcache` and
`GOCACHE=/tmp/wash-index-research/cache` (no local dependency replacements).

Before applying the fix, with the new public integration regression:

```
go -C codeindex test ./extract -run TestCanonicalPublication -count=1
--- FAIL: TestCanonicalPublication
    --- FAIL: TestCanonicalPublication/forward
        Put(lib/lib.go): invalid_argument: noncanonical or duplicate fact ID
    --- FAIL: TestCanonicalPublication/reverse
        Put(main.go): invalid_argument: noncanonical or duplicate fact ID
FAIL
```

After the fix:

```
go -C codeindex test ./extract -run TestCanonicalPublication -count=1
ok github.com/sirmick/wash/codeindex/extract 0.055s

go -C codeindex test ./...
PASS: cli, extract, history, mcpserver, model, overview, scan, store
cli/clitest: no test files

go -C codeindex test -race ./...
PASS: cli, extract, history, mcpserver, model, overview, scan, store
cli/clitest: no test files
```

The regression uses actual Extract -> Put -> Resolve -> Commit -> Facts ->
Resolve and Snapshot.Related. It checks every file/definition/reference/scope/
chunk/edge identity and uniqueness, all scope parents and definition/reference
scope links, positive and negative dependency scopes, and edge endpoints and
provenance evidence. Go module/import/export call metadata and JS/TS import and
lexical call metadata survive storage. Fresh stores with reversed extraction and
publication order produce identical facts, resolution, and revision.

Limits: this checkout has no engine package, so the engine owner's integrated
scan must be retested separately. Environment-gated corpus tests (CODEINDEX_CORPUS
and CODEINDEX_LINK_CORPUS) were skipped; no whole-corpus or target cross-build
claim is made. Race tests ran on the current host only.
