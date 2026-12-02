// Build independent plugin and native Windows/Linux CLI archives.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func zipAsset(path string, files map[string][]byte, executable string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetModTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
		header.SetMode(0644)
		if name == executable {
			header.SetMode(0755)
		}
		stream, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := stream.Write(files[name]); err != nil {
			return err
		}
	}
	return archive.Close()
}
func mustRead(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return data
}
func packageRelease() error {
	tag := flag.String("tag", "", "Require a tag matching VERSION")
	destination := flag.String("output", "dist", "Output directory")
	flag.Parse()
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(mustRead(filepath.Join(root, "VERSION"))))
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[a-zA-Z0-9.-]+)?$`).MatchString(version) {
		return fmt.Errorf("invalid VERSION")
	}
	if *tag != "" && *tag != "v"+version {
		return fmt.Errorf("tag must match VERSION: v%s", version)
	}
	pattern := regexp.MustCompile(`version\s*=\s*"` + regexp.QuoteMeta(version) + `"`)
	for _, path := range []string{"plugin/dango.koplugin/_meta.lua", "cli/main.go"} {
		if !pattern.Match(mustRead(filepath.Join(root, path))) {
			return fmt.Errorf("version mismatch: %s", path)
		}
	}
	output, err := filepath.Abs(*destination)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	pluginFiles := map[string][]byte{}
	entries, err := os.ReadDir(filepath.Join(root, "plugin/dango.koplugin"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && (strings.HasSuffix(entry.Name(), ".lua") || strings.HasSuffix(entry.Name(), ".md")) {
			pluginFiles["dango.koplugin/"+entry.Name()] = mustRead(filepath.Join(root, "plugin/dango.koplugin", entry.Name()))
		}
	}
	pluginFiles["dango.koplugin/LICENSE"] = mustRead(filepath.Join(root, "LICENSE"))
	plugin := filepath.Join(output, "kodango-plugin-v"+version+".zip")
	if err := zipAsset(plugin, pluginFiles, ""); err != nil {
		return err
	}
	assets := []string{plugin}
	for _, target := range []string{"windows", "linux"} {
		binaryName := "kodango"
		if target == "windows" {
			binaryName += ".exe"
		}
		binary := filepath.Join(output, ".kodango-"+target)
		if target == "windows" {
			binary += ".exe"
		}
		command := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", binary, ".")
		command.Dir = filepath.Join(root, "cli")
		command.Env = append(os.Environ(), "GOOS="+target, "GOARCH=amd64", "CGO_ENABLED=0")
		command.Stdout = os.Stdout
		command.Stderr = os.Stderr
		if err := command.Run(); err != nil {
			return err
		}
		files := map[string][]byte{"kodango-cli/" + binaryName: mustRead(binary), "kodango-cli/README.md": mustRead(filepath.Join(root, "cli/README.md")), "kodango-cli/LICENSE": mustRead(filepath.Join(root, "LICENSE")), "kodango-cli/VERSION": []byte(version + "\n")}
		path := filepath.Join(output, "kodango-cli-"+target+"-amd64-v"+version+".zip")
		if err := zipAsset(path, files, "kodango-cli/"+binaryName); err != nil {
			return err
		}
		if err := os.Remove(binary); err != nil {
			return err
		}
		assets = append(assets, path)
	}
	var sums strings.Builder
	for _, asset := range assets {
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(mustRead(asset)), filepath.Base(asset))
		info, _ := os.Stat(asset)
		fmt.Printf("%s (%0.2f MiB)\n", asset, float64(info.Size())/(1<<20))
	}
	return os.WriteFile(filepath.Join(output, "SHA256SUMS.txt"), []byte(sums.String()), 0644)
}
func main() {
	if err := packageRelease(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
