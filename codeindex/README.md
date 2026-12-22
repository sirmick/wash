# Source graph core

Standalone Go 1.26 module for the current source index. This commit provides shared
contracts only; it does not scan, extract, run SQL, resolve code, serve MCP or open
files. The parent Wash module and SDK are not dependencies.

```
cd codeindex
GOWORK=off CGO_ENABLED=0 go test ./...
GOWORK=off go vet ./...
```

The public package is `github.com/sirmick/wash/codeindex/model`. See [API.md](API.md)
for lifecycle, wire encoding and owner boundaries. The reviewed specification is
[DESIGN.md](../design/code-index/DESIGN.md).

Dependency evidence: the [experiments](../design/code-index/experiments/README.md)
used gotreesitter commit `da7c6cf2afe6bcfca15fb53df9dd430fdb5afe07` and modernc
SQLite v1.46.1. Public module pins reserve those versions for integration; model
itself imports only the standard library. There are no local replacements.
Dependency license inventory belongs with the engines that incorporate those
packages; this contract package copies no parser/extractor implementation.
System Git is the intended history implementation. No bundled Git or network
history fetch is required. Cross-compiling model tests does not validate parser,
SQLite, target execution or resource usage.

## Pinned dependency licenses

No dependency source is copied into model. These notices accompany the reserved
engine pins; transitive and bundled grammar notices must be inventoried when
those engines are linked.

### gotreesitter (MIT)

```text
MIT License

Copyright (c) 2026 Oscar Villavicencio

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### modernc.org/sqlite (BSD-3-Clause)

```text
Copyright (c) 2017 The Sqlite Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
this list of conditions and the following disclaimer in the documentation
and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its contributors
may be used to endorse or promote products derived from this software without
specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## Foundation validation (2026-12-22)

Executed inside this standalone module with Go 1.26.8 on Linux amd64:

- `GOWORK=off CGO_ENABLED=0 go test -count=1 -v ./...`: PASS, six model tests.
- `GOWORK=off go vet ./...`: PASS.
- `GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=ARCH go build ./...`:
  PASS for amd64, arm64 and riscv64. Only model was built; no target-native
  ARM64/RISC-V64 execution, parser/SQLite build or resource measurement claimed.
- Public `go mod download -json` for both pinned modules: PASS; checksums in go.sum.
  A fresh scratch module cache was used, with no local replacements. Downloading
  dependencies does not establish engine compatibility or bundled grammar licensing.

Build/test commands used `GOCACHE=/tmp/codeindex-contract-buildcache`; downloads
used `GOMODCACHE=/tmp/codeindex-contract-modcache`. These are disposable caches,
not build dependencies. The command runner printed `Failed to create stream fd:
Operation not permitted` before some successful commands; all checks above exited
zero. An initial test invocation accidentally targeted the parent Wash module;
it failed setup because embedded asset directories were absent and was terminated.
That parent invocation is not evidence about this module.

Contract tests exercise byte-preserving paths, Unicode/CRLF/EOF ranges, hash and
ID framing, path/version-dependent identity, canonical manifest ordering and
nonmutation, duplicate rejection, evidence-set identity and pagination bounds.
They do not establish engine publication/rollback, traversal completeness,
resolution correctness, ranking, MCP parity or host opening. Those require
independent engine/integration QA. go.mod reserves engine dependency pins even
though model itself needs only the standard library; a tidy before engine imports
exist would remove these reservations.

Readable-wire revision: valid UTF-8 Path and exposed Text fields now emit readable
JSON strings; invalid bytes emit an explicit `{"base64":"..."}` object. Internal
extraction/content byte slices are unchanged. Re-ran the standalone commands
`GOWORK=off CGO_ENABLED=0 go test -count=1 -v ./...` (PASS, nine top-level tests)
and `GOWORK=off go vet ./...` (PASS), using the same scratch build cache. Added
wire-shape/round-trip tests for ordinary Unicode, newline filenames, invalid bytes,
base64-looking literal text, malformed tagged values and readable retrieval
results. This intentionally changes the initial unreleased wire format and the
manifest serialization/digest; no persisted-index migration is implemented here.

History/inventory correction: `HistoryProvider.Collect` returns a typed batch and
`Store.PublishHistory` owns atomic history/FTS/revision changes. RefName preserves
arbitrary Git ref bytes. Inspect accepts an exact historical blob/path selector,
byte offset and bounded context; the internal provider offers ReadBlob. Inventory
dispositions and coverage denominators are explicit. Root normalization and
exclusion matching are specified in API.md. No engine behavior is implemented.
After these changes, standalone `GOWORK=off CGO_ENABLED=0 go test -count=1 -v ./...`
PASS (12 top-level tests) and `GOWORK=off go vet ./...` PASS, using the same scratch
build cache. Added tests cover ref round-trip/distinguishability in manifests,
invalid ref rejection, deleted-path Inspect selection and bounds, and history batch
parent-order/completeness round-trip. Those tests do not exercise a Git provider,
SQLite publication, merge/replacement, history ranking, actual context expansion
or corpus coverage; the corresponding engine owners must supply runtime tests.

Incremental-history clarification: collection/batches carry BaseRefs and Policy;
merge supports changed tips only with store-verified fast-forward ancestry, and
requires replacement when evidence is missing or scope/policy changes. MaxCommits
and Coverage.Bounded distinguish completed bounded collection from complete history.
Historical Inspect selectors/results include exact commit, parent ordinal and side
for verified citations. Re-ran `GOWORK=off CGO_ENABLED=0 go test -count=1 -v ./...`
(PASS, 13 top-level tests) and `GOWORK=off go vet ./...` (PASS), with the same scratch
cache. New/extended tests preserve delta base/new tips, bounded coverage flags and
historical citation provenance through JSON, and reject invalid selector sides.
These tests validate contracts/serialization; runtime ancestry verification and
atomic history publication remain store implementation requirements.
