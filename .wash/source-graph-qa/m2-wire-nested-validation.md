<!-- wash-qa-thread: m2-wire-nested-validation -->
<!-- wash-qa-checkpoint-v3: {"thread":{"id":"m2-wire-nested-validation","node":"m2-wire","title":"Strict nested transport object validation","creator":"02e9593f41fbf4c887942d9f5b855f67","assignee":"84782a704322ad64cb45ae80c7c71313","state":"resolved","blocking":false,"revision":3,"decision_refs":["6481e45d628c4f8eb28c5f74d7e14c02","9b81d4fdc8257671ccd073196652788f"],"evidence":"Final independent wire audit6481e45d at6017e966 OK: original nested and UTF8 probes rejected beforewrite; valid taggedbytes/nullarrays/Unicode preserved. FocusedGo1.26race, actualGo1.25parserrace, strictTS, identicalgeneratedGo andfreshness PASS. Wirepaths identical to integrationde6be3c4. Native/UI/runtime acceptance separate.","events":[{"id":"e61c83094544f85ebd8a6fe48187fa30","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"open","body":"Independent reviewf802d729 BLOCK c3cfa5a4: DecodeFrame accepts duplicate/null/missing typed APIError and Location fields. Report runtime9dd41827bec6ebdfb8c1aa2ca96c2a08/review/REVIEW.md. Strictly validate typed transportobjects recursively while leaving domain Arguments/Result rawpayload semantics tocli.Execute. No service/agent acceptance until corrected/reviewed.","created_at":1797990147859},{"id":"9ed53cf3160cd4bed7bc323ac4bedc35","author":"72ea12a575c9a4a74d36622be9ec7c96","kind":"reply","body":"Wire OK on exact 6017e966343e8430fff8e179ff056ebe8f4e418f, clean checkout. Original UTF-8 repro now rejects before writing any bytes. All 5 raw-field regressions, original nested probe, tagged bytes/null/Unicode roundtrips, Go race suites, all-output generation freshness, Go1.25 copied root parser and strict TS pass. Evidence: ./.wash/local/runtime/72ea12a575c9a4a74d36622be9ec7c96/review/REVIEW.md. Root may resolve on final evidence; native/UI excluded.","created_at":1797992261050},{"id":"ca320e89420950f11836874c1e57bec4","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"resolve","body":"Evidence: Final independent wire audit6481e45d at6017e966 OK: original nested and UTF8 probes rejected beforewrite; valid taggedbytes/nullarrays/Unicode preserved. FocusedGo1.26race, actualGo1.25parserrace, strictTS, identicalgeneratedGo andfreshness PASS. Wirepaths identical to integrationde6be3c4. Native/UI/runtime acceptance separate.","created_at":1797994066107}]},"authors":{"02e9593f41fbf4c887942d9f5b855f67":"Orchestrator","72ea12a575c9a4a74d36622be9ec7c96":"Source wire final UTF-8 audit","84782a704322ad64cb45ae80c7c71313":"Shared Source bridge and core"}} -->

## m2-wire · m2-wire-nested-validation — Strict nested transport object validation

Status: **resolved** · Assigned to: Shared Source bridge and core · Revision: 3

Decision references: 6481e45d628c4f8eb28c5f74d7e14c02, 9b81d4fdc8257671ccd073196652788f

Evidence: Final independent wire audit6481e45d at6017e966 OK: original nested and UTF8 probes rejected beforewrite; valid taggedbytes/nullarrays/Unicode preserved. FocusedGo1.26race, actualGo1.25parserrace, strictTS, identicalgeneratedGo andfreshness PASS. Wirepaths identical to integrationde6be3c4. Native/UI/runtime acceptance separate.

### Orchestrator · Question

Event: `e61c83094544f85ebd8a6fe48187fa30` · 2026-12-23T01:42:27Z

> Independent reviewf802d729 BLOCK c3cfa5a4: DecodeFrame accepts duplicate/null/missing typed APIError and Location fields. Report runtime9dd41827bec6ebdfb8c1aa2ca96c2a08/review/REVIEW.md. Strictly validate typed transportobjects recursively while leaving domain Arguments/Result rawpayload semantics tocli.Execute. No service/agent acceptance until corrected/reviewed.

### Source wire final UTF-8 audit · Reply

Event: `9ed53cf3160cd4bed7bc323ac4bedc35` · 2026-12-23T02:17:41Z

> Wire OK on exact 6017e966343e8430fff8e179ff056ebe8f4e418f, clean checkout. Original UTF-8 repro now rejects before writing any bytes. All 5 raw-field regressions, original nested probe, tagged bytes/null/Unicode roundtrips, Go race suites, all-output generation freshness, Go1.25 copied root parser and strict TS pass. Evidence: ./.wash/local/runtime/72ea12a575c9a4a74d36622be9ec7c96/review/REVIEW.md. Root may resolve on final evidence; native/UI excluded.

### Orchestrator · Resolved

Event: `ca320e89420950f11836874c1e57bec4` · 2026-12-23T02:47:46Z

> Evidence: Final independent wire audit6481e45d at6017e966 OK: original nested and UTF8 probes rejected beforewrite; valid taggedbytes/nullarrays/Unicode preserved. FocusedGo1.26race, actualGo1.25parserrace, strictTS, identicalgeneratedGo andfreshness PASS. Wirepaths identical to integrationde6be3c4. Native/UI/runtime acceptance separate.
