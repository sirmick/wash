# Final combined candidate artifact checks

Product source: `4367db9e2480d5f79bd1cad2ca4350dca749994f`, tree `305e97145223aea53609d3a2c4b1d6ec1973bade`. Built from root UI checkout commit `d8bb8f5cc296d28f72b2220c9afa76debc70e200`, whose complete tracked tree equals that exact source tree. No dirty source changes. Build recipe and exact flags/environment are in build.py and artifacts.json.

Rebuilt production multicall Wash and separate codeindex for Linux amd64, arm64 and riscv64: all six builds pass. All six ELF artifacts are static/stripped, CGO_ENABLED=0; Wash uses Go1.25.10 and codeindex Go1.26.8. No test-app tag is present in these production multicall artifacts. Full hashes, byte sizes, build metadata, commands and timings: artifacts.json. Only amd64 executes locally; ARM64/RISC-V are cross-build evidence only.

Fresh Source Vite build embedded through the actual Makefile asset target: 43,446 bytes, SHA256 `19f2af5476d27afe80a20da710c4899c16e17b13f67db878adc62ea4ae55ca99`. Actual amd64 `wash-sourcegraph --wash-manifest` returns the expected window manifest and byte-identical bundle. Source service probe returns the background manifest with no frontend bundle. `codeindex --help` executes. Evidence: smoke.json, sourcegraph.probe, sourcegraphd.probe, codeindex-help.txt, frontend.log.

Main multicall package tests and nested contract generation freshness pass (multicall-tests.log, generator.log). Prior independent full package/staging review remains separately scoped to the earlier build; this follow-up verifies updated final multicall/worker targets and actual Source manifests/assets. It does not repeat native package creation/install, VM/Docker boot, standalone 54-artifact staging or cross-architecture execution. Resident QA freshly builds its test-enabled multicall from the same product and independently runs live browser/router/agent tests; those are not claimed by this artifact report.

All outputs are private local artifacts under /tmp/wash-source-final-build. No system install, push, installed-service restart or M1 index mutation.
