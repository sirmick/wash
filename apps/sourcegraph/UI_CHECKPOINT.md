# Root-owned UI checkpoint

The owner requested direct root ownership of the frontend. The original app
handoff `d5f8efa8` is preserved. This development branch assembles the committed
service/worker candidate `633083ad` and build wiring `de31aae5` for an isolated
real-browser preview; this is not M2 acceptance of those packages.

Changes in this checkpoint:

- Entry points appear first and obtain readable names/paths through bounded,
  revision-scoped Inspect requests. Graph labels use the same indexed evidence.
- Coverage, diagnostics, build conditions and source hashes remain available in
  disclosure panels instead of dominating the default view.
- Search shows a display window within the returned source excerpt. Hit ordering,
  original values and Inspect/Open selectors are unchanged.
- Search-chunk relationships use the File/Definition/Reference ID returned by
  Inspect, so a chunk does not incorrectly appear to have no file relationships.
- A new folder shows an ordinary unindexed state. Initial Build opens the first
  overview; reads do not start scans. A native Wash folder picker is available.
- History limit input rejects invalid/unsafe numbers instead of silently clamping.

Executed in the isolated `source-graph-ui` worktree:

- TypeScript compile and real Vite assets: PASS.
- Focused Vitest: 14 tests PASS, including no implicit indexing, exact selectors,
  unsafe number handling, readable entry-point hydration and snippet presentation.
- `go test -race -count=1 ./apps/sourcegraph/be/...`: PASS.
- Real multicall Wash/router + sourcegraphd + codeindex Playwright preview: PASS.
  The test opens the folder picker, selects a private fixture, builds its index,
  verifies readable `main` / `main.go`, searches and inspects exact source, follows
  file relationships, then opens Wash Edit at **line 4, column 1**.

Browser command:

```sh
cd e2e
WASH_E2E_MULTICALL=1 TMPDIR=/tmp/wsg-ui pnpm exec playwright test \
  -c playwright.sourcegraph-preview.config.ts
```

The preview uses port 35080 and private source/config/state/cache directories.
Only its own router and descendants are stopped. Screenshots and router logs are
under `/tmp/wash-sourcegraph-ui-preview/results/`. No installed Wash process,
owner source or M1 index was changed.

Final independent browser acceptance still needs the reviewed complete M2
candidate, including agent/reviewer integration, job lifecycle, stale/missing/image
navigation, and broader root/reconnect cases. The preview is a focused UI checkpoint.
