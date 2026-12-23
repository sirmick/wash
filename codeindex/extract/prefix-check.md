# Accepted-prefix correction evidence

Dependency unchanged: gotreesitter da7c6cf2afe6. The module's
internal/engine/ccore_bind.go:2211-2225 changes accepted to accepted_prefix only
for a truncated accepted root; :2391-2396 explicitly distinguishes deterministic
C-parity prefix completion from aborts. tree.go:3281 nevertheless includes it in
ParseStoppedEarly. The referenced docs/wasm file is absent from the local module;
the actual pinned production implementation was inspected instead.

Before correction, a direct parser/extractor probe reproduced:
- Exact Prometheus rules_large.yml: 1,168,055 bytes / 40,011 LF, root end 956,217,
  accepted_prefix; Extract returned `parse stopped early for rules.yml: accepted_prefix`.
- Generated 10,000-rule YAML: root end 688,104; same extraction error.

Source pin verified by git rev-parse:
a207b18efa17111cde9efef8db1ed63fe5d22f8c.
Fixture SHA256: 638a946a91220e2d61a96c505587dca3a74e21d7c6f3fdcd1c94a1a403e994a0.

After correction, executed from the assigned codeindex worktree:

```
GOMODCACHE=/tmp/codeindex-contract-modcache GOCACHE=/tmp/wash-index-research/cache CODEINDEX_PROMETHEUS_YAML=/home/mcloonan/wash/tmp/source-graph-corpus/prometheus/cmd/promtool/testdata/rules_large.yml go test ./extract ./engine ./store -count=1
```

PASS extract (1.572s), engine (1.341s), store (0.513s). Includes generated and
pinned real integration, existing recovered-tree tests, forced query/node/work
limit errors, and cancellation including the prefix fixture. Nil-tree and other
stop reason branches remain errors by inspection; no new fault injection for
memory/reuse/timeout/invariant stops. No cross-target or race run performed.

Private full initial scan: built cmd/codeindex and ran `scan` against the pinned
Prometheus checkout with NEW external DB. Exit 0, 39.56s tool wall time; discovered
and read 1800, reused 0; 32,405,145 bytes; indexed 1674, text_only 1, unsupported
116, binary 9, skipped/errors 0. YAML: 391 files, 390 parsed, 1 text_only; overall
24 recovered parse-error files. Revision:
9e27257938b21bb65be6042e9c4c0a25f7d1d03bb69570c5d752bd9a53a6c088.
This is a smoke check, NOT corpus acceptance; no corpus-wide answer QA,
refresh/clean comparison or GC check was performed. Isolated regression tests
cover refresh/clean equality. Original failure DB was never opened or modified;
pinned checkout git status remained empty after the scan.

Artifacts under
/home/mcloonan/wash/.wash/local/runtime/57273497f5420072057d8395ed1f9945/:
- prefix-tests.log
- prometheus-prefix-scan.log (complete result/coverage)
- prometheus-prefix-new.db (new private database)
- codeindex-prefix (built executable)
