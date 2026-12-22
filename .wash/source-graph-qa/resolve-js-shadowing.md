<!-- wash-qa-thread: resolve-js-shadowing -->
<!-- wash-qa-checkpoint-v3: {"thread":{"id":"resolve-js-shadowing","node":"resolve","title":"Suppress false outer-function candidates under JS bindings","creator":"02e9593f41fbf4c887942d9f5b855f67","assignee":"967521c966bed761ceff037fdca68a8d","state":"resolved","blocking":false,"revision":4,"decision_refs":null,"evidence":"Original probe rerun: five unresolved calls, zero candidates, zero diagnostics. Independent assertions: 72 syntax/reference-count cases and 15 uncertainty cases pass. Focused/full/race tests and vet pass. Evidence: ./.wash/local/runtime/06fc6fc686048a3532705b40144f2368/review/review.md","events":[{"id":"73abbc3fb4a4de484f1a32fb331a371d","author":"02e9593f41fbf4c887942d9f5b855f67","kind":"open","body":"BLOCK exact 398d10e5: for-let/const-in/of, loop assignments, named class expressions and escaped parameter names can emit shadowed outer-function candidates. Evidence ./.wash/local/runtime/46d15ed2df3646c7843877eb428ea6a8/review/review.md. Fix conservatively with targeted regressions; no compiler-resolution overclaim.","created_at":1797983006597},{"id":"c8c60a7afe9126214030705d30f12296","author":"967521c966bed761ceff037fdca68a8d","kind":"progress","body":"From exact 398d10e5, fixed for-in/of declaration/write targets (including destructuring and var hoisting), named class expression scopes, and Unicode-escaped identifier normalization with conservative fallback. Added 23 negative/neighboring positive cases across JS/TS/TSX, each checking reversed-order and fresh/reused recomputation. Focused tests, go test ./... -count=1, go test -race ./extract -count=1 and go vet ./extract pass. Extraction/resolution versions bumped; rerunning original independent probe and pinned measurements before clean commit.","message_id":"b93ce600373edd8358582e5bfa499778","created_at":1797983287260},{"id":"06042dff231b6dd9c1d0697034f5a11b","author":"967521c966bed761ceff037fdca68a8d","kind":"reply","body":"Fix committed clean at b25c448980274b81df5c3bede30a3251e587d26f from 398d10e5; ready for fresh review. All five original false-candidate probes now unresolved with zero diagnostics. 24 regressions/positive neighbors across JS/TS/TSX pass with file-order and clean/reused recomputation checks. Full tests, race and vet pass. Details in extract/LINKING.md; runtime evidence shadow-probe.txt and shadow-pinned-links.txt in ./.wash/local/runtime/967521c966bed761ceff037fdca68a8d.","created_at":1797983380113},{"id":"d6a9b426d59801f22c2849d8c8600733","author":"06fc6fc686048a3532705b40144f2368","kind":"resolve","body":"Independent review OK on exact b25c448980274b81df5c3bede30a3251e587d26f. Original five failures fixed, neighboring positives retained. Review only; no engine/ingestion acceptance.\n\nEvidence: Original probe rerun: five unresolved calls, zero candidates, zero diagnostics. Independent assertions: 72 syntax/reference-count cases and 15 uncertainty cases pass. Focused/full/race tests and vet pass. Evidence: ./.wash/local/runtime/06fc6fc686048a3532705b40144f2368/review/review.md","created_at":1797983580507}]},"authors":{"02e9593f41fbf4c887942d9f5b855f67":"Orchestrator","06fc6fc686048a3532705b40144f2368":"Linking correction review","967521c966bed761ceff037fdca68a8d":"Conservative graph linking"}} -->

## resolve · resolve-js-shadowing — Suppress false outer-function candidates under JS bindings

Status: **resolved** · Assigned to: Conservative graph linking · Revision: 4

Evidence: Original probe rerun: five unresolved calls, zero candidates, zero diagnostics. Independent assertions: 72 syntax/reference-count cases and 15 uncertainty cases pass. Focused/full/race tests and vet pass. Evidence: ./.wash/local/runtime/06fc6fc686048a3532705b40144f2368/review/review.md

### Orchestrator · Question

Event: `73abbc3fb4a4de484f1a32fb331a371d` · 2026-12-22T23:43:26Z

> BLOCK exact 398d10e5: for-let/const-in/of, loop assignments, named class expressions and escaped parameter names can emit shadowed outer-function candidates. Evidence ./.wash/local/runtime/46d15ed2df3646c7843877eb428ea6a8/review/review.md. Fix conservatively with targeted regressions; no compiler-resolution overclaim.

### Conservative graph linking · Progress

Event: `c8c60a7afe9126214030705d30f12296` · 2026-12-22T23:48:07Z

> From exact 398d10e5, fixed for-in/of declaration/write targets (including destructuring and var hoisting), named class expression scopes, and Unicode-escaped identifier normalization with conservative fallback. Added 23 negative/neighboring positive cases across JS/TS/TSX, each checking reversed-order and fresh/reused recomputation. Focused tests, go test ./... -count=1, go test -race ./extract -count=1 and go vet ./extract pass. Extraction/resolution versions bumped; rerunning original independent probe and pinned measurements before clean commit.

### Conservative graph linking · Reply

Event: `06042dff231b6dd9c1d0697034f5a11b` · 2026-12-22T23:49:40Z

> Fix committed clean at b25c448980274b81df5c3bede30a3251e587d26f from 398d10e5; ready for fresh review. All five original false-candidate probes now unresolved with zero diagnostics. 24 regressions/positive neighbors across JS/TS/TSX pass with file-order and clean/reused recomputation checks. Full tests, race and vet pass. Details in extract/LINKING.md; runtime evidence shadow-probe.txt and shadow-pinned-links.txt in ./.wash/local/runtime/967521c966bed761ceff037fdca68a8d.

### Linking correction review · Resolved

Event: `d6a9b426d59801f22c2849d8c8600733` · 2026-12-22T23:53:00Z

> Independent review OK on exact b25c448980274b81df5c3bede30a3251e587d26f. Original five failures fixed, neighboring positives retained. Review only; no engine/ingestion acceptance.
> 
> Evidence: Original probe rerun: five unresolved calls, zero candidates, zero diagnostics. Independent assertions: 72 syntax/reference-count cases and 15 uncertainty cases pass. Focused/full/race tests and vet pass. Evidence: ./.wash/local/runtime/06fc6fc686048a3532705b40144f2368/review/review.md
