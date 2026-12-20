package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, path string, files map[string]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	_ = writer.SetComment("keep archive comment")
	for name, content := range files {
		stream, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
func cbzFiles() map[string]string {
	return map[string]string{"Chapter 10/1.jpg": "ten", "Chapter 2/1.jpg": "two", "Chapter 1/1.jpg": "one"}
}
func epubFiles(version string) map[string]string {
	return map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
		"OPS/book.opf":           `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="` + version + `" unique-identifier="BookId"><metadata><dc:title>I</dc:title><dc:identifier id="BookId" opf:scheme="ISBN">9781234567890</dc:identifier><dc:creator opf:role="aut">Original author</dc:creator><dc:subject>fantasy</dc:subject><dc:description>https://myanimelist.net/manga/12</dc:description><meta name="cover" content="cover-id"/></metadata><manifest><item id="cover-id" href="cover.jpg" media-type="image/jpeg"/><item id="one" href="one.xhtml" media-type="application/xhtml+xml"/><item id="toc" href="toc.ncx" media-type="application/x-dtbncx+xml"/></manifest><spine toc="toc"><itemref idref="one"/></spine></package>`,
		"OPS/one.xhtml":          "<html><body>Unchanged book text 日本語</body></html>", "OPS/cover.jpg": "cover bytes", "OPS/toc.ncx": "unchanged chapter index",
	}
}
func invoke(t *testing.T, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if err := run(args, &out, &stderr); err != nil {
		t.Fatalf("%v: %v %s", args, err, stderr.String())
	}
	return out.String()
}
func reject(t *testing.T, args ...string) {
	t.Helper()
	if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatalf("command unexpectedly succeeded: %v", args)
	}
}
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func readMember(t *testing.T, path, name string) []byte {
	t.Helper()
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	data, err := zipRead(archive, name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func rootXML(t *testing.T, data []byte) *xmlElement {
	t.Helper()
	doc, err := parseXML(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc.root()
}

func TestCBZCopyPreservesMetadataImagesAndNaturalChapterOrder(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Novel Volumen 6.cbz")
	files := cbzFiles()
	files["ComicInfo.xml"] = `<ComicInfo><Writer>Author</Writer><Summary>Keep me</Summary><Tags>novel, fantasy</Tags><Notes>Keep notes mal_id:12</Notes><Web>https://myanimelist.net/manga/12</Web></ComicInfo>`
	fixture(t, book, files)
	original := readFile(t, book)
	invoke(t, "cbz", book, "--series", "Full title 日本語", "--mal-id", "129988")
	if !bytes.Equal(original, readFile(t, book)) {
		t.Fatal("original changed")
	}
	output := filepath.Join(dir, "Novel Volumen 6.dango.cbz")
	root := rootXML(t, readMember(t, output, "ComicInfo.xml"))
	for field, want := range map[string]string{"Series": "Full title 日本語", "Volume": "6", "Writer": "Author", "Summary": "Keep me", "Tags": "novel, fantasy", "Notes": "Keep notes mal_id:129988"} {
		if got := textField(root, field); got != want {
			t.Errorf("%s=%q want %q", field, got, want)
		}
	}
	pages := first(root.children("Pages")).children("Page")
	if len(pages) != 3 {
		t.Fatalf("pages=%d", len(pages))
	}
	for i, want := range []string{"Chapter 1", "Chapter 2", "Chapter 10"} {
		if pages[i].attr("Bookmark") != want {
			t.Errorf("wrong natural ordering: %s", pages[i].attr("Bookmark"))
		}
	}
	if pages[0].attr("Image") != "0" || pages[0].attr("Type") != "FrontCover" {
		t.Fatal("page indexing changed")
	}
	for name, data := range files {
		if name != "ComicInfo.xml" && string(readMember(t, output, name)) != data {
			t.Fatal("image changed")
		}
	}
}
func TestExistingCBZBookmarksAndExplicitChapterMap(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Book.cbz")
	files := cbzFiles()
	files["ComicInfo.xml"] = `<ComicInfo><Pages><Page Image="0" Bookmark="Chapter 50"/></Pages></ComicInfo>`
	fixture(t, book, files)
	invoke(t, "cbz", book, "--series", "Book")
	output := filepath.Join(dir, "Book.dango.cbz")
	root := rootXML(t, readMember(t, output, "ComicInfo.xml"))
	if first(first(root.children("Pages")).children("Page")).attr("Bookmark") != "Chapter 50" {
		t.Fatal("existing chapter map lost")
	}
	chapters := filepath.Join(dir, "chapters.json")
	if err := os.WriteFile(chapters, []byte(`[{"chapter":40,"page":2},{"chapter":41,"page":3}]`), 0644); err != nil {
		t.Fatal(err)
	}
	invoke(t, "cbz", book, "--series", "Book", "--chapters-json", chapters, "--force")
	root = rootXML(t, readMember(t, output, "ComicInfo.xml"))
	pages := first(root.children("Pages")).children("Page")
	bookmarks := map[string]string{}
	for _, page := range pages {
		if label := page.attr("Bookmark"); label != "" {
			bookmarks[label] = page.attr("Image")
		}
	}
	if len(bookmarks) != 2 || bookmarks["Chapter 40"] != "1" || bookmarks["Chapter 41"] != "2" {
		t.Fatal("explicit pages not translated to zero-based indices")
	}
}

func TestRebuildCBZChaptersFromFoldersWithoutJSON(t *testing.T) {
	for _, folders := range [][]string{{"Chapter 1", "Chapter 2", "Chapter 10"}, {"001", "002", "010"}} {
		t.Run(folders[0], func(t *testing.T) {
			dir := t.TempDir()
			book := filepath.Join(dir, "Book.cbz")
			files := map[string]string{
				folders[0] + "/01.jpg": "first", folders[0] + "/02.jpg": "second",
				folders[1] + "/01.jpg": "third", folders[2] + "/01.jpg": "fourth",
				"ComicInfo.xml": `<ComicInfo><Series>Original series 日本語</Series><Title>Original volume</Title><Writer>Author</Writer><Pages custom="keep"><Page Image="0" Bookmark="Chapter 99" Type="FrontCover" ImageWidth="1200"/><Page Image="1" Bookmark="Wrong" Type="Story" DoublePage="true"/></Pages></ComicInfo>`,
			}
			fixture(t, book, files)
			original := readFile(t, book)
			preview := invoke(t, "cbz", book, "--rebuild-chapters", "--dry-run", "--in-place")
			var plan struct{ Metadata metadata }
			if err := json.Unmarshal([]byte(preview), &plan); err != nil {
				t.Fatal(err)
			}
			if len(plan.Metadata.Chapters) != 3 || plan.Metadata.Chapters[1] != (chapter{Chapter: 2, Page: 3}) {
				t.Fatalf("incorrect detected chapter map: %+v", plan.Metadata.Chapters)
			}
			if _, err := os.Stat(book + ".bak"); !os.IsNotExist(err) {
				t.Fatal("dry run created a backup")
			}
			invoke(t, "cbz", book, "--rebuild-chapters")
			output := filepath.Join(dir, "Book.dango.cbz")
			if !bytes.Equal(original, readFile(t, book)) {
				t.Fatal("original changed")
			}
			root := rootXML(t, readMember(t, output, "ComicInfo.xml"))
			for field, want := range map[string]string{"Series": "Original series 日本語", "Title": "Original volume", "Writer": "Author"} {
				if textField(root, field) != want {
					t.Fatalf("%s was not preserved", field)
				}
			}
			pages := first(root.children("Pages"))
			if pages.attr("custom") != "keep" {
				t.Fatal("Pages attributes lost")
			}
			bookmarks := map[string]string{}
			for _, page := range pages.children("Page") {
				if label := page.attr("Bookmark"); label != "" {
					bookmarks[page.attr("Image")] = label
				}
				if page.attr("Image") == "0" && (page.attr("Type") != "FrontCover" || page.attr("ImageWidth") != "1200") {
					t.Fatal("cover attributes lost")
				}
				if page.attr("Image") == "1" && (page.attr("Bookmark") != "" || page.attr("Type") != "Story" || page.attr("DoublePage") != "true") {
					t.Fatal("stale bookmark was not removed or unrelated page attributes lost")
				}
			}
			if len(bookmarks) != 3 || bookmarks["0"] != "Chapter 1" || bookmarks["2"] != "Chapter 2" || bookmarks["3"] != "Chapter 10" {
				t.Fatalf("wrong rebuilt bookmarks: %+v", bookmarks)
			}
			for name, content := range files {
				if name != "ComicInfo.xml" && string(readMember(t, output, name)) != content {
					t.Fatal("image changed")
				}
			}
		})
	}
}

func TestCBZPagesWithoutBookmarksAreDetectedAutomatically(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Book.cbz")
	files := cbzFiles()
	files["ComicInfo.xml"] = `<ComicInfo><Pages><Page Image="0" Type="Story" ImageHeight="1800"/></Pages></ComicInfo>`
	fixture(t, book, files)
	invoke(t, "cbz", book, "--series", "Book")
	root := rootXML(t, readMember(t, filepath.Join(dir, "Book.dango.cbz"), "ComicInfo.xml"))
	pages := first(root.children("Pages")).children("Page")
	if len(pages) != 3 || pages[0].attr("Bookmark") != "Chapter 1" || pages[0].attr("Type") != "Story" || pages[0].attr("ImageHeight") != "1800" {
		t.Fatal("chapter detection must populate an existing Pages block while retaining annotations")
	}
}

func TestFractionalCBZBookmarksAreIndependentFromProgress(t *testing.T) {
	for _, folders := range [][]string{{"Chapter 1", "Chapter 2.5", "Chapter 2.6", "Chapter 10"}, {"001", "002.5", "002.6", "010"}} {
		for _, rebuild := range []bool{false, true} {
			name := folders[0] + "/automatic"
			if rebuild {
				name = folders[0] + "/rebuild"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				book := filepath.Join(dir, "Book.cbz")
				files := map[string]string{
					folders[0] + "/001.jpg": "one", folders[1] + "/001.jpg": "bonus-a",
					folders[1] + "/002.jpg": "bonus-b", folders[2] + "/001.jpg": "another-bonus",
					folders[3] + "/001.jpg": "ten",
					"ComicInfo.xml":         `<ComicInfo><Series>Book</Series><Writer>Original author</Writer></ComicInfo>`,
				}
				if rebuild {
					files["ComicInfo.xml"] = `<ComicInfo><Series>Book</Series><Writer>Original author</Writer><Pages><Page Image="0" Bookmark="Chapter 99" ImageWidth="1200"/></Pages></ComicInfo>`
				}
				fixture(t, book, files)
				original := readFile(t, book)
				args := []string{"cbz", book, "--series", "Book"}
				if rebuild {
					args = []string{"cbz", book, "--rebuild-chapters"}
				}
				preview := invoke(t, append(args, "--dry-run")...)
				var plan struct{ Metadata metadata }
				if err := json.Unmarshal([]byte(preview), &plan); err != nil {
					t.Fatal(err)
				}
				wantBookmarks := []bookmark{{Label: "Chapter 1", Page: 1}, {Label: "Chapter 2.5", Page: 2}, {Label: "Chapter 2.6", Page: 4}, {Label: "Chapter 10", Page: 5}}
				if len(plan.Metadata.Bookmarks) != len(wantBookmarks) {
					t.Fatalf("preview omitted bookmarks: %+v", plan.Metadata.Bookmarks)
				}
				for i, want := range wantBookmarks {
					if plan.Metadata.Bookmarks[i] != want {
						t.Fatalf("bookmark %d: %+v, want %+v", i, plan.Metadata.Bookmarks[i], want)
					}
				}
				if len(plan.Metadata.Chapters) != 2 || plan.Metadata.Chapters[0] != (chapter{Chapter: 1, Page: 1}) || plan.Metadata.Chapters[1] != (chapter{Chapter: 10, Page: 5}) {
					t.Fatalf("fractional bookmarks changed integer progress: %+v", plan.Metadata.Chapters)
				}
				output := filepath.Join(dir, "Book.dango.cbz")
				if _, err := os.Stat(output); !os.IsNotExist(err) {
					t.Fatal("dry run wrote an archive")
				}
				invoke(t, args...)
				root := rootXML(t, readMember(t, output, "ComicInfo.xml"))
				pages := first(root.children("Pages")).children("Page")
				if len(pages) != len(wantBookmarks) {
					t.Fatalf("embedded bookmark count=%d, want %d", len(pages), len(wantBookmarks))
				}
				for i, want := range wantBookmarks {
					if pages[i].attr("Bookmark") != want.Label || number(pages[i].attr("Image")) != want.Page-1 {
						t.Fatalf("embedded bookmark %d is incorrect", i)
					}
				}
				if rebuild && pages[0].attr("ImageWidth") != "1200" {
					t.Fatal("rebuild lost unrelated page attributes")
				}
				var inspected struct {
					Chapters  []chapter  `json:"detected_chapters"`
					Bookmarks []bookmark `json:"detected_bookmarks"`
				}
				if err := json.Unmarshal([]byte(invoke(t, "inspect", output)), &inspected); err != nil {
					t.Fatal(err)
				}
				if len(inspected.Bookmarks) != 4 || len(inspected.Chapters) != 2 {
					t.Fatal("inspection must distinguish navigation bookmarks from integer progress")
				}
				if !bytes.Equal(original, readFile(t, book)) {
					t.Fatal("original changed")
				}
				for name, content := range files {
					if name != "ComicInfo.xml" && string(readMember(t, output, name)) != content {
						t.Fatal("image changed")
					}
				}
			})
		}
	}
}

func TestFractionalOnlyCBZPreservesExactBookmarkLabels(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Bonus.cbz")
	fixture(t, book, map[string]string{"Chapter 3.5000000000000000001/001.jpg": "bonus"})
	invoke(t, "cbz", book, "--rebuild-chapters", "--series", "Bonus")
	root := rootXML(t, readMember(t, filepath.Join(dir, "Bonus.dango.cbz"), "ComicInfo.xml"))
	page := first(first(root.children("Pages")).children("Page"))
	if page.attr("Bookmark") != "Chapter 3.5000000000000000001" || page.attr("Image") != "0" {
		t.Fatal("fractional bookmark was rounded, omitted or assigned to the wrong image")
	}
}

func TestRebuildChaptersRejectsMissingDetectionAndConflictingOptions(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Book.cbz")
	fixture(t, book, map[string]string{"001.jpg": "page", "ComicInfo.xml": `<ComicInfo><Series>Book</Series><Pages><Page Image="0" Bookmark="Chapter 1"/></Pages></ComicInfo>`})
	reject(t, "cbz", book, "--rebuild-chapters")
	if _, err := os.Stat(filepath.Join(dir, "Book.dango.cbz")); !os.IsNotExist(err) {
		t.Fatal("failed detection wrote an output")
	}
	reject(t, "cbz", book, "--rebuild-chapters", "--chapters-json", filepath.Join(dir, "missing.json"))
	reject(t, "epub", book, "--rebuild-chapters")
	reject(t, "sidecar", book, "--rebuild-chapters")
	fixture(t, book, cbzFiles())
	reject(t, "cbz", book, "--rebuild-chapters")
	invoke(t, "cbz", book, "--rebuild-chapters", "--series", "New series")
}
func TestSidecarPreservesExtraFieldsAndUnspecifiedIDs(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Novel.epub")
	fixture(t, book, epubFiles("3.0"))
	original := readFile(t, book)
	path := sidecarPath(book)
	if err := os.WriteFile(path, []byte(`{"media_type":"novel","custom":"keep","identifiers":{"anilist_id":133484}}`), 0644); err != nil {
		t.Fatal(err)
	}
	reject(t, "sidecar", book, "--series", "Full title", "--mal-id", "129988")
	invoke(t, "sidecar", book, "--series", "Título 日本語", "--mal-id", "129988", "--volume", "6", "--force")
	var data map[string]any
	if err := json.Unmarshal(readFile(t, path), &data); err != nil {
		t.Fatal(err)
	}
	if data["title"] != "Título 日本語" || data["media_type"] != "novel" || data["custom"] != "keep" {
		t.Fatalf("bad sidecar: %+v", data)
	}
	ids := data["identifiers"].(map[string]any)
	if ids["mal_id"] != float64(129988) || ids["anilist_id"] != float64(133484) {
		t.Fatalf("IDs lost: %+v", ids)
	}
	if !bytes.Equal(original, readFile(t, book)) {
		t.Fatal("sidecar modified EPUB")
	}
	if !strings.Contains(invoke(t, "inspect", book), "Título 日本語") {
		t.Fatal("inspect missing sidecar")
	}
}
func TestEPUBMetadataPreservesResourcesNamespacesAndISBN(t *testing.T) {
	for _, version := range []string{"2.0", "3.0"} {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			book := filepath.Join(dir, "Novel.epub")
			files := epubFiles(version)
			fixture(t, book, files)
			original := readFile(t, book)
			invoke(t, "epub", book, "--series", "Full novel title", "--title", "Volume subtitle", "--volume", "6", "--mal-id", "129988", "--anilist-id", "133484")
			if !bytes.Equal(original, readFile(t, book)) {
				t.Fatal("original EPUB changed")
			}
			output := filepath.Join(dir, "Novel.dango.epub")
			opf := readMember(t, output, "OPS/book.opf")
			root := rootXML(t, opf)
			meta := first(root.children("metadata"))
			if textField(meta, "title") != "Volume subtitle" || textField(meta, "creator") != "Original author" {
				t.Fatal("title or author incorrect")
			}
			identifier := first(meta.children("identifier"))
			if identifier.text() != "9781234567890" || identifier.attr("id") != "BookId" {
				t.Fatal("ISBN lost")
			}
			foundScheme := false
			for _, attr := range identifier.Attrs {
				if attr.Name == (xml.Name{Space: "opf", Local: "scheme"}) && attr.Value == "ISBN" {
					foundScheme = true
				}
			}
			if !foundScheme {
				t.Fatal("OPF namespace lost on ISBN scheme")
			}
			if root.attr("unique-identifier") != "BookId" || first(root.children("spine")).attr("toc") != "toc" {
				t.Fatal("book identity or spine changed")
			}
			if strings.Contains(string(opf), "manga/12</") {
				t.Fatal("stale catalog ID survived")
			}
			for name, data := range files {
				if name != "OPS/book.opf" && string(readMember(t, output, name)) != data {
					t.Fatalf("resource changed: %s", name)
				}
			}
			archive, err := zip.OpenReader(output)
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			if archive.File[0].Name != "mimetype" || archive.File[0].Method != zip.Store {
				t.Fatal("EPUB mimetype must be first and uncompressed")
			}
			if archive.Comment != "keep archive comment" {
				t.Fatal("archive comment lost")
			}
			if version == "3.0" && !strings.Contains(string(opf), `property="group-position"`) {
				t.Fatal("missing EPUB3 series metadata")
			}
		})
	}
}
func TestDryRunBackupsAndOutputProtection(t *testing.T) {
	for _, command := range []string{"cbz", "epub"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			book := filepath.Join(dir, "Book."+command)
			files := cbzFiles()
			if command == "epub" {
				files = epubFiles("3.0")
			}
			fixture(t, book, files)
			original := readFile(t, book)
			invoke(t, command, book, "--series", "Title", "--in-place", "--dry-run")
			if _, err := os.Stat(book + ".bak"); !os.IsNotExist(err) {
				t.Fatal("dry-run wrote backup")
			}
			invoke(t, command, book, "--series", "Title", "--in-place")
			if !bytes.Equal(original, readFile(t, book+".bak")) {
				t.Fatal("backup differs from original")
			}
			changed := readFile(t, book)
			reject(t, command, book, "--series", "Other", "--in-place", "--force")
			if !bytes.Equal(changed, readFile(t, book)) || !bytes.Equal(original, readFile(t, book+".bak")) {
				t.Fatal("previous backup or book overwritten")
			}
			reject(t, command, book, "--series", "Other", "--output", book)
		})
	}
}
func TestInvalidInputsNeverWrite(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "Book.cbz")
	fixture(t, book, cbzFiles())
	for _, args := range [][]string{{"--mal-id", "-1"}, {"--anilist-id", "0"}, {"--volume", "-2"}, {"--media-type", "anime"}} {
		reject(t, append([]string{"cbz", book, "--series", "Book"}, args...)...)
	}
	chapters := filepath.Join(dir, "chapters.json")
	for _, data := range []string{`[{"chapter":1,"page":4}]`, `[{"chapter":1,"page":1},{"chapter":2,"page":1}]`, `[{"chapter":1.5,"page":1}]`, `[{"page":1}]`} {
		if err := os.WriteFile(chapters, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		reject(t, "cbz", book, "--series", "Book", "--chapters-json", chapters)
	}
	if _, err := os.Stat(filepath.Join(dir, "Book.dango.cbz")); !os.IsNotExist(err) {
		t.Fatal("invalid inputs created output")
	}
	files := cbzFiles()
	files["ComicInfo.xml"] = "<ComicInfo>broken"
	fixture(t, book, files)
	reject(t, "cbz", book, "--series", "Book")
}
