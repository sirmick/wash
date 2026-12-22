# Pure overview

`Build([]model.FileFacts) model.OverviewResult` consumes facts/chunks only and
leaves root/revision/coverage metadata to the caller. Components carry file and
chunk evidence. Component IDs use `(Version, file ID, kind, declared name)` in
the `overview.component` domain. Results sort by ID and do not mutate inputs.

Recognized declarations: Go module/main and the argv0 dispatch pattern used by
Wash, Cargo workspace/package/lib/bin, Rust no_main/_start, Python project console
scripts, npm package/bin/main, and line-oriented CMake library/executable calls.
Build conditions are not evaluated; CMake variable targets remain written text.
Manifest/script entries are components: no synthetic definition is invented to
populate EntryPoint.Definition. In particular Flask/Vite mappings remain visible
without claiming module/import resolution. Redoubt's no_main is a component;
its custom boot/linker route to init/kmain is not inferred. fmt remains a library
without a fake main. Overview is an inventory of declared candidates, not a
build-system interpreter. TOML multiline/quoted-key syntax, CMake macro expansion,
registration graphs and automatic component membership are incomplete.
