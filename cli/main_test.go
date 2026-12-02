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
	if pages[0].attr("Image") != "1" || pages[1].attr("Image") != "2" {
		t.Fatal("explicit pages not translated to zero-based indices")
	}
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
