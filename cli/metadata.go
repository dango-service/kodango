package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const opfNamespace = "http://www.idpf.org/2007/opf"
const dcNamespace = "http://purl.org/dc/elements/1.1/"

var chapterRE = regexp.MustCompile(`(?i)(?:chapters?|cap[ií]tulos?|cap|ch|\bc)[\s.#:_-]*([0-9]+(?:\.[0-9]+)?)`)
var chapterLabelRE = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
var volumeRE = regexp.MustCompile(`(?i)(?:\bvol(?:umen?)?[\s.#:_-]*|\btomo\s*|\(\s*v|\bv)([0-9]+)`)
var malIDPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)myanimelist\.net/manga/([0-9]+)`),
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])mal(?:_id)?\s*[:=\-]\s*([0-9]+)`),
	regexp.MustCompile(`(?i)\[mal\s*[:=\-]\s*([0-9]+)\]`),
}
var anilistIDPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)anilist\.co/manga/([0-9]+)`),
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])(?:anilist(?:_id)?|al_id)\s*[:=\-]\s*([0-9]+)`),
	regexp.MustCompile(`(?i)\[al\s*[:=\-]\s*([0-9]+)\]`),
}

func normalizeReadingType(raw string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(raw))
	t = strings.ReplaceAll(t, "-", "_")
	t = strings.Join(strings.Fields(t), "_")
	switch t {
	case "manga", "manhwa", "manhua", "novel", "oneshot":
		return t, true
	case "light_novel", "web_novel", "webnovel", "novela", "novela_ligera":
		return "novel", true
	}
	return "", false
}

func readingType(value string) bool {
	_, ok := normalizeReadingType(value)
	return ok
}

func extractCatalogIDs(text string) map[string]int {
	ids := map[string]int{}
	for _, re := range malIDPatterns {
		if m := re.FindStringSubmatch(text); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				ids["mal_id"] = n
				break
			}
		}
	}
	for _, re := range anilistIDPatterns {
		if m := re.FindStringSubmatch(text); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				ids["anilist_id"] = n
				break
			}
		}
	}
	return ids
}

func number(value string) int {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	if n, err := strconv.Atoi(trimmed); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) && f > 0 && f < float64(math.MaxInt32) {
		return int(f)
	}
	return 0
}
func first(nodes []*xmlElement) *xmlElement {
	if len(nodes) > 0 {
		return nodes[0]
	}
	return nil
}
func textField(node *xmlElement, local string) string {
	if field := first(node.children(local)); field != nil {
		return field.text()
	}
	return ""
}

