# Reviewer follow-ups

**PASS: fixture harness checks. BLOCKED: index/product acceptance.**
Parent `bb31ac7ac97327c51730cf467bc12eb36436660f`; correction assignment
`8954062756ca93f8b607b8a5d09363bb`, request `source-graph-scenarios-review-followups`.
Read reviewer detail `/tmp/scenarios-review-8b001d3d.md`. This adds the requested
maintenance fixes to the content-derived reproducibility correction and ctime probe.

- Missing/non-executable adapter launch errors now persist the checkpoint, metadata,
  FAIL result, exit 127 and actual OSError text before aborting. Raw adapter stdout
  is also retained for response-shape failures.
- Adapter validation explicitly requires an object, valid string status, evidence
  list containing strings/objects, and gaps list containing strings. No assertion
  controls protocol validation; optimized Python rejects the same invalid responses.
  This validates transport shape, not the truth of reported acceptance results.
- Root commits now have an explicit empty-tree addition delta with null parent and
  ordinal. Existing ordered merge-parent deltas are unchanged. The root regression
  checks the exact alpha.py/app.py/beta.py additions.

Executed, all exit 0:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify-adapter.py \
  --root /tmp/sourcegraph-adapter-followup-1
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-review-followup-1 --repeats 5 --timing
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-review-followup-2 --repeats 5 --timing
```

Adapter regression: **63 checks passed**. Ten invalid launch/response cases each
ran under normal and optimized Python: missing executable, non-executable file,
invalid JSON, non-object JSON, missing key, invalid status, non-list evidence,
invalid evidence item, non-list gaps, invalid gap item. All 20 builder processes
exited 1 and preserved FAIL plus checkpoint/metadata; launch errors preserved
OSError text, other errors preserved original stdout. Three valid status shapes
were accepted by the validator. Stubs invoke no index.

Source/Git regression: **52 checks passed in each run**, including ten independent
builds, exact root additions, all previous source transitions, forced-clean status,
natural same-second/delayed probes and 13 connectivity checks per run. All ten
canonical manifests match SHA-256:

`1d4c41dc1370de354d554b2a31bf761d3943e2f16e9652ede7d323f57c649782`

This hash intentionally differs from the preceding correction because every root
commit now includes its empty-tree delta. It is not a source-content omission.
`review-followup-verification.json` retains full reports, adapter stderr/stdout and
probe observations. Raw repos/results remain at the command roots. Original failing
evidence and earlier correction reports remain intact, including the original
porcelain race and its ctime-boundary explanation.

Only scenarios assets changed. No production code, owner or pinned corpus mutations,
network access or inference. Adapter timeout remains unexecuted; real refresh,
rollback/cancellation, root-history API retrieval and all integrated index acceptance
remain BLOCKED. The harness is ready for independent review of this new tip.
