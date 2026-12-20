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
