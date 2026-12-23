# Source graph binary layout

The Makefile roster generates `wash-sourcegraph` and `wash-sourcegraphd`
imports and package entries with `make gen-imports gen-pkg-binaries`.
`make wash`, `make multicall`, `make multicall-bin`, `make all` and
`make package-tree` include the separate `out/codeindex` artifact.
Standalone app binaries remain under `out/singlecall`; codeindex stays in out.
Native packages put the real codeindex executable in `/usr/bin` beside wash.
It must never be a link to the multicall dispatcher.

Build only the indexer with `make out/codeindex`. Its recipe enters the nested
module with `GOWORK=off GOTOOLCHAIN=auto`, allowing that module's Go 1.26.8
pin to select its compiler independently of Wash's Go 1.25.10. It builds with
CGO disabled, trimpath, buildvcs=false and stripped symbols. Root module files
and dependency versions do not change. `make codeindex-test` runs the nested
module's tests, which root `go test ./...` deliberately does not discover.
`make gen-source-protocol` regenerates the two Go wire copies and TypeScript
catalog; `make check-source-protocol` checks all three byte-for-byte. Both use
the nested module and its toolchain. The existing `unit-test` gate runs the
freshness check and nested-module tests.
Cross-build with `make GOARCH=arm64 OUT=out-arm64 out-arm64/codeindex` (or
riscv64). Cross-building alone does not validate target execution.

Package Docker builds preserve the entire out directory through run_matrix's
binary tarball. Debian, RPM, Alpine and OpenWRT staging explicitly copy
codeindex. VM payloads and the remote screenshot/jail Docker contexts also
carry it. The e2e fixture maps both Source apps and copies codeindex as a real
executable in both layouts. No placeholder frontend assets are used.

## Initial build validation (before integrated apps)

Base: `34bc9fc9baceef9abe8e78b4f829d2106e64ca4f`.
Commands ran with `GOTOOLCHAIN=go1.25.10`,
`GOMODCACHE=/tmp/codeindex-contract-modcache`, and
`GOCACHE=/tmp/wash-m2-go-build` unless noted:

- `make out/codeindex`: passed; `file out/codeindex` reports x86-64 static,
  stripped ELF. `go version -m out/codeindex` reports Go 1.26.8, nested module
  path, CGO_ENABLED=0, trimpath=true, linux/amd64.
- `make GOARCH=arm64 OUT=/tmp/wash-m2-build-arm64 /tmp/wash-m2-build-arm64/codeindex`
  and corresponding riscv64 command: passed; file reports static, stripped
  AArch64 and RISC-V ELFs respectively. Neither cross artifact was executed.
- `make codeindex-test`: all nested module packages passed.
- `make check-imports check-pkg-binaries`: passed (35 apps plus gated test,
  42 packaged binaries).
- `git diff --exit-code -- go.mod go.sum codeindex/go.mod codeindex/go.sum`:
  passed; module boundaries and pins unchanged.
- `bash -n scripts/lib/wash-vm-payload.sh wash-vm/image/rootfs/build.sh tools/openrouter-eval/jail/build.sh`,
  `sh -n alpine/APKBUILD`, and `git diff --check`: passed.
- Native amd64 `out/codeindex status --root "$WASH_FIXTURES/build-empty" --index "$WASH_FIXTURES/build-status.sqlite" --json`:
  returned indexed=false for a private empty fixture.
- Narrow staging harness extracted and executed the actual codeindex install
  line and first binary loop from debian/rules, rpm/wash.spec, alpine/APKBUILD
  under private temporary roots. Verified codeindex is not a symlink and its
  bytes equal out/codeindex; both Source app links target wash. Harness:
  `/home/mcloonan/wash/.wash/local/runtime/24fedff240ae77136697b72a495bb2d1/check-package-staging.py`.
  This did not build native packages or execute the app links.

Gaps: full app registration/assets builds await accepted app implementations
and integration base. Backend lookup must cover executable sibling, out/singlecall parent,
and PATH; its implementation/test belongs to backend ownership. No package
installation, Docker image build, VM boot or browser/runtime validation was
performed. `go list -m all` could not complete because several root-module
metadata entries were uncached and sandbox networking was unavailable; no
module graph success is claimed. An initial 1-second build invocation timed
out; the complete rerun passed. An initial go-version query omitted GOMODCACHE
and failed on the read-only default cache; the corrected command passed.

## Wire freshness target validation

Merged the frozen wire candidate `ae763f4aee2844e11cd4cf7fd40276f92134f556`
with orchestrator authorization. Added `gen-source-protocol` and
`check-source-protocol`; the existing `unit-test` recipe now calls the latter
and `codeindex-test`. With the cache/toolchain environment above:

- `make gen-source-protocol check-source-protocol check-imports check-pkg-binaries`:
  passed. Regeneration changed none of the three committed generated outputs.
- `make codeindex-test`: all packages passed, including gencontract and hostproto.
- In a private temporary output root, ran the generator with `-root DIR`, then
  `-root DIR -check`: passed. Appended a deliberate comment separately to each
  of the three temporary outputs: each check exited nonzero and identified
  that exact stale file. Restored each temporary file before the next probe.
  The tracked generated files were untouched by these negative probes.
