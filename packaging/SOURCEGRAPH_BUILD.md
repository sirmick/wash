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
