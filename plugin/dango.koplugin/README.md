# Kodango for KOReader

Tracks completed chapters in CBZ/EPUB books and queues progress for Dango, including when offline. KOReader must already be installed; Kindle's stock reader cannot run the plugin.

## Install and configure

Copy the entire `dango.koplugin` directory to `koreader/plugins/` and restart KOReader.

- **Pair with PIN (recommended):** In Dango, open **Connections → API Access** (or **Profile → API Access Tokens**), optionally enter a device label, and click **Pair with PIN** to generate a single-use 6-digit PIN valid for 5 minutes. In KOReader, open **Tools → Kodango → Pair with PIN**, enter the Dango base URL reachable from the reader and the 6-digit PIN, and tap **Pair**.
- **Manual API token:** Generate a personal token (`dango_tok_...`) in Dango and paste it together with the Dango base URL under **Tools → Kodango → Server & API token**.

New configurations use `POST /api/v1/scrobble`; explicitly configured legacy reading endpoints remain supported. Use the final server URL: credentials are never forwarded across a host, port or protocol change.

The internal plugin name and `settings/dango.lua` remain unchanged so upgrades retain settings, exclusions and pending progress.

## Metadata

For CBZ, use `ComicInfo.xml` with `Series`, `Volume`, a media type in `Tags`, MAL/AniList reading IDs in `Web` or `Notes`, and chapter bookmarks under `Pages`. ComicInfo `Image` indices start at 0.

The CLI detects chapters from `Chapter 1`, `Chapter 2` or numeric folders without a JSON map. Use `kodango cbz "Book.cbz" --rebuild-chapters` to replace incorrect embedded bookmarks using those folders; it retains an existing series and writes a new copy. Fractional folders such as `Chapter 3.5` also receive navigation bookmarks in ComicInfo. These reader bookmarks do not change Dango's integer progress rules: the plugin does not round fractional labels into integer tracking chapters.

For EPUB, the plugin reads OPF title/series, volume, media type and IDs, then uses KOReader's chapter index. Kodango CLI can edit this metadata directly without changing book content or the index.

A same-name JSON file next to either format can override metadata:

```json
{
  "title": "Complete series title",
  "media_type": "novel",
  "volume": 6,
  "identifiers": {"mal_id": 129988, "anilist_id": 133484}
}
```

Optional `chapters` entries contain integer `chapter` and 1-based `page` values. Sidecars take precedence over embedded metadata. A folder-wide `dango.json`, same-name NFO, and ID tags such as `[mal=129988]` in filenames are also supported.

## Reading and offline queue

Automatic progress requires chapter page coverage; jumping through the index or to the final page does not mark skipped pages as read. Coverage survives reopening, but a pagination change invalidates old page boundaries. **Scrobble current chapter now** explicitly sends the current chapter.

Queued progress is persisted before the per-book watermark advances. Network errors retain deliveries across restarts. A delivery is removed only after Dango returns JSON with `status: "queued"`; HTML, partial acceptance and rejected metadata do not count as success. Rejected items are retained without blocking other valid entries and can be repaired (for example by adding a sidecar/ID and reopening the book) and retried from the menu.

**Current book status** shows detected metadata and errors. **Test Dango connection** checks the server/token. **Sync queue now** processes pending deliveries in bounded batches. Requests are synchronous and can briefly block the interface up to their timeout.

## Exclusions

Open **Tools → Kodango → Exclusions** to exclude the open work, the current folder and its subfolders, or another folder. Direct actions use the currently open document or visible file-browser directory. Allow actions remove the matching rule; another inherited rule may still apply.

Exclusions block automatic and manual scrobbles. Already queued matching deliveries are paused, while unrelated deliveries continue. Removing a rule resumes retained deliveries. Exclusions do not undo progress already sent to Dango or remove old library/history entries.

Folder rules use normalized path boundaries. Work rules match catalog IDs without contradictions and stay within the same media type; works without IDs use exact normalized titles. Legacy queued items without document paths cannot be matched by folder alone.
