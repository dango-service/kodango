# kodango

Two independent tools for tracking reading progress with Dango:

- **Kodango plugin:** chapter tracking, an offline queue and exclusions in KOReader.
- **Kodango CLI:** native Windows x64 and Linux x64 executables for editing CBZ/EPUB metadata. No runtime installation or network connection is required.

## Install

Download the plugin ZIP, copy the complete `dango.koplugin` directory into `koreader/plugins/`, and restart KOReader. Pair with a 6-digit single-use PIN generated in Dango via **Tools → Kodango → Pair with PIN**, or configure the Dango base URL and a personal API token manually under **Tools → Kodango → Server & API token**.

Keep the existing directory name when upgrading: it preserves compatibility with `settings/dango.lua`, saved exclusions and queued progress. See the [plugin manual](plugin/dango.koplugin/README.md).

Download the CLI ZIP for your operating system and extract it. Run `.\kodango.exe` on Windows or `./kodango` on Linux. See the [CLI manual](cli/README.md).

```sh
kodango epub "Novel.epub" --series "Complete series title" --media-type novel --volume 6 --mal-id 129988
kodango cbz "Comic.cbz" --series "Complete series title" --mal-id 12345
kodango cbz "Comic.cbz" --rebuild-chapters
kodango inspect "Novel.dango.epub"
```

CBZ chapter folders become reader bookmarks automatically, including fractional bonus chapters such as `Chapter 3.5`. Reader navigation is independent from Dango's integer progress values.

## Development

Use Go 1.23 or later and LuaJIT or Lua 5.1/5.4. The CLI uses only the Go standard library. The plugin targets KOReader's LuaJIT/Lua 5.1 API; Lua 5.4 is an additional portability check.

From the repository root:

```sh
go -C cli test ./...
go -C cli vet ./...
luajit tests/plugin/test_plugin.lua plugin/dango.koplugin
luajit tests/plugin/test_exclusions.lua plugin/dango.koplugin
KODANGO_LUA=luajit go -C cli test -run TestPluginInterop -count=1
```

For Lua 5.4, replace `luajit` with `lua5.4`. On PowerShell, set the interpreter with `$env:KODANGO_LUA = 'lua.exe'` before running the Go interoperability tests. Set `KODANGO_REQUIRE_LUA=1` to fail instead of skipping interoperability tests when no interpreter is available; CI requires it.

Project instructions live in [AGENTS.md](AGENTS.md). `CLAUDE.md` imports the same rules.

## Build and release

```sh
go run ./scripts/package_release.go --tag v0.1.0
```

The command builds the plugin ZIP, separate Windows/Linux CLI ZIPs and `SHA256SUMS.txt` under `dist/`. No interpreter or compiler is included in the downloads.

Before a new release, update `VERSION`, the plugin metadata and User-Agent, `cli/main.go`, and `docs/releases/vX.Y.Z.md`. The packager rejects mismatched versions. Push an existing version tag to run **Release Kodango**, or dispatch that workflow with the tag name. It tests both operating systems before publishing and does not overwrite an existing release.

Tests simulate KOReader and HTTP. They do not replace testing on a physical reader. Linux binaries are built without CGO; the Windows build also has no external runtime dependencies.

MIT licensed. Previous review materials are kept outside this repository.
