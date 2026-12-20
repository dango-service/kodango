# Kodango CLI

Native metadata tools for Windows x64 and Linux x64. No runtime installation or network access is needed.

Run `.\kodango.exe --help` on Windows or `./kodango --help` on Linux. The examples below use `kodango` as shorthand.

## Edit EPUB metadata

```sh
kodango epub "Novel.epub" --series "Complete series title" --media-type novel --volume 6 --mal-id 129988 --anilist-id 133484
```

Creates `Novel.dango.epub` with updated OPF metadata. It preserves book content, images, cover, table of contents, author, ISBN, manifest, spine and namespace-qualified attributes. The `mimetype` entry stays first and uncompressed.

`--series` sets the series and the displayed title. Use `--title "Individual volume title"` to give the volume a different displayed title. Existing volume and recognized media type are retained when omitted; the fallback type for EPUB is `novel`.

## Prepare CBZ metadata

```sh
kodango cbz "Comic Vol. 2.cbz" --series "Complete series title" --media-type manhwa --mal-id 121496 --anilist-id 105398
```

Creates `Comic Vol. 2.dango.cbz` with `ComicInfo.xml`. Images retain their original bytes and ZIP compression. Existing author, summary, unrelated tags and chapter bookmarks are preserved.

When bookmarks are absent, chapters are detected from folders such as `Chapter 1`, `Chapter 2` and `Chapter 10` in natural numeric order. Volume labels such as `Vol. 2`, `Volume 2`, `Volumen 2` and `Tomo 2` are recognized when no volume is already stored.

Numeric chapter folders such as `001`, `002` and `010` work too. A JSON map is not needed for these layouts. Detection also fills an existing `Pages` block that has page annotations but no bookmarks.

To replace incorrect bookmarks using the folders already inside the CBZ:

```sh
kodango cbz "Comic.cbz" --rebuild-chapters --dry-run
kodango cbz "Comic.cbz" --rebuild-chapters
```

The existing series is retained when `--series` is omitted; a CBZ without a series requires `--series TITLE`. Rebuilding preserves other page attributes and writes a new `.dango.cbz` by default. It fails without writing if no chapter folders are detected. Plain page filenames such as `001.jpg` do not identify chapter boundaries. `--rebuild-chapters` cannot be combined with `--chapters-json`.

Fractional bonus folders such as `Chapter 3.5`, `Chapter 10.6` or `003.5` also receive reader bookmarks. Their numbers are kept as text without rounding. These navigation bookmarks are independent from integer chapter values accepted for Dango progress: adding a bookmark does not authorize or send a fractional scrobble. Dry runs list all generated `bookmarks` separately from integer `chapters`; manually supplied chapter maps and sidecars still require integers.

## Write a sidecar instead

```sh
kodango sidecar "Novel.epub" --series "Complete series title" --media-type novel --volume 6 --mal-id 129988
```

Creates `Novel.json` without changing the book. Copy both files into the same reader directory. CBZ is also supported. Existing sidecars require `--force`; unrelated fields and unspecified IDs are retained.

Sidecars take precedence over embedded metadata. Update an existing sidecar too when editing the same EPUB in place.

## Options

- `--media-type`: `manga`, `manhwa`, `manhua`, `novel` or `oneshot`.
- `--volume`, `--mal-id`, `--anilist-id`: positive integers. Use reading catalog IDs, not anime adaptation IDs.
- `--dry-run`: preview without writing files or backups.
- `--output PATH`: choose the output EPUB or CBZ.
- `--in-place`: edit the original after creating an exclusive `.bak` backup.
- `--force`: replace an output or sidecar; never replaces an existing backup.

CBZ and sidecar commands accept `--chapters-json PATH`:

```json
[
  {"chapter": 1, "page": 1},
  {"chapter": 2, "page": 24}
]
```

Chapter numbers are integers starting at 0. Pages start at 1; ComicInfo image indices are converted to start at 0. Duplicate chapter numbers/pages and out-of-range CBZ pages are rejected. An explicit map replaces existing CBZ bookmarks. Reflowable EPUBs should normally use their native table of contents.

## Inspect and build

```sh
kodango inspect "Novel.dango.epub"
kodango inspect "Comic.dango.cbz"
```

Inspection shows the OPF or ComicInfo, an existing sidecar, and detected CBZ chapters without modifying files. For CBZ, `detected_bookmarks` includes fractional navigation labels while `detected_chapters` retains integer progress values.

To build from `cli/` with Go 1.23 or later:

```sh
go test ./...
go vet ./...
go build -trimpath -ldflags="-s -w" -o kodango .
```
