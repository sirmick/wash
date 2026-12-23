# Working on Wash

Start with the [README](README.md), [Make targets](docs/COMMANDS.md) and
[test guide](docs/TESTING.md).

- Run `make wash` for the shipped multicall layout in `out/`. GNU Make can
  satisfy `make build` by copying `build.sh` to `build` without compiling
  anything. `make run` uses the last build.
- Build before testing packages that embed web assets. Edit the frontend
  sources under `apps/<app>/fe` or `web/`. Make populates the embedded assets.
- Run `make unit-test` for Go, frontend and consistency checks. Use
  `make e2e-test` for browser, launch and cross-app behavior. Bare Playwright
  defaults to the standalone layout. On memory-limited hosts try
  `JOBS=4 GOMAXPROCS=4 make wash`.
- Keep the [router](internal/router/) buildable with CGO disabled. Use the
  [SDK](pkg/sdk/) and [wire types](pkg/wire/) for app communication. Enforce
  capabilities in the router. For example, opening a file in another app
  requires the caller's `CapOpen` as well as a handler for the file.
- For a new app, update the roster in the [Makefile](Makefile), run
  `make gen-imports` and commit the generated imports with the app.
  `make check-imports` detects drift.