- `git diff --exit-code -- codeindex/hostproto/generated.go internal/sourceproto/generated.go apps/sourcegraph/fe/src/generated/source.ts go.mod go.sum codeindex/go.mod codeindex/go.sum`
  and `git diff --check`: passed.

The full `unit-test` target remains pending real consumer app implementations;
its wiring is added, but no full app/frontend validation is claimed here.

## Combined consumer build validation (2026-12-22)

This section supersedes the earlier pending combined-build gaps. Product tree
built and tested: **d353708461a65be2cf61c3206cfaa677b5d429ee**. It combines
root UI `6220e2cb`, service `232287d5079db6caddad76420624737801b35332`, and
agent `4ce24d1778f5449fd916c4c61dc5f60904eb030b` with the existing build rules.
All merges were conflict-free. Consumer review/acceptance is separate from
this build evidence. No UI, backend, generated wire, module or importer files
were edited for these checks.

Worktree: `/home/mcloonan/wash/.wash/local/trees/24fedff240ae77136697b72a495bb2d1`.
Runtime (`R` below):
`/home/mcloonan/wash/.wash/local/runtime/24fedff240ae77136697b72a495bb2d1`.
Full command logs are in `R/build-logs/`. Real artifacts are in worktree `out/`
and `R/arm64/`, `R/riscv64/`. `R/build-logs/artifact-provenance.txt` records
absolute paths, SHA-256, file identification and complete `go version -m`
metadata for all 54 real ELF artifacts. These are locally produced bytes from
the stated product tree, not imported binaries.

Unless overridden by the nested module recipe, Go commands used:

```sh
export GOTOOLCHAIN=go1.25.10
export GOMODCACHE=/tmp/codeindex-contract-modcache
export GOCACHE=/tmp/wash-m2-go-build
```

Build sequence (all passed):

```sh
make clean
pnpm install --frozen-lockfile --ignore-scripts --offline --store-dir /tmp/wash-m2-pnpm-store
make -j4 WASH_DISPLAY=0 PNPM="$R/pnpm-frozen" wash
make -j4 TEST_APP=1 WASH_DISPLAY=0 PNPM="$R/pnpm-frozen" all package-tree
GOMAXPROCS=4 make -j4 GOARCH=arm64 OUT="$R/arm64" WASH_DISPLAY=0 PNPM="$R/pnpm-frozen" package-tree
GOMAXPROCS=4 make -j4 GOARCH=riscv64 OUT="$R/riscv64" WASH_DISPLAY=0 PNPM="$R/pnpm-frozen" package-tree
```

`R/pnpm-frozen` forwards ordinary pnpm commands unchanged and adds the same
frozen/offline/ignore-scripts/store flags to every install invoked by Make.
Thus the real Vite builds ran through normal Make rules without modifying the
lockfile. Main go.mod/go.sum remain byte-identical to pre-M2 `34bc9fc9`;
pnpm-lock.yaml remains identical to combined product HEAD. No fake assets or
stub production binaries were created. Optional native wash-display was
explicitly disabled; it is outside this Go-only build evidence.

Results:

- `out/wash list-apps` includes wash-sourcegraph and wash-sourcegraphd.
  Both app manifests execute successfully from `out/` and `out/singlecall/`
  and identify com.wash.sourcegraph/com.wash.sourcegraphd. In both layouts the
  entire embedded Source main bundle equals freshly built
  `apps/sourcegraph/fe/dist/index.js` and copied backend assets byte-for-byte
  (42,110 bytes). This verifies assets are embedded; it is not browser evidence.
- All 54 real ELF outputs inspected are static and stripped. Wash executables
  report Go 1.25.10; each codeindex reports Go 1.26.8. Each architecture's
  package-tree includes real wash, wash-login, wash-sudo and codeindex.
  out/codeindex is not a symlink; out/singlecall/codeindex does not exist.
  ARM64/RISC-V64 binaries were compiled and inspected, not executed.
- `make check-source-protocol check-imports check-pkg-binaries` passed.
- `go test -count=1 -tags=multicall ./cmd/wash/...` passed, including manifest
  icon registration checks.
- `pnpm --filter @wash/app-sourcegraph run typecheck` passed.
- `pnpm exec vitest run apps/sourcegraph/fe/src/controller.ctest.ts apps/sourcegraph/fe/src/view.ctest.tsx`
  passed: two files, 14 tests. jsdom emitted its canvas getContext not-implemented
  diagnostic; no test failed. This is component testing, not a real browser.
- With `CODEINDEX_TEST_WORKER="$WASH_WORKTREE_CODE/out/codeindex"` and
  `XDG_CACHE_HOME="$R/test-cache"`, socket-enabled
  `go test -count=1 -timeout 120s ./apps/sourcegraph/be ./apps/sourcegraphd/be ./internal/sourceclient ./internal/sourceproto`
  passed. Real-worker scan/query/cancel/reopen and attached transport cases
  were enabled, not skipped for absent worker. internal/sourceproto has no tests.
