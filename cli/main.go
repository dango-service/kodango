package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var version = "0.1.1"

type chapter struct {
	Chapter int `json:"chapter"`
	Page    int `json:"page"`
}
type bookmark struct {
	Label string `json:"label"`
	Page  int    `json:"page"`
}
type metadata struct {
	Title       string         `json:"title"`
	MediaType   string         `json:"media_type"`
	Volume      int            `json:"volume,omitempty"`
	Identifiers map[string]int `json:"identifiers,omitempty"`
	Chapters    []chapter      `json:"chapters,omitempty"`
	Bookmarks   []bookmark     `json:"bookmarks,omitempty"`
}
type options struct {
	Book, Dir, Series, Title, MediaType, Output, ChaptersFile          string
	Volume, MAL, AniList                                               int
	InPlace, Force, DryRun, RebuildChapters                            bool
	AutoVolume, FromSidecar, ExportSidecar                             bool
}

func printJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
func help(out io.Writer) {
	fmt.Fprintf(out, "Kodango CLI %s\nPrepare reading metadata offline. No runtime or server connection required.\n\n", version)
	fmt.Fprintln(out, "kodango cbz BOOK.cbz --series TITLE [options]\nkodango cbz --dir FOLDER --series TITLE --in-place [options]\nkodango cbz BOOK.cbz --rebuild-chapters [options]\nkodango epub BOOK.epub --series TITLE [options]\nkodango epub --dir FOLDER --series TITLE --in-place [options]\nkodango sidecar BOOK.epub --series TITLE [options]\nkodango inspect BOOK | kodango inspect --dir FOLDER\n\nOptions: --dir PATH, --media-type, --volume, --auto-volume, --mal-id, --anilist-id, --from-sidecar, --export-sidecar, --dry-run, --force\nCBZ/EPUB: --output PATH or --in-place (creates .bak)\nCBZ: --rebuild-chapters (detect folders again; retains existing series when --series is omitted)\nCBZ/sidecar: --chapters-json PATH (1-based pages)\nEPUB: --title TITLE (individual volume title, optional)")
}
func run(args []string, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		help(out)
		return nil
	}
	if args[0] == "--version" {
		fmt.Fprintf(out, "Kodango CLI %s\n", version)
		return nil
	}
	command := args[0]
	if command != "cbz" && command != "epub" && command != "sidecar" && command != "inspect" {
		return fmt.Errorf("unknown command %q", command)
	}
	opts := options{}
	args = args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		opts.Book = args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&opts.Dir, "dir", "", "Process all matching books in a directory")
	if command != "inspect" {
		flags.StringVar(&opts.Series, "series", "", "Series title")
		flags.StringVar(&opts.MediaType, "media-type", "", "manga, manhwa, manhua, novel or oneshot")
		flags.IntVar(&opts.Volume, "volume", 0, "Volume (positive integer)")
		flags.BoolVar(&opts.AutoVolume, "auto-volume", false, "Detect volume number from filename when --volume is omitted")
		flags.IntVar(&opts.MAL, "mal-id", 0, "MAL reading catalog ID")
		flags.IntVar(&opts.AniList, "anilist-id", 0, "AniList reading catalog ID")
		flags.BoolVar(&opts.FromSidecar, "from-sidecar", false, "Fill omitted metadata fields from adjacent .json sidecar")
		flags.BoolVar(&opts.DryRun, "dry-run", false, "Preview without writing")
		flags.BoolVar(&opts.Force, "force", false, "Replace an output or sidecar")
		if command == "epub" {
			flags.StringVar(&opts.Title, "title", "", "Individual volume title")
		} else {
			flags.StringVar(&opts.ChaptersFile, "chapters-json", "", "JSON chapter map")
		}
		if command != "sidecar" {
			flags.StringVar(&opts.Output, "output", "", "Output path")
			flags.BoolVar(&opts.InPlace, "in-place", false, "Update original with exclusive .bak backup")
			flags.BoolVar(&opts.ExportSidecar, "export-sidecar", false, "Also write adjacent .json sidecar after saving")
		}
		if command == "cbz" {
			flags.BoolVar(&opts.RebuildChapters, "rebuild-chapters", false, "Rebuild chapter bookmarks from chapter or numeric folders")
		}
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if opts.Dir != "" {
		if opts.Book != "" || flags.NArg() != 0 {
			return fmt.Errorf("--dir cannot be combined with a book path")
		}
		if command == "inspect" {
			return inspectDirectory(opts.Dir, out)
		}
		return runBatch(command, opts, out)
	}
	if opts.Book == "" && flags.NArg() == 1 {
		opts.Book = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return fmt.Errorf("expected one book path")
	}
	info, err := os.Stat(opts.Book)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("book must be a regular file")
	}
	ext := strings.ToLower(filepath.Ext(opts.Book))
	if ext != ".cbz" && ext != ".epub" {
		return fmt.Errorf("book must be a CBZ or EPUB")
	}
	if command == "inspect" {
		value, err := inspectBook(opts.Book)
		if err != nil {
			return err
		}
		return printJSON(out, value)
	}
	opts.Series = strings.TrimSpace(opts.Series)
	if opts.RebuildChapters && opts.ChaptersFile != "" {
		return fmt.Errorf("--rebuild-chapters and --chapters-json cannot be combined")
	}
	if opts.Series == "" && !opts.RebuildChapters && !opts.FromSidecar {
		return fmt.Errorf("--series cannot be empty")
	}
	if opts.MediaType != "" && !readingType(opts.MediaType) {
		return fmt.Errorf("unsupported media type %q", opts.MediaType)
	}
	if opts.Volume < 0 || opts.MAL < 0 || opts.AniList < 0 {
		return fmt.Errorf("volume and IDs must be positive integers")
	}
	// An omitted ID is 0; an explicitly supplied zero is rejected.
	var invalid string
	flags.Visit(func(f *flag.Flag) {
		if (f.Name == "volume" || f.Name == "mal-id" || f.Name == "anilist-id") && f.Value.String() == "0" {
			invalid = f.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("--%s must be positive", invalid)
	}
	data := metadata{Title: opts.Series, MediaType: opts.MediaType, Volume: opts.Volume, Identifiers: map[string]int{}}
	if opts.MAL > 0 {
		data.Identifiers["mal_id"] = opts.MAL
	}
	if opts.AniList > 0 {
		data.Identifiers["anilist_id"] = opts.AniList
	}
	if opts.FromSidecar {
		if sc, ok, err := loadSidecarMetadata(sidecarPath(opts.Book)); err != nil {
			return err
		} else if ok {
			data = mergeSidecarDefaults(data, sc)
			if opts.Series == "" {
				opts.Series = data.Title
			}
			if opts.MediaType == "" {
				opts.MediaType = data.MediaType
			}
			if opts.Volume == 0 {
				opts.Volume = data.Volume
			}
		}
	}
	if opts.AutoVolume && data.Volume == 0 {
		if detected := detectVolumeFromFilename(opts.Book); detected > 0 {
			data.Volume = detected
			opts.Volume = detected
		}
	}
	if opts.Series == "" && !opts.RebuildChapters {
		return fmt.Errorf("--series cannot be empty")
	}
	if opts.ChaptersFile != "" {
		data.Chapters, err = readChapters(opts.ChaptersFile)
		if err != nil {
			return err
		}
	}
	if command == "sidecar" {
		return writeSidecar(opts, data, out)
	}
	if "."+command != ext {
		return fmt.Errorf("%s command requires a %s file", command, strings.ToUpper(command))
	}
	destination, err := destinationFor(opts.Book, opts.Output, opts.InPlace)
	if err != nil {
		return err
	}
	var changes map[string][]byte
	if command == "cbz" {
		changes, data, err = prepareCBZ(opts, data)
	} else {
		changes, data, err = prepareEPUB(opts, data)
	}
	if err != nil {
		return err
	}
	if err := printJSON(out, map[string]any{"input": opts.Book, "output": destination, "metadata": data}); err != nil {
		return err
	}
	if opts.DryRun {
		return nil
	}
	if err := rewriteArchive(opts.Book, destination, changes, command == "epub", opts.InPlace, opts.Force); err != nil {
		return err
	}
	if opts.ExportSidecar {
		scOpts := opts
		scOpts.Book = destination
		scOpts.Force = true
		if err := writeSidecar(scOpts, data, io.Discard); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "Saved:", destination)
	return nil
}
func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "kodango:", err)
		os.Exit(1)
	}
}
