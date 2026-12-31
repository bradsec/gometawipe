package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/bradsec/gometawipe"
)

const stdinProblem = "stdin (-) works only as a single input without -out or -overwrite"

type options struct {
	check, detect, version, overwrite bool
	out                               string
	outFile                           bool // out names a file, not a folder
}

const usage = `
Remove metadata from JPEG, PNG, WebP, GIF, SVG, HEIC, AVIF and JPEG XL images,
MOV, MP4, WebM and MKV videos, and MP3, M4A, AAC, FLAC, WAV, AIFF and Ogg sound.

Usage:
  gometawipe [flags] FILE or FOLDER...

Examples:
  gometawipe photo.jpg               save a clean copy as photo_clean.jpg
  gometawipe photos/                 save clean copies in photos_clean/
  gometawipe *.jpg                   save a clean copy next to each file
  gometawipe photo.jpg new.jpg       choose the name of the copy
  gometawipe photos/ -out cleaned    choose the folder for the copies
  gometawipe photos/ -overwrite      replace the originals (cannot be undone)
  gometawipe -check photo.jpg        show the metadata, change nothing

Flags:
  -out PATH     save copies in this folder, or as this file for one input
  -overwrite    replace the original files instead of making copies
  -check        show what metadata files or folders contain
  -detect       show the metadata of one file as JSON
  -version      print the version
  -help         show this help

Folders include their subfolders. Originals change only with -overwrite, and
no other existing file is ever replaced. Use - for stdin or stdout.

The picture and sound never change, so watermarks in them stay.
`

