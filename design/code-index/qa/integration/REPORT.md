# Automated ingestion/evidence runner preparation

Historical preparation report. The completed execution result is in [FINAL_REPORT.md](FINAL_REPORT.md).

**READY for review of the driver; real corpus/index acceptance BLOCKED pending a new
assigned reviewed product.** Parent QA commit `682372c7e81ec88e44e48223ad8808de3bad8f84`.
Only integration assets changed; accepted preparation/scenario work remains intact.
No need to advance this branch to ca8b6913: the runner reads/builds an isolated archive
of the supplied module commit and does not import/edit production files here.

Delivered driver.py, oracle.go, scenario_adapter.py, test_driver.py and the invocation
runbook. Interfaces were read at frozen 09b9986c; export helper compilation used the
exact Git archive even after the provided checkout advanced to 4a95bb12. The runner
requires an explicit full commit and rejects a checkout that no longer matches it.

Executed preparation checks:

- Nine synthetic/stub tests passed under Python 3.14.4, both normal and `-O` (18 test
  executions, zero failures/errors in the final runs). Tests cover launch/exit/JSON/
  timeout evidence, binary argument failures, known-defective candidate refusal,
  stat-cache-clean changed bytes, declared CRLF without hiding actual edits,
  Vite/Elixir/Erlang disposition reconciliation, wrong root/revision/hash/excerpts,
  full stub overview/search/inspect/refresh/GC flow, and scenario artifact rejection.
  The full stub flow deliberately finishes BLOCKED, not product acceptance.
- Read-only preflight passed all eight pinned inventories: Wash 2590, Redoubt 6919,
  Flask 236, ripgrep 231, curl 4779, fmt 148, Vite 3069, Prometheus 1800. No scan ran.
- oracle.go and the reference CLI compiled successfully from exact archive
  09b9986ce612df3568f0804d983c5e17227e64bf using `go build -buildvcs=false`.
  Neither compiled binary was executed. These builds validate the bridge interface,
  not extraction correctness or acceptance of the known-defective candidate.

Retained initial failures matter: the moving candidate checkout failed expected-HEAD
validation; a CLI archive build without explicit -buildvcs=false failed ambient VCS
status discovery; exact raw-byte pin validation rejected curl's four declared-CRLF
Windows files. The revised preflight permits only matching declared-CRLF transforms
and retains actual working-byte hashes. A synthetic CRLF test also exposed unreliable
porcelain cleanliness; final validation uses staged-diff plus content/tree identity
and exhaustive filesystem inventory, preserving raw status only as observation.
These attempts and the final passing runs are retained under
`/tmp/sourcegraph-integration-preparation`; preparation-evidence.json points to raw
reports/logs and captures their hashes. There was no change to pinned corpus bytes.

Exact final test commands used QA_TEST_REPORT pointing respectively to
`/tmp/sourcegraph-integration-preparation/tests-normal-v3.json` and
`tests-optimized-v3.json`:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/integration/test_driver.py
PYTHONDONTWRITEBYTECODE=1 python3 -O design/code-index/qa/integration/test_driver.py
```

Read-only preflight was invoked via driver.preflight with the committed preparation
manifest and corpus lock; report corpus-preflight-v3.json. Compile command logs are
under frozen-build-vcs-explicit/commands. The earlier failed reports remain separate.

Known gaps sent early to the orchestrator: private precommit injection prevents real
controlled rollback/cancel tests; native Wash host attachment and semantic gold scoring
are not present. Corpus historical anchors, full paginated overview, CLI/MCP parity,
negative-history selector/replacement rejection and semantic edge validation remain
explicit gaps. Synthetic scenario adapter logic is implemented but only failure-path
provenance was executed in this preparation; its actual engine success paths require
the next assignment. No paid inference, product modifications, owner-tree changes,
corpus mutation, real query results, source indexes or M1 acceptance are claimed.
