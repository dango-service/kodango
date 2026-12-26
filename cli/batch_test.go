package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func createTestCBZ(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create cbz: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"Chapter 1/001.jpg", "Chapter 2/001.jpg"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write([]byte("fake-jpeg"))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func TestDetectVolumeFromFilename(t *testing.T) {
	cases := map[string]int{
		"Berserk Vol. 03.cbz":      3,
		"Dune Volume 12.epub":      12,
		"Vagabond Tomo 4.cbz":      4,
		"Series_v05_digital.cbz":   5,
		"Standalone One Shot.cbz":  0,
	}
	for name, want := range cases {
		if got := detectVolumeFromFilename(name); got != want {
			t.Errorf("detectVolumeFromFilename(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestCLIBatchInspectAutoVolumeAndSidecarRoundTrip(t *testing.T) {
	dir := t.TempDir()
	book1 := filepath.Join(dir, "Series Vol. 01.cbz")
	book2 := filepath.Join(dir, "Series Vol. 02.cbz")
	createTestCBZ(t, book1)
	createTestCBZ(t, book2)

	// 1. Inspect directory before tagging -> both missing IDs
	var out, errBuf bytes.Buffer
	if err := run([]string{"inspect", "--dir", dir}, &out, &errBuf); err != nil {
		t.Fatalf("inspect --dir failed: %v (%s)", err, errBuf.String())
	}
	var audit struct {
		Total      int `json:"total"`
		MissingIDs int `json:"missing_ids"`
	}
	if err := json.Unmarshal(out.Bytes(), &audit); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	if audit.Total != 2 || audit.MissingIDs != 2 {
		t.Fatalf("unexpected initial audit: %+v", audit)
	}

	// 2. Batch tag with --auto-volume and --export-sidecar
	out.Reset()
	errBuf.Reset()
	if err := run([]string{
		"cbz", "--dir", dir,
		"--series", "Test Series",
		"--media-type", "manga",
		"--mal-id", "1234",
		"--anilist-id", "5678",
		"--auto-volume",
		"--export-sidecar",
		"--in-place",
	}, &out, &errBuf); err != nil {
		t.Fatalf("batch cbz failed: %v (%s)", err, errBuf.String())
	}
	var batch struct {
		Processed int `json:"processed"`
		Results   []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &batch); err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	if batch.Processed != 2 || batch.Results[0].Status != "ok" || batch.Results[1].Status != "ok" {
		t.Fatalf("unexpected batch result: %+v", batch)
	}

	// Confirm sidecar files were created
	sc1 := sidecarPath(book1)
	scData, ok, err := loadSidecarMetadata(sc1)
	if err != nil || !ok {
		t.Fatalf("expected sidecar at %s (err=%v)", sc1, err)
	}
	if scData.Volume != 1 || scData.Identifiers["mal_id"] != 1234 || scData.Identifiers["anilist_id"] != 5678 {
		t.Fatalf("unexpected sidecar metadata: %+v", scData)
	}

	// 3. Re-tag a fresh copy using --from-sidecar (omitting --series & IDs)
	out.Reset()
	errBuf.Reset()
	fresh := filepath.Join(t.TempDir(), "Series Vol. 01.cbz")
	createTestCBZ(t, fresh)
	rawSC, _ := os.ReadFile(sc1)
	if err := os.WriteFile(sidecarPath(fresh), rawSC, 0o600); err != nil {
		t.Fatalf("copy sidecar: %v", err)
	}
	if err := run([]string{"cbz", fresh, "--from-sidecar", "--mal-id", "9999", "--dry-run"}, &out, &errBuf); err != nil {
		t.Fatalf("--from-sidecar failed: %v (%s)", err, errBuf.String())
	}
	var dry struct {
		Metadata metadata `json:"metadata"`
	}
	if err := json.Unmarshal(out.Bytes(), &dry); err != nil {
		t.Fatalf("decode dry-run: %v", err)
	}
	if dry.Metadata.Title != "Test Series" || dry.Metadata.Volume != 1 || dry.Metadata.Identifiers["mal_id"] != 9999 || dry.Metadata.Identifiers["anilist_id"] != 5678 {
		t.Fatalf("unexpected merged sidecar metadata: %+v", dry.Metadata)
	}

	// 4. Inspect directory after tagging -> 0 missing IDs
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"inspect", "--dir", dir}, &out, &errBuf); err != nil {
		t.Fatalf("inspect --dir after tag failed: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &audit); err != nil {
		t.Fatalf("decode audit 2: %v", err)
	}
	if audit.MissingIDs != 0 {
		t.Fatalf("expected 0 missing IDs after batch tag, got %+v", audit)
	}
}

func createTestEPUB(t *testing.T, path, opfXML, ncxXML string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create epub: %v", err)
	}
	zw := zip.NewWriter(f)
	mime, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		t.Fatalf("mime header: %v", err)
	}
	_, _ = mime.Write([]byte("application/epub+zip"))
	container, _ := zw.Create("META-INF/container.xml")
	_, _ = container.Write([]byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	opf, _ := zw.Create("OEBPS/content.opf")
	_, _ = opf.Write([]byte(opfXML))
	if ncxXML != "" {
		ncx, _ := zw.Create("OEBPS/toc.ncx")
		_, _ = ncx.Write([]byte(ncxXML))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func TestKodangoCLIMetadataAndInspectFixes(t *testing.T) {
	t.Run("preserves capitalized Manhwa and strips Light Novel on override", func(t *testing.T) {
		dir := t.TempDir()
		cbzPath := filepath.Join(dir, "Solo.cbz")
		createTestCBZ(t, cbzPath)
		var out, errBuf bytes.Buffer
		if err := run([]string{"cbz", cbzPath, "--series", "Solo", "--media-type", "manhwa", "--in-place"}, &out, &errBuf); err != nil {
			t.Fatalf("initial cbz tag: %v (%s)", err, errBuf.String())
		}
		// Rewrite ComicInfo Tags to capitalized Manhwa and verify preservation when --media-type omitted
		arch, err := zip.OpenReader(cbzPath)
		if err != nil {
			t.Fatal(err)
		}
		ciRaw, err := zipRead(arch, "ComicInfo.xml")
		arch.Close()
		if err != nil {
			t.Fatal(err)
		}
		updatedCI := bytes.ReplaceAll(ciRaw, []byte("<Tags>manhwa</Tags>"), []byte("<Tags>Manhwa, Action</Tags>"))
		if err := rewriteArchive(cbzPath, cbzPath, map[string][]byte{"ComicInfo.xml": updatedCI}, false, false, true); err != nil {
			t.Fatal(err)
		}
		// Note: rewriteArchive with inPlace=false writes temp and renames over cbzPath
		out.Reset()
		if err := run([]string{"cbz", cbzPath, "--series", "Solo", "--dry-run"}, &out, &errBuf); err != nil {
			t.Fatalf("cbz preserve dry-run: %v (%s)", err, errBuf.String())
		}
		var res struct {
			Metadata metadata `json:"metadata"`
		}
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Metadata.MediaType != "manhwa" {
			t.Fatalf("expected capitalized Manhwa preserved, got %q", res.Metadata.MediaType)
		}

		// EPUB with Light Novel + calibre:series_index="6.0"
		epubPath := filepath.Join(dir, "Book.epub")
		opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Book</dc:title><dc:subject>Light Novel</dc:subject><dc:subject>Fantasy</dc:subject><meta name="calibre:series_index" content="6.0"/></metadata></package>`
		createTestEPUB(t, epubPath, opf, "")
		out.Reset()
		outEPUB := filepath.Join(dir, "Book.out.epub")
		if err := run([]string{"epub", epubPath, "--series", "Book", "--media-type", "manga", "--output", outEPUB}, &out, &errBuf); err != nil {
			t.Fatalf("epub override failed: %v (%s)", err, errBuf.String())
		}
		var epubRes struct {
			Metadata metadata `json:"metadata"`
		}
		if err := json.NewDecoder(&out).Decode(&epubRes); err != nil {
			t.Fatal(err)
		}
		if epubRes.Metadata.Volume != 6 {
			t.Fatalf("expected decimal calibre:series_index 6.0 -> volume 6, got %d", epubRes.Metadata.Volume)
		}
		epubArch, err := zip.OpenReader(outEPUB)
		if err != nil {
			t.Fatal(err)
		}
		_, opfDoc, err := epubPackage(epubArch)
		epubArch.Close()
		if err != nil {
			t.Fatal(err)
		}
		opfText := string(opfDoc.bytes())
		if bytes.Contains([]byte(opfText), []byte("Light Novel")) {
			t.Fatalf("expected Light Novel subject removed on --media-type manga: %s", opfText)
		}
	})

	t.Run("inspect --dir parses EPUB NCX, filename IDs, and avoids prose false positives", func(t *testing.T) {
		dir := t.TempDir()
		epub1 := filepath.Join(dir, "Novel [mal=129988].epub")
		opf1 := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Novel Vol 1</dc:title><meta name="calibre:series" content="Great Novel"/><dc:description>This story mentions anilist without any numeric ID.</dc:description></metadata></package>`
		ncx1 := `<?xml version="1.0"?><ncx><navMap><navPoint><navLabel><text>Chapter 1</text></navLabel></navPoint><navPoint><navLabel><text>Chapter 2</text></navLabel></navPoint></navMap></ncx>`
		createTestEPUB(t, epub1, opf1, ncx1)

		epub2 := filepath.Join(dir, "NoID.epub")
		opf2 := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>NoID</dc:title><dc:description>Mentions anilist and mal_id:0</dc:description></metadata></package>`
		createTestEPUB(t, epub2, opf2, "")

		var out, errBuf bytes.Buffer
		if err := run([]string{"inspect", "--dir", dir}, &out, &errBuf); err != nil {
			t.Fatalf("inspect --dir failed: %v", err)
		}
		var audit struct {
			Total           int `json:"total"`
			MissingIDs      int `json:"missing_ids"`
			MissingChapters int `json:"missing_chapters"`
			Books           []struct {
				Series       string         `json:"series"`
				Identifiers  map[string]int `json:"identifiers"`
				ChapterCount int            `json:"chapter_count"`
				MissingIDs   bool           `json:"missing_ids"`
			} `json:"books"`
		}
		if err := json.Unmarshal(out.Bytes(), &audit); err != nil {
			t.Fatal(err)
		}
		if audit.Total != 2 || audit.MissingIDs != 1 || audit.MissingChapters != 1 {
			t.Fatalf("unexpected EPUB audit summary: %+v", audit)
		}
		if audit.Books[1].Series != "Great Novel" || audit.Books[1].Identifiers["mal_id"] != 129988 || audit.Books[1].ChapterCount != 2 {
			t.Fatalf("expected Great Novel / mal_id=129988 / 2 chapters, got %+v", audit.Books[1])
		}
	})

	t.Run("sidecar accepts string IDs and series key, skips .dango outputs, cleans .bak on failure", func(t *testing.T) {
		dir := t.TempDir()
		scPath := filepath.Join(dir, "book.json")
		if err := os.WriteFile(scPath, []byte(`{"series":"My Series","media_type":"Light Novel","identifiers":{"mal_id":"4567","anilist_id":"8910"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		sc, ok, err := loadSidecarMetadata(scPath)
		if err != nil || !ok {
			t.Fatalf("loadSidecarMetadata failed: ok=%t err=%v", ok, err)
		}
		if sc.Title != "My Series" || sc.MediaType != "novel" || sc.Identifiers["mal_id"] != 4567 || sc.Identifiers["anilist_id"] != 8910 {
			t.Fatalf("unexpected parsed sidecar: %+v", sc)
		}

		orig := filepath.Join(dir, "A.cbz")
		copyOut := filepath.Join(dir, "A.dango.cbz")
		createTestCBZ(t, orig)
		createTestCBZ(t, copyOut)
		books, err := listBooksInDir(dir, "cbz")
		if err != nil || len(books) != 1 || books[0] != orig {
			t.Fatalf("expected *.dango.cbz skipped, got %v err=%v", books, err)
		}

		badZip := filepath.Join(dir, "broken.cbz")
		if err := os.WriteFile(badZip, []byte("not-a-zip"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := rewriteArchive(badZip, badZip, map[string][]byte{}, false, true, false); err == nil {
			t.Fatal("expected error rewriting invalid zip")
		}
		if _, err := os.Stat(badZip + ".bak"); !os.IsNotExist(err) {
			t.Fatalf("expected orphan .bak removed after failure, err=%v", err)
		}
	})
}
