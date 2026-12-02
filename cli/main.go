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

var version = "0.2.4"

type chapter struct {
	Chapter int `json:"chapter"`
	Page    int `json:"page"`
}
type metadata struct {
	Title       string         `json:"title"`
	MediaType   string         `json:"media_type"`
	Volume      int            `json:"volume,omitempty"`
	Identifiers map[string]int `json:"identifiers,omitempty"`
	Chapters    []chapter      `json:"chapters,omitempty"`
}
type options struct {
	Book, Series, Title, MediaType, Output, ChaptersFile string
	Volume, MAL, AniList                                 int
	InPlace, Force, DryRun                               bool
}

func printJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
func help(out io.Writer) {
	fmt.Fprintf(out, "Kodango CLI %s\nPrepare reading metadata offline. No runtime or server connection required.\n\n", version)
	fmt.Fprintln(out, "kodango cbz BOOK.cbz --series TITLE [options]\nkodango epub BOOK.epub --series TITLE [options]\nkodango sidecar BOOK.epub --series TITLE [options]\nkodango inspect BOOK\n\nOptions: --media-type, --volume, --mal-id, --anilist-id, --dry-run, --force\nCBZ/EPUB: --output PATH or --in-place (creates .bak)\nCBZ/sidecar: --chapters-json PATH (1-based pages)\nEPUB: --title TITLE (individual volume title, optional)")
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
	if command != "inspect" {
		flags.StringVar(&opts.Series, "series", "", "Series title")
		flags.StringVar(&opts.MediaType, "media-type", "", "manga, manhwa, manhua, novel or oneshot")
		flags.IntVar(&opts.Volume, "volume", 0, "Volume (positive integer)")
		flags.IntVar(&opts.MAL, "mal-id", 0, "MAL reading catalog ID")
		flags.IntVar(&opts.AniList, "anilist-id", 0, "AniList reading catalog ID")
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
		}
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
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
	if opts.Series == "" {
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
	fmt.Fprintln(out, "Saved:", destination)
	return nil
}
func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "kodango:", err)
		os.Exit(1)
	}
}