func newFlags(o *options) *flag.FlagSet {
	flags := flag.NewFlagSet("gometawipe", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // main reports parse errors and usage holds the help text
	flags.BoolVar(&o.version, "version", false, "")
	flags.BoolVar(&o.check, "check", false, "")
	flags.StringVar(&o.out, "out", "", "")
	flags.BoolVar(&o.overwrite, "overwrite", false, "")
	flags.BoolVar(&o.detect, "detect", false, "")
	return flags
}

func parseArgs(args []string) (options, []string, error) {
	var o options
	if len(args) == 0 {
		return o, nil, flag.ErrHelp
	}
	// The flag package stops at the first path, so resume after each one.
	var paths []string
	flags := newFlags(&o)
	for rest := args; len(rest) > 0; {
		if err := flags.Parse(rest); err != nil {
			return o, nil, err
		}
		left := flags.Args()
		if used := len(rest) - len(left); used > 0 && rest[used-1] == "--" {
			paths = append(paths, left...)
			break
		}
		if len(left) == 0 {
			break
		}
		paths = append(paths, left[0])
		rest = left[1:]
	}
	if runtime.GOOS == "windows" {
		paths = expand(paths)
	}
	modes := 0
	for _, set := range []bool{o.check, o.detect, o.overwrite, o.out != ""} {
		if set {
			modes++
		}
	}
	var problem string
	switch {
	case o.version && len(args) > 1:
		problem = "-version takes no other arguments"
	case o.version:
	case modes > 1:
		problem = "-check, -detect, -out and -overwrite cannot be combined"
	case o.out == "-":
		problem = "-out needs a folder or file, not standard output"
	case len(paths) == 0:
		problem = "no input files given"
	case o.detect && len(paths) != 1:
		problem = "-detect needs exactly one input"
	case slices.Contains(paths, "-") && (o.overwrite || o.out != "" || o.check && len(paths) > 1 || len(paths) > 2):
		problem = stdinProblem
	}
	if problem != "" {
		return o, nil, errors.New(problem)
	}
	return o, paths, nil
}

// expand replaces wildcards with the matching paths, as Unix shells do before a
// command starts. Windows file names cannot contain * or ?, but can contain [.
func expand(paths []string) []string {
	var out []string
	for _, p := range paths {
		var found []string
		if strings.ContainsAny(p, "*?") {
			found, _ = filepath.Glob(strings.ReplaceAll(p, "[", "[[]"))
		}
		if len(found) == 0 {
			found = []string{p}
		}
		out = append(out, found...)
	}
	return out
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func printHelp() {
	fmt.Fprintln(os.Stderr, banner(isTerminal(os.Stderr) && enableColor()))
	fmt.Fprint(os.Stderr, usage[1:])
}

func main() {
	o, inputs, err := parseArgs(os.Args[1:])
	switch {
	case errors.Is(err, flag.ErrHelp):
		printHelp()
		if len(os.Args) == 1 {
			os.Exit(2)
		}
		return
	case err != nil:
		fmt.Fprintf(os.Stderr, "gometawipe: %s\nRun gometawipe --help for usage.\n", safe(err.Error()))
		os.Exit(2)
	case o.version:
		fmt.Println("gometawipe", buildVersion())
		return
	case o.check:
		err = o.inspect(inputs)
	case o.detect:
		err = o.run(inputs[0], "")
	default:
		err = o.clean(inputs, newUI(os.Stderr))
	}
	if err != nil {
		if !errors.Is(err, errReported) {
			fmt.Fprintln(os.Stderr, "gometawipe:", safe(err.Error()))
		}
		os.Exit(1)
	}
}

func (o options) run(input, output string) error {
	if o.detect {
		report, err := inspectFile(input)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	o.out = output
	r, err := o.cleanFile(inputFile{path: input, dest: output})
	if err != nil {
		return err
	}
	if r.trimmed {
		noteTrimmed(os.Stderr, 1)
	}
	if r.embedded {
		fmt.Fprintln(os.Stderr, "gometawipe: warning:", embeddedWarning)
	}
	change := r.color
	for _, warning := range change.warnings() {
		fmt.Fprintln(os.Stderr, "gometawipe: warning:", warning)
	}
	if change.keptGainMap {
		fmt.Fprintln(os.Stderr, "gometawipe: note: HDR gain map kept.", gainMapNote)
	}
	return nil
}

const embeddedWarning = "contains embedded images that could not be cleaned"

const gainMapNote = "It is a small greyscale copy of the picture. If the picture was edited, it may still show what the edit hid."

// colorChange lists what cleaning dropped that affects how the picture looks,
// and whether it kept a gain map.
type colorChange struct {
	lostProfile bool // other than sRGB, which viewers assume by default
	lostGainMap bool
	keptGainMap bool
}

func (c colorChange) warnings() []string {
	var list []string
	if c.lostProfile {
		list = append(list, "colour profile removed, colours may look different")
	}
	if c.lostGainMap {
		list = append(list, "HDR gain map removed, the picture may look less bright")
	}
	return list
}

func compareColor(data, clean []byte) colorChange {
	after, err := gometawipe.Detect(clean)
	kept := err == nil && after.GainMap
	before, beforeErr := gometawipe.Detect(data)
	if beforeErr != nil {
		// Clean accepts some metadata that is too large to inspect. Warn when unsure.
		return colorChange{lostProfile: true, keptGainMap: kept}
	}
	return colorChange{
		lostProfile: before.ColorProfile != "" && before.ColorProfile != "sRGB" && (err != nil || after.ColorProfile != before.ColorProfile),
		lostGainMap: before.GainMap && !kept,
		keptGainMap: kept,
	}
}

// hasEmbeddedImages inspects a cleaned image, where little else competes for report space.
func hasEmbeddedImages(clean []byte) bool {
	if !bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(clean, []byte("\ufeff"))), []byte("<")) {
		return false // only SVG embeds other images
	}
	report, err := gometawipe.Detect(clean)
	return err == nil && slices.ContainsFunc(report.Details, func(f gometawipe.Field) bool {
		return f.Name == "SVG embedded images"
	})
}

// outputPerm keeps a copy no more accessible than its source. The umask still applies.
func outputPerm(input string) (os.FileMode, error) {
	if input == "-" {
		return 0666, nil
	}
	info, err := os.Stat(input)
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm() & 0666, nil
}

func readInput(src io.Reader) ([]byte, error) {
	const limit = 128 << 20
	data, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("input exceeds 128 MiB")
	}
	return data, nil
}

func imageWriter(result []byte) func(*os.File) error {
	return func(f *os.File) error {
		if err := gometawipe.VerifyClean(result); err != nil {
			return fmt.Errorf("output verification: %w", err)
		}
		_, err := f.Write(result)
		return err
	}
}

func writeOutput(output string, write func(*os.File) error, perm os.FileMode) error {
	if output == "-" {
		return write(os.Stdout)
	}
	// Exclusive creation never replaces an existing path, even in a race.
	f, err := os.OpenFile(output, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	err = write(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(output))
	}
	return nil
}

// replaceFile swaps in the result with a rename, so an interruption leaves the original intact.
func replaceFile(path string, write func(*os.File) error) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".gometawipe-*")
	if err != nil {
		return err
	}
	err = write(f)
	if err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return nil
}
