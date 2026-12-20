package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func nativeLua(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("KODANGO_LUA"); path != "" {
		resolved, err := exec.LookPath(path)
		if err != nil {
			t.Fatalf("KODANGO_LUA is not executable: %v", err)
		}
		return resolved
	}
	for _, name := range []string{"luajit", "lua5.1", "lua5.4", "lua"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	if os.Getenv("KODANGO_REQUIRE_LUA") == "1" {
		t.Fatal("native Lua interpreter is required; set KODANGO_LUA")
	}
	t.Skip("native Lua not found; set KODANGO_LUA to run plugin interoperability tests")
	return ""
}

func TestPluginInterop(t *testing.T) {
	interpreter := nativeLua(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"cbz", "epub", "cbz-fractional"} {
		t.Run(variant, func(t *testing.T) {
			command := variant
			if variant == "cbz-fractional" {
				command = "cbz"
			}
			dir := t.TempDir()
			book := filepath.Join(dir, "Book."+command)
			files, member, parser := cbzFiles(), "ComicInfo.xml", "parse_comicinfo_xml"
			if command == "epub" {
				files, member, parser = epubFiles("3.0"), "OPS/book.opf", "parse_opf_xml"
			}
			if variant == "cbz-fractional" {
				files["Chapter 1.5/1.jpg"] = "bonus one"
				files["Chapter 1.6/1.jpg"] = "bonus two"
			}
			fixture(t, book, files)
			invoke(t, command, book, "--series", "Complete title 日本語", "--media-type", "novel", "--volume", "6", "--mal-id", "129988", "--anilist-id", "133484")
			xmlPath := filepath.Join(dir, "metadata.xml")
			if err := os.WriteFile(xmlPath, readMember(t, filepath.Join(dir, "Book.dango."+command), member), 0644); err != nil {
				t.Fatal(err)
			}
			script := exec.Command(interpreter, filepath.Join(root, "tests/plugin/test_cli_metadata.lua"), filepath.Join(root, "plugin/dango.koplugin/dango_metadata.lua"), xmlPath, parser)
			if variant == "cbz-fractional" {
				script.Args = append(script.Args, "fractional")
			}
			if output, err := script.CombinedOutput(); err != nil {
				t.Fatalf("native Lua rejected CLI %s metadata: %v\n%s", command, err, output)
			}
		})
	}
}
