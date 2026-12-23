# Extraction contract and measured limits

`New() *Extractor` implements `model.Extractor`; `NewResolver() *Resolver`
implements `model.Resolver`. Constructors need no configuration. Values are
stateless and usable concurrently. Extraction emits `Version`, `GrammarVersion`
and `ResolverVersion`; callers must use these in manifest/reuse configuration.
Extraction uses the existing pinned gotreesitter. Overview also uses the authorized
BurntSushi/toml v1.6.0 parser.

Every eligible input retains all source bytes in owned, contiguous chunks.
Registry detection is used only when the caller supplies no language override.
Definitions use the registry's resolved tags query. Eight explicit syntax packs
(Go, Python, JavaScript, TypeScript, TSX, Rust, C and C++) record written call
expressions/receivers and import statements. Other grammars may supply tag calls.
All capability dimensions are explicit. Query compilation failures retain text
and diagnostics; parser operational failures abort extraction. Syntax recovery
retains facts with a parse_error diagnostic. Parser cancellation is wired to the
context; query execution checks cancellation between cursor matches, and cursor budget
exhaustion aborts extraction. Range lookups use one line index, and scope
assignment uses sorted extents instead of pairwise searches.

Definition spans create lexical containers. These are not a complete binding
model: block scopes, parameter/local bindings and compiler build selection are
not modeled. The batch resolver recomputes all edges and only confirms file
containment. Calls/imports remain unresolved, including unique name matches.
Consequently it needs no lookup dependency cache and cannot produce confirmed
callers. No language is advertised as fully definition/call/import capable.

Tests cover eight language fixtures (including Elixir/Erlang), exact byte-range
round trips, malformed recovery/text preservation, unsupported text, owned bytes,
parallel determinism, file identity, receiver/import facts, shadowing safety and
resolver batch ordering. The corpus tests are measurements, not recall oracles.
`CODEINDEX_CORPUS` enables tests against the prepared pinned corpus; the standard
test run skips those local-path-dependent measurements.

Baseline checks are in `corpus-check.txt` and `redoubt-check.txt`; the corrective
v2 run, including size/cancellation measurements and forced query/parser limits,
is in `v2-review-check.txt`. All 758 tracked
Redoubt .ex/.exs/.erl files were measured: 126 .ex / 2262 definitions; 44 .exs /
233 definitions; 588 .erl / 12346 definitions. None reported parse errors or
operational failures. This establishes extraction coverage, not semantic recall.

Accepted-prefix parsing (extractor v6): the pinned parser distinguishes a
completed deterministic C-parity prefix (`accepted_prefix`) from operational
aborts. Such a file is published as `text_only`, with all source bytes retained
in chunks, every syntax/resolution capability unsupported for that file, and no
syntax facts or inferred links. `parse_accepted_prefix` warns over the suffix
`[root.EndByte(), source length)`. Other early stops, parser errors, nil trees or
roots, and cancellation still fail extraction. Recovered full trees retain the
existing behavior. No grammar or source-language override is applied.

Run the generated regression and optional exact Prometheus fixture integration:

```
CODEINDEX_PROMETHEUS_YAML=/path/to/prometheus/cmd/promtool/testdata/rules_large.yml go test ./extract -run 'Test(AcceptedPrefix|PinnedPrometheusAcceptedPrefix|PrefixResourceAndCancellation)' -v
```

The optional fixture is hash-checked against source pin
`a207b18efa17111cde9efef8db1ed63fe5d22f8c`. Both fixtures exercise real
extract/store/engine publication, suffix search and inspection, byte-exact chunk
reassembly, explicit capability/disposition/coverage, absence of inferred links,
and repeated/refresh/clean logical-fact equality (excluding operational stat
metadata).