- With the same worker/cache environment, socket-enabled
  `go test -count=1 -timeout 120s -run '^TestSource' ./apps/agentd/be` passed.
  The subprocess-only fake ACP fixture skips in its top-level invocation by
  design; the production worker binary is real.
- Socket-enabled `make codeindex-test` passed on the combined module, including
  worker, hostclient, hostproto and generator packages.
- `go list -m all` completed after fetching missing metadata into the authorized
  cache. Its output contains no wash/codeindex, gotreesitter or modernc.org/sqlite.
  The fetch did not alter any tracked module file.
- `R/check-package-staging.py` executed the real dispatcher/sudo/codeindex install
  lines and binary loops extracted from Debian, RPM and Alpine recipes in private
  directories. Each preserved codeindex bytes as a real file and both staged
  Source app manifests executed through their wash links. This checks actual
  staging recipe fragments, not native package creation or installation.
- `R/check-e2e-staging.cjs` extracted the actual stageApps/stageDisplayLibs
  functions from e2e/fixtures/router.ts and transpiled them with the installed
  frontend TypeScript. Both layouts preserved codeindex bytes as a real file
  and executed both staged app manifests. No substitute staging logic was used.

Failures/retries and limits:

- Initial sandboxed Source tests failed to open Unix/loopback listeners.
  The socket-enabled reruns above passed. The initially broader agent suite
  also failed TestLookupGitNonRepo because its temporary directory is beneath
  a Git checkout; it then panicked on a denied test listener. Only the Source
  subset was rerun. Full agent/unit-test/all-test success is not claimed.
- Initial root-module metadata listing was network-denied; an authorized
  metadata-fetch rerun succeeded. Initial e2e-helper probe could not resolve
  TypeScript from the root package (it is a frontend dependency); resolution
  from the frontend package fixed that. Node's sandboxed synchronous manifest
  subprocess then reported EPERM; the socket/process-enabled rerun passed.
- No browser suite, package manager installation, native .deb/.rpm/.apk build,
  Docker image build, VM boot or cross-target runtime execution was performed.
  OpenWRT, VM and Docker wiring remains inspected source plus cross-build
  evidence, not boot/install evidence. No installed service was touched.
- Broader M2 functional acceptance and review of the exact consumer commits
  remain orchestrator/QA responsibilities. This report establishes combined
  build, registration, embedded assets, module/toolchain separation and the
  tested staging paths only.

## Canonical candidate confirmation and concurrent-build repair

Merged canonical `35c853ab27989f2c1892e67b4ef2264e7590ceb7` without conflicts,
producing merge HEAD `6f8c54537e2e56464884d995ea41a522afeaf42f`.
Compared to previously validated `d3537084`, canonical changes only `.wash/`
plan/QA records and the QA files `FINAL_CASES.md`/`acp_attached_probe.py` under
`design/code-index/qa/wash-integration/`. All product source, frontend,
generated interfaces, build files and dependency locks are identical.
The merged tree differed from canonical only by this evidence document.

The additional concurrent final command exposed a build-rule race:

```sh
make -j4 TEST_APP=1 WASH_DISPLAY=0 PNPM="$R/pnpm-frozen" wash package-tree
```

`wash` recursively invokes multicall while the parent builds package-tree.
Both built codeindex through the shared `out/codeindex.tmp`; the second
chmod failed after the first moved that file. Initial failure is retained in
`R/build-logs/canonical-wash-package-tree.log`. No consumer code caused it.

Focused fix **89d1a2fdd928a430fed4c771d7fe01e0ece70a00** changes only Makefile:
use a unique mktemp artifact per invocation, trap cleanup, then atomically
publish the completed executable. Exact final command above passed with this
fix (`canonical-wash-package-tree-fixed.log`). Four independent make processes
building the same private codeindex target also passed. A forced unsupported
GOARCH build failed as expected, preserved the prior binary's SHA-256 and left
no temporary files (`concurrent-codeindex.log`).

Final tested build/source HEAD: **89d1a2fdd928a430fed4c771d7fe01e0ece70a00**.
Compared to canonical35c, only the Makefile race fix and this evidence document
differ. Verified with:

```sh
git diff --exit-code 35c853ab HEAD -- . ':(exclude)Makefile' ':(exclude)packaging/SOURCEGRAPH_BUILD.md'
```

After the final rebuild, all **54 artifact SHA-256 hashes equal** the prior
combined validation's `artifact-provenance.txt`, covering native standalone,
multicall and retained ARM64/RISC-V64 outputs. Therefore the earlier focused
runtime/test evidence applies to byte-identical artifacts. Cross builds and
broader tests were not needlessly rerun. Fresh schema/import/package guards,
both layouts' manifests and exact embedded frontend-byte checks, and the actual
Debian/RPM/Alpine staging probes were rerun and passed. Main/nested compiler
separation and all earlier stated runtime/package/browser limitations remain.
No app/backend/importer changes were made. Apply 89d1a2fd atop canonical35c to
carry the concurrent-build repair into the reviewed build candidate.
