package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var volumePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:vol(?:ume)?|tomo|tome)\.?\s*0*(\d{1,4})(?:$|[\s._\-\]\)])`),
	regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])v0*(\d{1,4})(?:$|[\s._\-\]\)])`),
}

func detectVolumeFromFilename(bookPath string) int {
	base := strings.TrimSuffix(filepath.Base(bookPath), filepath.Ext(bookPath))
	for _, re := range volumePatterns {
		if m := re.FindStringSubmatch(base); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func listBooksInDir(dir string, command string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("--dir path must be a directory: %s", dir)
	}
	var books []string
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		stem := strings.ToLower(strings.TrimSuffix(d.Name(), ext))
		if strings.HasSuffix(stem, ".dango") {
			return nil
		}
		if command == "cbz" && ext != ".cbz" {
			return nil
		}
		if command == "epub" && ext != ".epub" {
			return nil
		}
		if (command == "inspect" || command == "sidecar") && ext != ".cbz" && ext != ".epub" {
			return nil
		}
		books = append(books, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(books, func(i, j int) bool {
		return naturalLess(books[i], books[j])
	})
	return books, nil
}

func parseFlexibleID(v any) int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int(x)
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func loadSidecarMetadata(path string) (metadata, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return metadata{}, false, nil
		}
		return metadata{}, false, err
	}
	var payload struct {
		Title       string         `json:"title"`
		Series      string         `json:"series"`
		MediaType   string         `json:"media_type"`
		Volume      any            `json:"volume"`
		MALID       any            `json:"mal_id"`
		AniListID   any            `json:"anilist_id"`
		Identifiers map[string]any `json:"identifiers"`
		Chapters    []chapter      `json:"chapters"`
		Bookmarks   []bookmark     `json:"bookmarks"`
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return metadata{}, false, fmt.Errorf("invalid sidecar %s: %w", path, err)
	}
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		title = strings.TrimSpace(payload.Series)
	}
	mediaType := strings.TrimSpace(payload.MediaType)
	if mt, ok := normalizeReadingType(mediaType); ok {
		mediaType = mt
	}
	ids := map[string]int{}
	for _, key := range []string{"mal_id", "anilist_id"} {
		if rawVal, ok := payload.Identifiers[key]; ok {
			if n := parseFlexibleID(rawVal); n > 0 {
				ids[key] = n
			}
		}
	}
	if ids["mal_id"] <= 0 {
		if n := parseFlexibleID(payload.MALID); n > 0 {
			ids["mal_id"] = n
		}
	}
	if ids["anilist_id"] <= 0 {
		if n := parseFlexibleID(payload.AniListID); n > 0 {
			ids["anilist_id"] = n
		}
	}
	m := metadata{
		Title:       title,
		MediaType:   mediaType,
		Volume:      parseFlexibleID(payload.Volume),
		Identifiers: ids,
		Chapters:    payload.Chapters,
		Bookmarks:   payload.Bookmarks,
	}
	return m, true, nil
}

func mergeSidecarDefaults(base metadata, sc metadata) metadata {
	if base.Title == "" && strings.TrimSpace(sc.Title) != "" {
		base.Title = strings.TrimSpace(sc.Title)
	}
	if mt, ok := normalizeReadingType(sc.MediaType); base.MediaType == "" && ok {
		base.MediaType = mt
	}
	if base.Volume == 0 && sc.Volume > 0 {
		base.Volume = sc.Volume
	}
	if base.Identifiers == nil {
		base.Identifiers = map[string]int{}
	}
	for _, key := range []string{"mal_id", "anilist_id"} {
		if base.Identifiers[key] <= 0 && sc.Identifiers != nil && sc.Identifiers[key] > 0 {
			base.Identifiers[key] = sc.Identifiers[key]
		}
	}
	if len(base.Chapters) == 0 && len(sc.Chapters) > 0 {
		base.Chapters = append([]chapter(nil), sc.Chapters...)
	}
	return base
}

