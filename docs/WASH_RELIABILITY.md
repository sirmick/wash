# Wash Reliability · December 14, 2026

Wash workspace `1782d080ccdf5caf0bbc7f0a1e133d1e` started at `17e88f28`.
The integrated revision is `6435aa24`. The code under test was tree
`855a8c8d4c2213e60aa362c3a10c6f4221f8226b`, which differs from that merge
only by the generated plan. The installed desktop was left running.

## Reproductions and changes

| Package | Reproduction | Result | Commits |
|---|---|---|---|
| Files | Move `docs/docs` into the project and replace its parent | Reject any output containing an input, including across selected paths. Revalidate queued jobs and recheck conflict entries after a prompt. | 0786a882, 5e0331c6 |
| Files | Replace with a stale temp or a failed tree walk | Stage replacement data, publish by rename and restore the old directory if installation fails. | 0786a882, 0a2adf48 |
| Files | Cancel a cross-device move after one file | Stop before publication and leave the source intact. After publication, finish cleanup and report the actual result. | 0786a882 |
| Editor | Type after Save or while a close is waiting for writes | Compare the saved snapshot to the live buffer and line endings. Recheck the close scope and preserve subsequent edits through Save As and Revert. | fb1d282d, f728d11a |
| History | Resume after a 1.75 MiB clipboard image with no replay | Read encoded records, rebuild the index, preserve late updates and refuse lossy rewrites. The regression now tests the full 2 MiB input limit. | 9b014ebf, fcc72042 |
| References | Drop a file probe response while reconnecting | Bound the wait, retry on reconnect, publish independent results and distinguish missing files from transport failure. | 93ce0e06, 14608980 |

## Integrated verification on devel

All commands below passed. The unit target included 783 frontend unit tests,
354 component tests, type checks, protocol and packaging checks, vet and the
Go unit suite. The race suite covered the affected packages. The browser
selection ran 168 tests against isolated routers, including the fake ACP
adapter. No production transcript or user file was used as a write fixture.

```sh
make WASH_DISPLAY=0 unit-test
go test -race -count=1 ./internal/bulkops ./apps/bulk/be ./apps/fm/be ./apps/edit/be ./apps/agentd/be
pnpm --dir e2e exec tsc --noEmit
pnpm --dir e2e exec playwright test 'edit-.*\.spec\.ts' 'edit\.spec\.ts' 'agent-(attach|editor|history-panel|reconnect-partial|rename-delete|session|transcript-store|workspace|workspace-plan)\.spec\.ts' 'bulkops\.spec\.ts' 'bulk-keep-both\.spec\.ts' 'fm-paste-self\.spec\.ts' --workers 3
```

## Limits

- Directory replacement uses a temporary backup and rollback. It has a short
  visibility gap and does not provide crash recovery between renames. A failed
  restoration leaves the backup path in the error. Entry checks cannot prevent
  every concurrent change after validation.
- Editor write reservations are local to one editor instance. An overlapping
  save can require a retry. Independent writers still need coordination.
- Malformed or oversized records block destructive resume. Display can still
  read recoverable rows. This change cannot reconstruct history already lost.
- Four blocked path batches can delay further paths until the four-second
  timeout. Reconnect or the retry button initiates another lookup.
- The native display compositor and VM integration suites were outside this run.

## Lessons for Wash Agents

Two implementers owned Files and Editor. The orchestrator handled Agent and
integration. Three read-only reviewers inspected detached commits, with one
reviewer covering both Agent packages sequentially. Host-level reviewer
enforcement was recorded. Reviewers inspected code and tests. The orchestrator
ran the integrated gates. Review found a real Save As remount failure, races
around transcript replacement, and an interaction between slow probe batches.

The project also exercised three manual recovery paths.

1. The native OpenAI catalog rejected the suggested `coding` slot in preview.
   Omitting the slot let members inherit the configured model. Discovery should
   give launch examples appropriate to the actual catalog.
2. Automatic approval review stopped the Files worker's commit because it
   believed the assignment had already completed. The working copy was intact.
   Integration reproduced its failing tests against the baseline and incorporated
   the reviewed changes separately. A failed result should expose a recoverable
   patch alongside its dirty checkout identity.
3. The closing dossier initially listed no commits even though results carried
   checkout identities. It extracts hashes from plan prose. We supplied the
   accepted hashes through plan_set. The future dossier should join structured
   result, review and integration identities directly.

Continue the separate [Wash Agents project](AGENTS_RESTART.md) at step 4.