func readChapters(path string) ([]chapter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []chapter
	// Pointer fields detect missing page/chapter instead of inventing chapter 0.
	var input []struct {
		Chapter *int `json:"chapter"`
		Page    *int `json:"page"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &input); err != nil {
		return nil, err
	}
	if len(input) == 0 {
		return nil, fmt.Errorf("chapter map must not be empty")
	}
	chapters, pages := map[int]bool{}, map[int]bool{}
	for _, row := range input {
		if row.Chapter == nil || row.Page == nil || *row.Chapter < 0 || *row.Page < 1 {
			return nil, fmt.Errorf("chapters require integer chapter >= 0 and page >= 1")
		}
		if chapters[*row.Chapter] || pages[*row.Page] {
			return nil, fmt.Errorf("chapter numbers and starting pages must be unique")
		}
		chapters[*row.Chapter], pages[*row.Page] = true, true
		rows = append(rows, chapter{Chapter: *row.Chapter, Page: *row.Page})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Page < rows[j].Page })
	return rows, nil
}

func naturalLess(a, b string) bool {
	left, right := []byte(a), []byte(b)
	for i := range left {
		if left[i] >= 'a' && left[i] <= 'z' {
			left[i] -= 32
		}
	}
	for i := range right {
		if right[i] >= 'a' && right[i] <= 'z' {
			right[i] -= 32
		}
	}
	i, j := 0, 0
	for i < len(left) && j < len(right) {
		if left[i] >= '0' && left[i] <= '9' && right[j] >= '0' && right[j] <= '9' {
			endA, endB := i, j
			for endA < len(left) && left[endA] >= '0' && left[endA] <= '9' {
				endA++
			}
			for endB < len(right) && right[endB] >= '0' && right[endB] <= '9' {
				endB++
			}
			numA, numB := strings.TrimLeft(string(left[i:endA]), "0"), strings.TrimLeft(string(right[j:endB]), "0")
			if len(numA) != len(numB) {
				return len(numA) < len(numB)
			}
			if numA != numB {
				return numA < numB
			}
			i, j = endA, endB
		} else {
			if left[i] != right[j] {
				return left[i] < right[j]
			}
			i++
			j++
		}
	}
	if i != len(left) || j != len(right) {
		return i == len(left)
	}
	return a < b
}
func imageChapters(archive *zip.ReadCloser) (int, []chapter, []bookmark) {
	var names []string
	for _, file := range archive.File {
		switch strings.ToLower(filepath.Ext(file.Name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".avif", ".jxl", ".tif", ".tiff":
			if !file.FileInfo().IsDir() {
				names = append(names, file.Name)
			}
		}
	}
	sort.Slice(names, func(i, j int) bool { return naturalLess(names[i], names[j]) })
	var rows []chapter
	var bookmarks []bookmark
	seen := map[string]bool{}
	for i, name := range names {
		parts := strings.Split(name, "/")
		if len(parts) < 2 {
			continue
		}
		folder := parts[len(parts)-2]
		match := chapterRE.FindStringSubmatch(folder)
		value := folder
		if len(match) > 1 {
			value = match[1]
		}
		value = strings.TrimSpace(value)
		if !chapterLabelRE.MatchString(value) {
			continue
		}
		whole, fraction, fractional := strings.Cut(value, ".")
		whole = strings.TrimLeft(whole, "0")
		if whole == "" {
			whole = "0"
		}
		value = whole
		if fractional {
			value += "." + fraction
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		bookmarks = append(bookmarks, bookmark{Label: "Chapter " + value, Page: i + 1})
		// Reader navigation is independent from Dango's integer progress values.
		if chapterNumber, err := strconv.Atoi(value); err == nil {
			rows = append(rows, chapter{Chapter: chapterNumber, Page: i + 1})
		}
	}
	return len(names), rows, bookmarks
}

func replaceReferences(node *xmlElement, ids map[string]int) {
	transform := func(text string) string {
		for key, id := range ids {
			provider, domain, short := "mal", "myanimelist.net", "mal"
			if key == "anilist_id" {
				provider, domain, short = "anilist", "anilist.co", "al"
			}
			patterns := []string{`(?i)(` + regexp.QuoteMeta(domain) + `/manga/)[0-9]+`, `(?i)(\b` + provider + `(?:_id)?\s*[:=\-]\s*)[0-9]+`, `(?i)(\[` + short + `\s*[=\-]\s*)[0-9]+`}
			for _, pattern := range patterns {
				text = regexp.MustCompile(pattern).ReplaceAllString(text, `${1}`+strconv.Itoa(id))
			}
		}
		return text
	}
	for i := range node.Parts {
		if child := node.Parts[i].Element; child != nil {
			replaceReferences(child, ids)
		} else if text, ok := node.Parts[i].Token.(xml.CharData); ok {
			node.Parts[i].Token = xml.CharData(transform(string(text)))
		}
	}
	for i := range node.Attrs {
		if node.Attrs[i].Name.Local == "content" || node.Attrs[i].Name.Local == "href" {
			node.Attrs[i].Value = transform(node.Attrs[i].Value)
		}
	}
}

func prepareCBZ(opts options, data metadata) (map[string][]byte, metadata, error) {
	archive, err := zip.OpenReader(opts.Book)
	if err != nil {
		return nil, data, err
	}
	defer archive.Close()
	pageCount, detected, detectedBookmarks := imageChapters(archive)
	if pageCount == 0 {
		return nil, data, fmt.Errorf("CBZ contains no supported images")
	}
	name := "ComicInfo.xml"
	doc := &xmlDocument{Parts: []xmlPart{{Element: &xmlElement{Name: xml.Name{Local: "ComicInfo"}}}}}
	for _, file := range archive.File {
		if strings.EqualFold(file.Name, "ComicInfo.xml") {
			name = file.Name
			content, err := zipRead(archive, name)
			if err != nil {
				return nil, data, err
			}
			doc, err = parseXML(content)
			if err != nil {
				return nil, data, err
			}
			break
		}
	}
	root := doc.root()
	if root.Name.Local != "ComicInfo" {
		return nil, data, fmt.Errorf("unexpected ComicInfo root")
	}
	if data.Title == "" {
		data.Title = strings.TrimSpace(textField(root, "Series"))
		if data.Title == "" {
			return nil, data, fmt.Errorf("CBZ has no series; provide --series TITLE")
		}
	}
	if data.MediaType == "" {
		data.MediaType = "manga"
		for _, tag := range strings.FieldsFunc(textField(root, "Tags"), func(r rune) bool { return r == ',' || r == ';' }) {
			tag = strings.TrimSpace(tag)
			if mt, ok := normalizeReadingType(tag); ok {
				data.MediaType = mt
				break
			}
		}
	}
	if data.Volume == 0 {
		data.Volume = number(textField(root, "Volume"))
	}
	if data.Volume == 0 {
		if match := volumeRE.FindStringSubmatch(filepath.Base(opts.Book)); len(match) > 1 {
			data.Volume = number(match[1])
		}
	}
	root.setField("Series", data.Title)
	if textField(root, "Title") == "" {
		root.setField("Title", data.Title)
	}
	if data.Volume > 0 {
		root.setField("Volume", strconv.Itoa(data.Volume))
	}
	root.setField("PageCount", strconv.Itoa(pageCount))
	tags := []string{data.MediaType}
	for _, tag := range strings.FieldsFunc(textField(root, "Tags"), func(r rune) bool { return r == ',' || r == ';' }) {
		tag = strings.TrimSpace(tag)
		if _, isType := normalizeReadingType(tag); tag != "" && !isType {
			tags = append(tags, tag)
		}
	}
	root.setField("Tags", strings.Join(tags, ", "))
	replaceReferences(root, data.Identifiers)
	for _, key := range []string{"mal_id", "anilist_id"} {
		id := data.Identifiers[key]
		if id == 0 {
			continue
		}
		domain := "myanimelist.net"
		if key == "anilist_id" {
			domain = "anilist.co"
		}
		url := fmt.Sprintf("https://%s/manga/%d", domain, id)
		if !strings.Contains(textField(root, "Web"), url) {
			root.setField("Web", strings.TrimSpace(textField(root, "Web")+" "+url))
		}
		if !strings.Contains(textField(root, "Notes"), key+":"+strconv.Itoa(id)) {
			root.setField("Notes", strings.TrimSpace(textField(root, "Notes")+" "+key+":"+strconv.Itoa(id)))
		}
	}
	existing := first(root.children("Pages"))
	hasBookmarks := false
	if existing != nil {
		for _, page := range existing.children("Page") {
			hasBookmarks = hasBookmarks || strings.TrimSpace(page.attr("Bookmark")) != ""
		}
	}
	if opts.ChaptersFile != "" || opts.RebuildChapters || !hasBookmarks {
		if opts.ChaptersFile == "" {
			data.Chapters = detected
			data.Bookmarks = detectedBookmarks
		} else {
			for _, row := range data.Chapters {
				data.Bookmarks = append(data.Bookmarks, bookmark{Label: fmt.Sprintf("Chapter %d", row.Chapter), Page: row.Page})
			}
		}
		if opts.RebuildChapters && len(data.Bookmarks) == 0 {
			return nil, data, fmt.Errorf("no chapter folders detected; expected Chapter 1, Chapter 1.5 or numeric folders such as 001, 002")
		}
		if len(data.Bookmarks) > 0 {
			if data.Bookmarks[len(data.Bookmarks)-1].Page > pageCount {
				return nil, data, fmt.Errorf("chapter starting page exceeds image count")
			}
			pages := existing
			if pages == nil {
				pages = root.add("", "Pages", "")
			}
			byImage := map[int]*xmlElement{}
			for _, page := range pages.children("Page") {
				// Chapter repair must retain cover types, dimensions and custom attributes.
				attrs := page.Attrs[:0]
				for _, attr := range page.Attrs {
					if attr.Name.Local != "Bookmark" || attr.Name.Space != "" {
						attrs = append(attrs, attr)
					}
				}
				page.Attrs = attrs
				if image, err := strconv.Atoi(page.attr("Image")); err == nil && image >= 0 && image < pageCount && byImage[image] == nil {
					byImage[image] = page
				}
			}
			for _, row := range data.Bookmarks {
				page := byImage[row.Page-1]
				if page == nil {
					page = pages.add("", "Page", "")
					page.setAttr("", "Image", strconv.Itoa(row.Page-1))
				}
				page.setAttr("", "Bookmark", row.Label)
				if row.Page == 1 && page.attr("Type") == "" {
					page.setAttr("", "Type", "FrontCover")
				}
			}
		}
	}
	return map[string][]byte{name: doc.bytes()}, data, nil
}

func epubPackage(archive *zip.ReadCloser) (string, *xmlDocument, error) {
	mimetype, err := zipRead(archive, "mimetype")
	if err != nil {
		return "", nil, err
	}
	if string(mimetype) != "application/epub+zip" {
		return "", nil, fmt.Errorf("invalid EPUB mimetype")
	}
	container, err := zipRead(archive, "META-INF/container.xml")
	if err != nil {
		return "", nil, err
	}
	doc, err := parseXML(container)
	if err != nil {
		return "", nil, err
	}
	rootfiles := first(doc.root().children("rootfiles"))
	if rootfiles == nil {
		return "", nil, fmt.Errorf("EPUB has no rootfiles")
	}
	files := rootfiles.children("rootfile")
	if len(files) != 1 {
		return "", nil, fmt.Errorf("EPUB must identify exactly one OPF package")
	}
	name := files[0].attr("full-path")
	content, err := zipRead(archive, name)
	if err != nil {
		return "", nil, err
	}
	opf, err := parseXML(content)
	return name, opf, err
}
func prepareEPUB(opts options, data metadata) (map[string][]byte, metadata, error) {
	archive, err := zip.OpenReader(opts.Book)
	if err != nil {
		return nil, data, err
	}
	defer archive.Close()
	name, doc, err := epubPackage(archive)
	if err != nil {
		return nil, data, err
	}
	root := doc.root()
	if root.Name.Local != "package" {
		return nil, data, fmt.Errorf("unexpected OPF root")
	}
	meta := first(root.children("metadata"))
	if meta == nil {
		return nil, data, fmt.Errorf("OPF has no metadata")
	}
	meta.setAttr("xmlns", "dc", dcNamespace)
	if data.MediaType == "" {
		data.MediaType = "novel"
		for _, subject := range meta.children("subject") {
			if mt, ok := normalizeReadingType(subject.text()); ok {
				data.MediaType = mt
				break
			}
		}
	}
	calibre := func(key, value string) {
		var match *xmlElement
		for _, node := range meta.children("meta") {
			if node.attr("name") == key {
				if match == nil {
					match = node
				} else {
					meta.remove(node)
				}
			}
		}
		if match == nil {
			match = meta.add("", "meta", "")
			match.setAttr("", "xmlns", opfNamespace)
		}
		match.setAttr("", "name", key)
		match.setAttr("", "content", value)
	}
	for _, node := range meta.children("meta") {
		if data.Volume == 0 && node.attr("name") == "calibre:series_index" {
			data.Volume = number(node.attr("content"))
		}
	}
	for _, node := range meta.children("meta") {
		if data.Volume == 0 && node.attr("property") == "group-position" {
			data.Volume = number(node.text())
		}
	}
	title := opts.Title
	if title == "" {
		title = data.Title
	}
	if node := first(meta.children("title")); node != nil {
		node.setText(title)
	} else {
		meta.add("dc", "title", title)
	}
	calibre("calibre:series", data.Title)
	if data.Volume > 0 {
		calibre("calibre:series_index", strconv.Itoa(data.Volume))
	}
	for _, node := range meta.children("subject") {
		if _, isType := normalizeReadingType(node.text()); isType {
			meta.remove(node)
		}
	}
	meta.add("dc", "subject", data.MediaType)
	replaceReferences(meta, data.Identifiers)
	for _, key := range []string{"mal_id", "anilist_id"} {
		id := data.Identifiers[key]
		if id == 0 {
			continue
		}
		domain, prefix := "myanimelist.net", "mal"
		if key == "anilist_id" {
			domain, prefix = "anilist.co", "anilist"
		}
		var identifier *xmlElement
		for _, node := range meta.children("identifier") {
			if node.attr("id") == "kodango-"+prefix {
				identifier = node
				break
			}
		}
		if identifier == nil {
			identifier = meta.add("dc", "identifier", "")
			identifier.setAttr("", "id", "kodango-"+prefix)
		}
		identifier.setText(fmt.Sprintf("https://%s/manga/%d", domain, id))
	}
	if strings.HasPrefix(root.attr("version"), "3") {
		var collection *xmlElement
		for _, node := range meta.children("meta") {
			if node.attr("property") == "belongs-to-collection" {
				collection = node
				break
			}
		}
		if collection == nil {
			collection = meta.add("", "meta", "")
			collection.setAttr("", "xmlns", opfNamespace)
			collection.setAttr("", "property", "belongs-to-collection")
		}
		collection.setText(data.Title)
		id := collection.attr("id")
		if id == "" {
			id = "kodango-series"
			collection.setAttr("", "id", id)
		}
		setProperty := func(property, refines, value string) {
			var node *xmlElement
			for _, candidate := range meta.children("meta") {
				if candidate.attr("property") == property && candidate.attr("refines") == refines {
					node = candidate
					break
				}
			}
			if node == nil {
				node = meta.add("", "meta", "")
				node.setAttr("", "xmlns", opfNamespace)
				node.setAttr("", "property", property)
				if refines != "" {
					node.setAttr("", "refines", refines)
				}
			}
			node.setText(value)
		}
		setProperty("collection-type", "#"+id, "series")
		if data.Volume > 0 {
			setProperty("group-position", "#"+id, strconv.Itoa(data.Volume))
		}
		setProperty("dcterms:modified", "", time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	}
	return map[string][]byte{name: doc.bytes()}, data, nil
}

func sidecarPath(book string) string { return strings.TrimSuffix(book, filepath.Ext(book)) + ".json" }
func writeSidecar(opts options, data metadata, out io.Writer) error {
	path := sidecarPath(opts.Book)
	result := map[string]any{}
	previous, err := os.ReadFile(path)
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(previous, []byte{0xef, 0xbb, 0xbf})))
		decoder.UseNumber()
		if err := decoder.Decode(&result); err != nil {
			return err
		}
		if result == nil {
			return fmt.Errorf("existing sidecar must contain an object")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	result["title"] = data.Title
	if data.MediaType != "" {
		result["media_type"] = data.MediaType
	} else if result["media_type"] == nil {
		result["media_type"] = "manga"
	}
	if data.Volume > 0 {
		result["volume"] = data.Volume
	}
	if data.Chapters != nil {
		result["chapters"] = data.Chapters
	}
	ids, _ := result["identifiers"].(map[string]any)
	if ids == nil {
		ids = map[string]any{}
	}
	for key, id := range data.Identifiers {
		ids[key] = id
	}
	if len(ids) > 0 {
		result["identifiers"] = ids
	}
	if err := printJSON(out, result); err != nil {
		return err
	}
	if opts.DryRun {
		return nil
	}
	if !opts.Force {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		writeErr := printJSON(file, result)
		closeErr := file.Close()
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".kodango-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := printJSON(temp, result); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
func epubInspectInfo(archive *zip.ReadCloser, doc *xmlDocument) (string, map[string]int, []chapter) {
	series := ""
	ids := map[string]int{}
	if doc != nil {
		root := doc.root()
		if meta := first(root.children("metadata")); meta != nil {
			for _, node := range meta.children("meta") {
				if series == "" && node.attr("name") == "calibre:series" {
					series = strings.TrimSpace(node.attr("content"))
				}
			}
			for _, node := range meta.children("meta") {
				if series == "" && node.attr("property") == "belongs-to-collection" {
					series = strings.TrimSpace(node.text())
				}
			}
			if series == "" {
				series = strings.TrimSpace(textField(meta, "title"))
			}
		}
		ids = extractCatalogIDs(string(doc.bytes()))
	}
	var chapters []chapter
	seen := map[int]bool{}
	collectLabel := func(label string) {
		match := chapterRE.FindStringSubmatch(strings.TrimSpace(label))
		if len(match) < 2 {
			return
		}
		if strings.Contains(match[1], ".") {
			return
		}
		chNum, err := strconv.Atoi(match[1])
		if err != nil || chNum < 0 || seen[chNum] {
			return
		}
		seen[chNum] = true
		chapters = append(chapters, chapter{Chapter: chNum, Page: len(chapters) + 1})
	}
	var walkNCX func(node *xmlElement)
	walkNCX = func(node *xmlElement) {
		if node == nil {
			return
		}
		if node.Name.Local == "navPoint" {
			if label := first(node.children("navLabel")); label != nil {
				collectLabel(textField(label, "text"))
			}
		}
		for _, part := range node.Parts {
			if part.Element != nil {
				walkNCX(part.Element)
			}
		}
	}
	var walkNavXHTML func(node *xmlElement)
	walkNavXHTML = func(node *xmlElement) {
		if node == nil {
			return
		}
		if node.Name.Local == "a" {
			collectLabel(node.text())
		}
		for _, part := range node.Parts {
			if part.Element != nil {
				walkNavXHTML(part.Element)
			}
		}
	}
	for _, file := range archive.File {
		lower := strings.ToLower(file.Name)
		if !strings.HasSuffix(lower, ".ncx") {
			continue
		}
		raw, err := zipRead(archive, file.Name)
		if err != nil {
			continue
		}
		if ncxDoc, err := parseXML(raw); err == nil {
			walkNCX(ncxDoc.root())
		}
	}
	if len(chapters) == 0 {
		for _, file := range archive.File {
			lower := strings.ToLower(file.Name)
			if !strings.HasSuffix(lower, ".xhtml") && !strings.HasSuffix(lower, ".html") {
				continue
			}
			if !strings.Contains(lower, "nav") && !strings.Contains(lower, "toc") {
				continue
			}
			raw, err := zipRead(archive, file.Name)
			if err != nil {
				continue
			}
			if navDoc, err := parseXML(raw); err == nil {
				walkNavXHTML(navDoc.root())
			}
		}
	}
	sort.Slice(chapters, func(i, j int) bool { return chapters[i].Chapter < chapters[j].Chapter })
	return series, ids, chapters
}

func inspectBook(book string) (map[string]any, error) {
	archive, err := zip.OpenReader(book)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	result := map[string]any{"file": book}
	if strings.EqualFold(filepath.Ext(book), ".cbz") {
		count, chapters, bookmarks := imageChapters(archive)
		result["page_count"], result["detected_chapters"] = count, chapters
		result["detected_bookmarks"] = bookmarks
		for _, file := range archive.File {
			if strings.EqualFold(file.Name, "ComicInfo.xml") {
				data, err := zipRead(archive, file.Name)
				if err != nil {
					return nil, err
				}
				result["comicinfo_xml"] = string(data)
				break
			}
		}
	} else {
		name, doc, err := epubPackage(archive)
		if err != nil {
			return nil, err
		}
		result["opf_path"] = name
		result["opf_xml"] = string(doc.bytes())
		series, ids, chapters := epubInspectInfo(archive, doc)
		if series != "" {
			result["series"] = series
		}
		if len(ids) > 0 {
			result["identifiers"] = ids
		}
		result["detected_chapters"] = chapters
	}
	if content, err := os.ReadFile(sidecarPath(book)); err == nil {
		var value any
		if err := json.Unmarshal(bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf}), &value); err != nil {
			return nil, err
		}
		result["sidecar"] = value
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return result, nil
}