func inspectDirectory(dir string, out io.Writer) error {
	books, err := listBooksInDir(dir, "inspect")
	if err != nil {
		return err
	}
	type auditEntry struct {
		Path            string         `json:"path"`
		Format          string         `json:"format"`
		Series          string         `json:"series,omitempty"`
		Identifiers     map[string]int `json:"identifiers,omitempty"`
		ChapterCount    int            `json:"chapter_count"`
		MissingIDs      bool           `json:"missing_ids"`
		MissingChapters bool           `json:"missing_chapters"`
		Error           string         `json:"error,omitempty"`
	}
	entries := make([]auditEntry, 0, len(books))
	missingIDsCount := 0
	missingChaptersCount := 0
	for _, book := range books {
		info, err := inspectBook(book)
		if err != nil {
			entries = append(entries, auditEntry{
				Path:            book,
				Format:          strings.TrimPrefix(strings.ToLower(filepath.Ext(book)), "."),
				MissingIDs:      true,
				MissingChapters: true,
				Error:           err.Error(),
			})
			missingIDsCount++
			missingChaptersCount++
			continue
		}
		series := ""
		chCount := 0
		ids := map[string]int{}
		mergeIDs := func(found map[string]int) {
			for k, v := range found {
				if v > 0 && ids[k] <= 0 {
					ids[k] = v
				}
			}
		}
		if s, ok := info["series"].(string); ok && s != "" {
			series = s
		}
		if chs, ok := info["detected_chapters"].([]chapter); ok {
			chCount = len(chs)
		}
		if foundIDs, ok := info["identifiers"].(map[string]int); ok {
			mergeIDs(foundIDs)
		}
		mergeIDs(extractCatalogIDs(filepath.Base(book)))
		if rawXML, ok := info["comicinfo_xml"].(string); ok && rawXML != "" {
			mergeIDs(extractCatalogIDs(rawXML))
			if doc, docErr := parseXML([]byte(rawXML)); docErr == nil && series == "" {
				series = textField(doc.root(), "Series")
			}
		}
		if rawOPF, ok := info["opf_xml"].(string); ok && rawOPF != "" {
			mergeIDs(extractCatalogIDs(rawOPF))
		}
		if sc, ok := info["sidecar"].(map[string]any); ok {
			if series == "" {
				if t, ok := sc["title"].(string); ok && strings.TrimSpace(t) != "" {
					series = strings.TrimSpace(t)
				} else if s, ok := sc["series"].(string); ok && strings.TrimSpace(s) != "" {
					series = strings.TrimSpace(s)
				}
			}
			if rawIDs, ok := sc["identifiers"].(map[string]any); ok {
				for _, k := range []string{"mal_id", "anilist_id"} {
					if n := parseFlexibleID(rawIDs[k]); n > 0 {
						ids[k] = n
					}
				}
			}
			for _, k := range []string{"mal_id", "anilist_id"} {
				if ids[k] <= 0 {
					if n := parseFlexibleID(sc[k]); n > 0 {
						ids[k] = n
					}
				}
			}
			if chCount == 0 {
				if chs, ok := sc["chapters"].([]any); ok {
					chCount = len(chs)
				}
			}
		}
		missID := len(ids) == 0
		missCh := chCount == 0
		if missID {
			missingIDsCount++
		}
		if missCh {
			missingChaptersCount++
		}
		var outIDs map[string]int
		if len(ids) > 0 {
			outIDs = ids
		}
		entries = append(entries, auditEntry{
			Path:            book,
			Format:          strings.TrimPrefix(strings.ToLower(filepath.Ext(book)), "."),
			Series:          series,
			Identifiers:     outIDs,
			ChapterCount:    chCount,
			MissingIDs:      missID,
			MissingChapters: missCh,
		})
	}
	return printJSON(out, map[string]any{
		"directory":        dir,
		"total":            len(entries),
		"missing_ids":      missingIDsCount,
		"missing_chapters": missingChaptersCount,
		"books":            entries,
	})
}

func runBatch(command string, opts options, out io.Writer) error {
	if opts.Output != "" {
		return fmt.Errorf("--output cannot be used with --dir; use --in-place or sidecar")
	}
	if command != "sidecar" && !opts.InPlace && !opts.DryRun {
		return fmt.Errorf("--dir requires --in-place or --dry-run for %s", command)
	}
	books, err := listBooksInDir(opts.Dir, command)
	if err != nil {
		return err
	}
	results := make([]map[string]any, 0, len(books))
	for _, book := range books {
		itemOpts := opts
		itemOpts.Dir = ""
		itemOpts.Book = book
		itemOpts.ExportSidecar = opts.ExportSidecar
		itemArgs := []string{command, book}
		if itemOpts.Series != "" {
			itemArgs = append(itemArgs, "--series", itemOpts.Series)
		}
		if itemOpts.Title != "" && command == "epub" {
			itemArgs = append(itemArgs, "--title", itemOpts.Title)
		}
		if itemOpts.MediaType != "" {
			itemArgs = append(itemArgs, "--media-type", itemOpts.MediaType)
		}
		if itemOpts.Volume > 0 {
			itemArgs = append(itemArgs, "--volume", strconv.Itoa(itemOpts.Volume))
		}
		if itemOpts.AutoVolume {
			itemArgs = append(itemArgs, "--auto-volume")
		}
		if itemOpts.MAL > 0 {
			itemArgs = append(itemArgs, "--mal-id", strconv.Itoa(itemOpts.MAL))
		}
		if itemOpts.AniList > 0 {
			itemArgs = append(itemArgs, "--anilist-id", strconv.Itoa(itemOpts.AniList))
		}
		if itemOpts.FromSidecar {
			itemArgs = append(itemArgs, "--from-sidecar")
		}
		if itemOpts.ExportSidecar && command != "sidecar" {
			itemArgs = append(itemArgs, "--export-sidecar")
		}
		if itemOpts.RebuildChapters && command == "cbz" {
			itemArgs = append(itemArgs, "--rebuild-chapters")
		}
		if itemOpts.ChaptersFile != "" && command != "epub" {
			itemArgs = append(itemArgs, "--chapters-json", itemOpts.ChaptersFile)
		}
		if itemOpts.InPlace && command != "sidecar" {
			itemArgs = append(itemArgs, "--in-place")
		}
		if itemOpts.DryRun {
			itemArgs = append(itemArgs, "--dry-run")
		}
		if itemOpts.Force {
			itemArgs = append(itemArgs, "--force")
		}
		if err := run(itemArgs, io.Discard, io.Discard); err != nil {
			results = append(results, map[string]any{"book": book, "status": "error", "error": err.Error()})
			continue
		}
		results = append(results, map[string]any{"book": book, "status": "ok"})
	}
	return printJSON(out, map[string]any{
		"directory": opts.Dir,
		"processed": len(results),
		"results":   results,
	})
}
