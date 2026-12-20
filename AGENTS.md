# Project instructions

These rules apply throughout this repository. `CLAUDE.md` imports this file.

## Scope and language

- Public project/command name: `kodango`; user-facing plugin name: `Kodango`.
- Keep production code in Go and Lua. Do not add interpreter-based test runners or unrelated language scaffolding.
- Write documentation, comments, test names, assertions and diagnostics in English. Keep multilingual fixture data when testing Unicode or book metadata.
- Keep comments only for non-obvious constraints or invariants. Maintain the root README, the two tool manuals and release notes; avoid duplicate reports or historical review documents.

## Upgrade compatibility

- Preserve `dango.koplugin`, the internal `dango` identifier, `settings/dango.lua`, book settings and queue formats unless an explicit migration is implemented and tested.
- Target KOReader's LuaJIT/Lua 5.1 API; avoid newer-only syntax or APIs. Lua 5.4 tests check portability and do not replace LuaJIT tests.
- Use `/api/v1/scrobble` by default and continue accepting explicitly configured legacy reading endpoints.
- Preserve durable queue writes before book watermarks. Rejected, partial and offline deliveries must not disappear. Exclusions pause matching deliveries without blocking unrelated work.

## CLI and metadata

- Keep the CLI standard-library-only and compatible with the Go version in `cli/go.mod`. Release native Windows/Linux x64 binaries with CGO disabled.
- Use Unicode-safe paths, `/` for ZIP members and natural numeric ordering matching KOReader.
- Preserve EPUB resources, TOC, ISBN, manifest/spine and XML namespace-qualified attributes. Keep `mimetype` first and uncompressed. Preserve unrelated ComicInfo/sidecar fields.
- Default to a new output file. In-place changes require an exclusive backup that cannot be overwritten by `--force`. Dry runs must not write files.
- ComicInfo pages start at 0; CLI/sidecar pages start at 1. Reject missing, fractional, duplicate or invalid chapter data.

## Validation

Run from the repository root after code changes:

```sh
go -C cli test ./...
go -C cli vet ./...
luajit tests/plugin/test_plugin.lua plugin/dango.koplugin
luajit tests/plugin/test_exclusions.lua plugin/dango.koplugin
KODANGO_LUA=luajit KODANGO_REQUIRE_LUA=1 go -C cli test -run TestPluginInterop -count=1
```

- Run both Lua suites with Lua 5.4 after Lua/parser changes. Set `KODANGO_LUA` to the native interpreter path on Windows; use PowerShell environment syntax there.
- CI must fail on missing Lua rather than silently skipping interoperability tests. Use temporary fixture files and simulated HTTP, never real books or credentials.
- Add regression tests for changed behavior; do not test comments or mirror implementation details.
- For documentation-only changes, check links and release packaging instead of adding tests.

## Releases

- Keep `VERSION`, plugin metadata/User-Agent, `cli/main.go` and versioned release notes consistent.
- Build with `go run ./scripts/package_release.go --tag vX.Y.Z`; verify ZIP contents/checksums and package separation.
- A release must pass the shared Windows/Linux checks for the exact tag being published. Keep CI permissions minimal and do not overwrite published assets.
- Report checks actually run and any missing native/platform or physical-reader validation. Keep generated binaries and review archives out of Git.
