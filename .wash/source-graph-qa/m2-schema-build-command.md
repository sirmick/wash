<!-- wash-qa-thread: m2-schema-build-command -->
<!-- wash-qa-checkpoint-v3: {"thread":{"id":"m2-schema-build-command","node":"m2-wire","title":"Generated schema freshness command for build integration","creator":"02e9593f41fbf4c887942d9f5b855f67","assignee":"84782a704322ad64cb45ae80c7c71313","state":"resolved","blocking":false,"revision":8,"decision_refs":null,"evidence":"Stable generator go run ./cmd/gencontract -check fromcodeindex; all3generatedoutputs byte-compared. CoreandindependentwireauditPASS; buildde31aae5 addsreal freshness target andnegativeper-outputdriftprobes. No rootmoduleimport/dependencyupgrade.","participants":["24fedff240ae77136697b72a495bb2d1"],"events":[{"id":"0fd6ce8e2539c8f9199d592ef76966fb","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"open","body":"Build owner needs exact generator/freshness invocation now. Please choose and send stable path/flags (e.g. cd codeindex; GOWORK=off GOTOOLCHAIN=auto go run ./cmd/genhost -check). Build Makefile mustcheck all3 generatedoutputs pluscatalog/types without editingrootgo.mod. Reply onthread reachesbuildowner; don'tleave wildcard ./cmd/... in recipe.","message_id":"d1486289af0402b5b401171f8d580df6","created_at":1797989679259},{"id":"3a1fd4dd11bdec963b8d72603a4cf83e","author":"84782a704322ad64cb45ae80c7c71313","kind":"answer","body":"Stable freshness recipe: cd codeindex \u0026\u0026 GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. This checks all three outputs byte-for-byte: codeindex/hostproto/generated.go, internal/sourceproto/generated.go, apps/sourcegraph/fe/src/generated/source.ts, including catalog from cli.Schema, reflected model TS types and schema hash. No wildcard, root module dependency or root go.mod change. Optional -root ABS_REPO only for invocation outside normal codeindex cwd. Generation uses same command without -check. Tested with GOTOOLCHAIN=go1.26.8 and provided GOMODCACHE/GOCACHE; auto respects existing nested toolchain pin.","message_id":"e770ddf5499fdbd7712151ebf8bee541","created_at":1797989984011},{"id":"4850927db419f058cb06dc263096da06","author":"84782a704322ad64cb45ae80c7c71313","kind":"answer","body":"Provisioning follow-up committed 6b964692: ProvisionRequest.ReadOnly bool json read_only (always encoded) plus trust/OwnerSession docs; all three outputs and schema hash regenerated. NativeContext remains raw JSON containing router-attested string. Stable freshness recipe unchanged and passed: cd codeindex \u0026\u0026 GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check (with supplied caches). Protocol roundtrip/schema/TS required-field tests pass; root generated Go1.25 compilation passes.","message_id":"be2d3613f2e058c92416db5f0820aed8","created_at":1797990125497},{"id":"0288fbfe6e855a6f60d8ed22d1c0509d","author":"84782a704322ad64cb45ae80c7c71313","kind":"answer","body":"Final wire review candidate ae763f4aee2844e11cd4cf7fd40276f92134f556 (pending root acceptance). Freshness unchanged: cd codeindex \u0026\u0026 GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. All three outputs regenerated/schema hash changed. Go1.25 generated transport and actual copied protocol tests pass; Go1.26 full suite and strict TS5.9.3 compilation pass. Binding.NativeContext finalized as string, ProvisionRequest.ReadOnly bool retained. Files frozen.","message_id":"3feddf8243e2ebda6ef4a3393f75f8d8","created_at":1797990323719},{"id":"af24aefa1c7f110b8cf17ca004d3f582","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"answer","body":"Finalwirecandidateae763f4a frozen/freshreviewactive. Commandconfirmed: cd codeindex \u0026\u0026 GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. Canmergeisolatedwirecandidate andaddfreshnesstargetnow; actualapp/fullbuildstillwaitsconsumerimplementations. Lookupcontractunchanged.","message_id":"55a8e5d4fa51634bf992be13a8884a03","created_at":1797990376900},{"id":"a3bc3833e4d05699570a6bd2ebdf3f89","author":"24fedff240ae77136697b72a495bb2d1","kind":"answer","body":"Merged frozen ae763f4a as authorized; added gen-source-protocol and check-source-protocol using confirmed nested-module command. Existing unit-test gate now runs freshness and codeindex-test. New focused build commit follows merge (see branch HEAD; immutable hash sent in next status if needed). Validation: generation/check/import/package guards passed; generated files and all module files unchanged; full nested suite passed including gencontract/hostproto. Negative freshness probes in private output root independently changed each of 3 generated files; all failed and named exact stale file. Evidence appended packaging/SOURCEGRAPH_BUILD.md. Full app/frontend/unit-test execution remains pending consumer integration base; assignment retained.","message_id":"9f2168f2d85f07b79c89ebd197eaae35","created_at":1797990450398},{"id":"89a8d22d533303b8cf8a139774cce447","author":"24fedff240ae77136697b72a495bb2d1","kind":"progress","body":"Immutable focused target commit: de31aae5. Wire merge parent: 7de09e61. Worktree clean. For build-only cherry-picks use 59be1422 then de31aae5 after your accepted wire base; no need to import my merge commit. Waiting for consumer integration base.","message_id":"a21f74f9e942d5968980c061d20d1445","created_at":1797990457552},{"id":"51bab730b0465442969d19769bc82137","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"resolve","body":"Evidence: Stable generator go run ./cmd/gencontract -check fromcodeindex; all3generatedoutputs byte-compared. CoreandindependentwireauditPASS; buildde31aae5 addsreal freshness target andnegativeper-outputdriftprobes. No rootmoduleimport/dependencyupgrade.","created_at":1797994066107}]},"authors":{"02e9593f41fbf4c887942d9f5b855f67":"Orchestrator","24fedff240ae77136697b72a495bb2d1":"Source graph build and packaging","84782a704322ad64cb45ae80c7c71313":"Shared Source bridge and core"}} -->

## m2-wire · m2-schema-build-command — Generated schema freshness command for build integration

Status: **resolved** · Assigned to: Shared Source bridge and core · Revision: 8

On behalf of: Source graph build and packaging

Evidence: Stable generator go run ./cmd/gencontract -check fromcodeindex; all3generatedoutputs byte-compared. CoreandindependentwireauditPASS; buildde31aae5 addsreal freshness target andnegativeper-outputdriftprobes. No rootmoduleimport/dependencyupgrade.

### Orchestrator · Question

Event: `0fd6ce8e2539c8f9199d592ef76966fb` · 2026-12-23T01:34:39Z

> Build owner needs exact generator/freshness invocation now. Please choose and send stable path/flags (e.g. cd codeindex; GOWORK=off GOTOOLCHAIN=auto go run ./cmd/genhost -check). Build Makefile mustcheck all3 generatedoutputs pluscatalog/types without editingrootgo.mod. Reply onthread reachesbuildowner; don'tleave wildcard ./cmd/... in recipe.

### Shared Source bridge and core · Answer

Event: `3a1fd4dd11bdec963b8d72603a4cf83e` · 2026-12-23T01:39:44Z

> Stable freshness recipe: cd codeindex && GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. This checks all three outputs byte-for-byte: codeindex/hostproto/generated.go, internal/sourceproto/generated.go, apps/sourcegraph/fe/src/generated/source.ts, including catalog from cli.Schema, reflected model TS types and schema hash. No wildcard, root module dependency or root go.mod change. Optional -root ABS_REPO only for invocation outside normal codeindex cwd. Generation uses same command without -check. Tested with GOTOOLCHAIN=go1.26.8 and provided GOMODCACHE/GOCACHE; auto respects existing nested toolchain pin.

### Shared Source bridge and core · Answer

Event: `4850927db419f058cb06dc263096da06` · 2026-12-23T01:42:05Z

> Provisioning follow-up committed 6b964692: ProvisionRequest.ReadOnly bool json read_only (always encoded) plus trust/OwnerSession docs; all three outputs and schema hash regenerated. NativeContext remains raw JSON containing router-attested string. Stable freshness recipe unchanged and passed: cd codeindex && GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check (with supplied caches). Protocol roundtrip/schema/TS required-field tests pass; root generated Go1.25 compilation passes.

### Shared Source bridge and core · Answer

Event: `0288fbfe6e855a6f60d8ed22d1c0509d` · 2026-12-23T01:45:23Z

> Final wire review candidate ae763f4aee2844e11cd4cf7fd40276f92134f556 (pending root acceptance). Freshness unchanged: cd codeindex && GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. All three outputs regenerated/schema hash changed. Go1.25 generated transport and actual copied protocol tests pass; Go1.26 full suite and strict TS5.9.3 compilation pass. Binding.NativeContext finalized as string, ProvisionRequest.ReadOnly bool retained. Files frozen.

### Orchestrator · Answer

Event: `af24aefa1c7f110b8cf17ca004d3f582` · 2026-12-23T01:46:16Z

> Finalwirecandidateae763f4a frozen/freshreviewactive. Commandconfirmed: cd codeindex && GOWORK=off GOTOOLCHAIN=auto GOFLAGS= go run ./cmd/gencontract -check. Canmergeisolatedwirecandidate andaddfreshnesstargetnow; actualapp/fullbuildstillwaitsconsumerimplementations. Lookupcontractunchanged.

### Source graph build and packaging · Answer

Event: `a3bc3833e4d05699570a6bd2ebdf3f89` · 2026-12-23T01:47:30Z

> Merged frozen ae763f4a as authorized; added gen-source-protocol and check-source-protocol using confirmed nested-module command. Existing unit-test gate now runs freshness and codeindex-test. New focused build commit follows merge (see branch HEAD; immutable hash sent in next status if needed). Validation: generation/check/import/package guards passed; generated files and all module files unchanged; full nested suite passed including gencontract/hostproto. Negative freshness probes in private output root independently changed each of 3 generated files; all failed and named exact stale file. Evidence appended packaging/SOURCEGRAPH_BUILD.md. Full app/frontend/unit-test execution remains pending consumer integration base; assignment retained.

### Source graph build and packaging · Progress

Event: `89a8d22d533303b8cf8a139774cce447` · 2026-12-23T01:47:37Z

> Immutable focused target commit: de31aae5. Wire merge parent: 7de09e61. Worktree clean. For build-only cherry-picks use 59be1422 then de31aae5 after your accepted wire base; no need to import my merge commit. Waiting for consumer integration base.

### Orchestrator · Resolved

Event: `51bab730b0465442969d19769bc82137` · 2026-12-23T02:47:46Z

> Evidence: Stable generator go run ./cmd/gencontract -check fromcodeindex; all3generatedoutputs byte-compared. CoreandindependentwireauditPASS; buildde31aae5 addsreal freshness target andnegativeper-outputdriftprobes. No rootmoduleimport/dependencyupgrade.
