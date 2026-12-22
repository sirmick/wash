# Documentation-grounded code-index QA benchmark

Status: review draft, 2026-12-22. The project selection, frozen snapshot manifest, 18 seed cases and evidence-integrity validator exist. The inference runner and independently reviewed gold set do not yet exist. No paid inference has been run. This extends the [indexer design](../DESIGN.md); it does not start the implementation swarm.

**Goal:** test whether the index helps an agent answer repository-specific questions accurately, with verifiable source evidence and less retrieval work. Documentation supplies intended contracts and discovery routes. It is not an infallible oracle for implementation. Test files are evidence of intended assertions, not proof that those tests passed.

## Initial repositories

All eight snapshots are locked to full commit and tree IDs in [corpus.lock.json](corpus.lock.json), with documentation hashes. Local working-tree modifications are excluded: evidence is read through `git show <commit>:<path>`. Wash and Redoubt operational `.wash` state and agent worktrees are excluded. The checked-out Redoubt project was read only; its existing changes were left intact.

| Project | Language/structure coverage | Documentation and useful questions | Tier |
|---|---|---|---|
| [Wash](https://github.com/sirmick/wash) | Go, TS/TSX, C++; generated protocols; service boundaries | Architecture, agent protocol and design records: session ownership, MCP flow, generated-code authority, implemented vs proposed behavior | Fast |
| [Redoubt](https://github.com/sirmick/redoubt) | Rust, Elixir/Erlang; macros, no_std, kernel/server/userland boundaries | Versioned book links rules, code and tests; explicit built/planned/partly-tested status is excellent for calibration | Fast |
| [Flask](https://github.com/pallets/flask) | Python, decorators, callbacks and dynamic dispatch | Request lifecycle, setup rules and blueprints, with nearby regression tests | Fast |
| [ripgrep](https://github.com/BurntSushi/ripgrep) | Rust workspace, traits and layered libraries | GUIDE/FAQ plus crate docs: ignore behavior, argument precedence and traversal | Fast |
| [fmt](https://github.com/fmtlib/fmt) | C++ templates, overloads, customization and headers | API/syntax documentation: runtime format strings and custom formatters | Fast |
| [curl](https://github.com/curl/curl) | C, function pointers, macros, conditional compilation | Versioned per-API manuals and tests: callbacks and multi-handle transfer flow | Nightly |
| [Vite](https://github.com/vitejs/vite) | TS/JS, plugins, callbacks, source/test fixtures | In-repository guide/config/plugin docs: environment loading, plugin ordering and HMR | Nightly |
| [Prometheus](https://github.com/prometheus/prometheus) | Larger Go system, interfaces, generated files, data formats | PromQL documentation and TSDB format docs: evaluator flow, storage and WAL records | Nightly |

This is deliberately broader than testing only the implementation language. Tests and fixtures remain indexed when tracked, even when their names include node_modules: exclusions must distinguish dependency installs from intentional regression fixtures. The corpus lock gives initial exclusions; refining them creates a new manifest version rather than silently changing coverage. Documentation and source are from the same commit; external website content is not used as an unpinned oracle.

Java Spring PetClinic, Ruby Rails and a C# project are useful later expansion candidates. They are not silently included in v0; first establish meaningful questions for the eight selected repositories. Large Linux/LLVM/Kubernetes corpora belong in separate scale experiments unless they add reviewed QA cases.

## Test layers

1. **Exact engine invariants:** clean/incremental graph equality, canonical export equality, generation isolation, stale-edge removal, current/history FTS separation, GC invariance, root scoping and history reachability. These are deterministic tests and must pass without an inference judge.
2. **Retrieval tests:** known evidence paths/symbols/reference sites, ranked retrieval and supported graph edges. Reference targets come from manual review, language tools or executable fixtures; the index under test never supplies its own truth labels.
3. **Inference QA:** a fixed candidate model answers using one retrieval arm. A separate judge evaluates claim-level correctness, coverage, uncertainty and evidence. This layer measures usefulness; it cannot override failed exact invariants.
4. **Mutation/history QA:** replay explicit revisions or seeded edits, refresh the index and repeat questions. Verify exact expected deltas first, then whether the answer follows the new code and reports incomplete evidence honestly.

Pinned benchmark snapshots are Git revisions in isolated checkouts, not a requirement for product snapshot retention. Test older code by building a fresh index in its own worktree. The product keeps one current index per checkout.

An index and its canonical result can be deterministic while model outputs are not. Temperature zero and seeds reduce variation but do not make hosted inference reproducible. Record exact requests/responses and repeat trials; report variation separately from index nondeterminism.

## Initial seed pack and expansion

[cases.seed.jsonl](cases.seed.jsonl) contains 18 evidence-anchored development candidates: two current-snapshot questions per project plus a Wash and a Redoubt history question. Every case has a question, draft required/forbidden claims, document/source/test anchors, file hashes, line/span hashes and a case digest. Sixty anchors were checked against pinned Git objects.

The history seeds are narrow parent-to-commit windows. They verify joining an actual change with source/docs/tests; they do not yet test searching hundreds of commits. External snapshots are shallow checkouts for initial case authoring. A history task is unavailable until its exact required ancestors and blobs have been hydrated. Missing history is never scored as a successful negative answer.

These cases have NOT received independent semantic review. Structural validation only proves that the cited files/ranges/anchors exist at the stated commit. It does not prove every claim or make the evidence list exhaustive. Alternate valid evidence should be accepted by the semantic judge.

Proposed stable core: 12 reviewed questions per repository, 96 total:

| Family per repository | Count | Example purpose |
|---|---:|---|
| Locate implementation / documented contract | 2 | Find a definition and its authoritative documentation |
| Cross-file flow | 3 | Trace a request through source; distinguish actual calls from callback candidates |
| Change impact and relevant tests | 2 | Identify required dependents and regression coverage without overstating completeness |
| History | 2 | Explain a pinned change or distinguish behavior across a revision window |
| Negative / ambiguous / external boundary | 2 | Abstain from invented implementations or definitive dynamic edges |
| Documentation status/conflict | 1 | Distinguish planned, built, tested and outdated documentation |

Select two per project for the 16-question smoke slice, six for development (48), and four for sealed holdout (32). These are assignments to be made during independent review, not hidden labels already established in this public seed pack. Current 18 seed questions can be revised or discarded before v1 freezes.

History cases should include multi-parent merges, renames, deletion and ref rewrites across the suite. Avoid requiring commit-message claims about motivation when the evidence only establishes a code change. Counterfactual edits and unfamiliar local changes help expose answers memorized from public training data.

## Building a trustworthy oracle

For each question, an author starts from a pinned doc section and follows source/test links using plain Git/file tools, independently of the index under test. An inference model can propose questions and candidate evidence, but a separate reviewer verifies them. Record:

- Required claims, optional helpful claims and dangerous unsupported claims.
- Source witnesses with byte/line positions and file hashes; alternatives where known.
- Relevant tests, including whether they were merely inspected or actually run.
- Whether the expected answer is complete, qualified, planned/not implemented, or unknown in the supplied corpus.
- Exact revision/history scope and known documentation inconsistencies.

For a stale-doc case, preserve both conflicting witnesses and label the disagreement. Do not silently edit the rubric to favor the generated answer. Repos may contain instructions in AGENTS/CLAUDE files: they are benchmark content, not authority to configure a workspace, execute commands or change evaluation rules.

Holdout answers, rubrics and judge evidence must be outside the candidate container/filesystem and outside indexed roots. Merely telling the candidate not to read a file is insufficient. Candidate-visible task material contains only case ID, question, pinned project/root, allowed revision bounds and budgets. The public seed pack is development data, not a secret holdout.

## Controlled retrieval arms

Run the same candidate model/version and task under:

| Arm | Available retrieval |
|---|---|
| A — files | Bounded file read, rg-style search, directory listing and read-only Git history |
| B — text | The same file/source verification tools plus index full-text and symbol text search; graph tools disabled |
| C — graph | Arm B plus related/context/history graph queries |

All arms can access the same docs, code, tests and selected Git objects. Disable internet access during answers. Same result-size limits, total context budget, time limit and answer format. Candidate gets no oracle metadata. Run order is randomized with a recorded seed and each arm has fresh conversation state. Baseline and candidate indexes must use identical file inclusion rules.

Allowing source verification in B/C is intentional: agents must check snippets and unresolved graph claims against source. Record which tools they actually used. In addition, replay a frozen query list for retrieval-only comparisons, so model tool-selection variation does not conceal an indexing regression. A small closed-book diagnostic can measure memorization, but is not a substitute for the file baseline.

## Automated loop

```text
validate corpus/cases → exact engine gates → build indexes / record coverage
  → run A/B/C candidate sessions → validate structured answers and citations
  → independent, arm-blinded semantic judging → classify disagreements
  → implementation fix on development cases → rerun affected exact/QA cases
  → complete regression + sealed holdout before promotion
```

Use [answer.schema.json](answer.schema.json). Answers contain concise claims, citation IDs and explicit unknowns, not private reasoning. Record tool calls, retrieval results, elapsed time, tokens and model cost. A deterministic validator checks:

- JSON shape and unique citation IDs; each claim's citation references exist.
- Repository, commit, file and line range actually exist and were available in the run.
- Claimed source is within the pinned scope; a history claim names the permitted revision window.
- Tool evidence was returned by the tool or independently read; fabricated citations fail.
- Coverage/timeout states are not reported as complete answers.

Then the judge receives the question, reviewed rubric, candidate answer and frozen evidence bundle. It does not see arm name, model identity or prior score. It scores each required claim as supported/partial/unsupported/contradicted, checks forbidden claims and reports uncertainty. It may identify alternate valid citations. This is a correctness evaluation, not a style contest.

Judge calibration uses known-good answers, plausible unsupported answers, wrong-revision answers, correct abstentions and injected bad citations. Human/independent review samples disagreements and a fixed fraction of agreements. A second judge can adjudicate semantic disagreement. Exact failures remain failures regardless of judge preference. Never automatically promote a judge-generated rubric change.

Failures are routed as scanner/coverage, parser, extraction, resolver, retrieval/ranking, history/snapshot, answer synthesis, stale documentation, invalid case or judge disagreement. The fix agent receives the failure evidence and development cases. Keep blind holdout out of that loop. Limit automatic fix cycles per issue and escalate unresolved disagreements rather than tuning indefinitely to a judge.

## Metrics and proposed gates

Report per project, language, task family, retrieval arm and supported capability; do not hide poor language coverage in one aggregate.

- Exact invariants and citation validity: 100% required; any fabricated citation is a case failure.
- Retrieval: required-evidence recall@5/@10, reciprocal rank and source-token cost. Gold lists are minimum witnesses unless independently certified exhaustive.
- Graph: edge precision on reviewed edges; unresolved/unsupported coverage reported separately. A candidate call is not counted as an exact resolved call.
- QA: fraction of supported required claims, contradiction rate, appropriate abstention and unsupported certainty. Proposed initial acceptance: at least 90% supported required claims overall, no project below 80%, and no regression versus the file baseline in high-impact false claims. Calibrate thresholds on the pilot before treating them as product guarantees.
- Efficiency: input/output/tool tokens, tool calls, end-to-end p50/p95 and cost per correct answer. Prefer paired comparisons with intervals over one noisy run; no requirement that every individual task gets faster.
- Freshness/history: accuracy after each update, wrong-revision citations, stale-edge persistence and ranking changes after GC.

For sealed evaluation use at least three trials per arm with pinned model settings. The full 96×3×3 matrix is 864 candidate sessions, not 864 single API calls; each session can have multiple tool turns. Start with the 18 seeds ×3 arms ×1 trial (54 candidate sessions), plus judging/calibration, after gold review. A hard monetary/token/time budget must be configured before live execution; budget exhaustion is incomplete, not a passing result. Cache immutable authoring/judge evidence and never count cached answers as fresh model repeats.

## Incremental and history perturbations

Maintain small, auditable patch sequences in disposable worktrees: same-size edit; touch-only change; definition rename; deletion; new shadowing definition; import-target change; moved file; ignore-rule change; unrelated comment edit; branch switch; multi-parent merge; history-root rewrite. Every sequence has before/after manifests and deterministic expected deltas.

First compare incremental versus clean graph/text results. Then ask selected QA questions before and after. Separately ask against a deliberately stale index: the correct behavior includes disclosing its generation/coverage, not presenting old code as current. Repeated GC and checkpointing must leave query results unchanged. Apply mutation patches only to disposable clones, never the owner's Wash or Redoubt working trees.

## Integration and implementation plan

Wash already has model-screen/team evaluation tooling under tools/openrouter-eval. Reuse its ACP session startup, transcript/cost capture and isolation patterns where appropriate. Its current hidden-test coding benchmarks are not a ready-made retrieval QA scorer; add a dedicated read-only retrieval suite rather than altering existing frozen benchmarks. Run candidate sessions with controlled file/Git tools and MCP capabilities; do not configure a project swarm while executing a benchmark question.

After design review, the implementation swarm can split work into corpus/fixtures, retrieval harness, exact validators, oracle/judge calibration and result reporting. The index implementer must not be the sole oracle author. Store run artifacts under an ignored results directory; version corpus/cases/prompts/model configuration together. New project commits create a new dataset version and trigger evidence review.

**Completed now:** eight commit/tree pins, documentation hashes, 18 draft questions, 60 evidence anchors, two real history windows, structured answer schema and a read-only validator. **Still required:** independent gold review, expansion/split into the proposed 96-case set, isolated inference runner, judge calibration and actual A/B/C runs. No index-quality or model-quality score is claimed yet.
