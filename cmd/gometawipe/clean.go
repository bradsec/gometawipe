package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bradsec/gometawipe"
)

// errReported marks failures that the status output already explains.
var errReported = errors.New("some files failed")

// resolve decides whether the last path or -out names an output file or a folder.
func (o options) resolve(paths []string) (options, []string) {
	if o.overwrite {
		return o, paths
	}
	positional := false
	if o.out == "" && len(paths) == 2 {
		// A second path that does not exist yet can only be an output.
		_, inErr := os.Lstat(paths[0])
		_, outErr := os.Lstat(paths[1])
		if inErr == nil && errors.Is(outErr, fs.ErrNotExist) {
			o.out, paths, positional = paths[1], paths[:1], true
		}
	}
	if o.out == "" || len(paths) != 1 || os.IsPathSeparator(o.out[len(o.out)-1]) {
		return o, paths
	}
	in, err := os.Stat(paths[0])
	if err != nil || in.IsDir() {
		return o, paths
	}
	out, err := os.Stat(o.out)
	o.outFile = (positional || supports(o.out)) && (err != nil || !out.IsDir())
	return o, paths
}

func (o options) clean(paths []string, u *ui) error {
	if !o.overwrite && o.out == "" && len(paths) <= 2 && slices.Contains(paths, "-") {
		output := "-"
		if len(paths) == 2 {
			output = paths[1]
		}
		return o.run(paths[0], output)
	}
	o, paths = o.resolve(paths)
	files, skipped, err := o.inputs(paths)
	for _, p := range skipped {
		u.line("skipped", safe(p)+"  ("+skipReason+")")
	}
	if err != nil {
		return err
	}
	u.total = len(files)
	u.draw()
	counts := map[string]int{"skipped": len(skipped)}
	var total int64
	embedded, recolored, dimmed, kept, trimmed, exists := 0, 0, 0, 0, 0, false
	var videos, images bool
	for _, f := range files {
		r, err := o.cleanFile(f)
		status, detail := r.status, r.detail
		if err != nil {
			status, detail = "failed", safe(err.Error())
			switch {
			case errors.Is(err, fs.ErrExist):
				exists = true
				detail = safe(f.dest) + " already exists"
			case errors.Is(f.err, fs.ErrNotExist):
				detail = "no such file or folder"
			}
		}
		counts[status]++
		total += r.removed
		if err == nil {
			if r.video {
				videos = true
			} else {
				images = true
			}
		}
		if r.trimmed {
			trimmed++
		}
		text := safe(f.path)
		if err == nil && status == "cleaned" && !o.overwrite {
			text += " -> " + safe(f.dest)
		}
		if detail != "" {
			text += "  (" + detail + ")"
		}
		u.file(status, text)
		if r.embedded {
			embedded++
			u.line("warning", safe(f.path)+"  ("+embeddedWarning+")")
			u.draw()
		}
		for _, warning := range r.color.warnings() {
			u.line("warning", safe(f.path)+"  ("+warning+")")
			u.draw()
		}
		if r.color.lostProfile {
			recolored++
		}
		if r.color.lostGainMap {
			dimmed++
		}
		if r.color.keptGainMap {
			kept++
		}
	}
	u.clear()

	var parts []string
	for _, status := range []string{"cleaned", "already clean", "failed", "skipped"} {
		if n := counts[status]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, status))
		}
	}
	summary := "Removed " + size(total)
	switch {
	case videos && images:
		summary = size(total) + " removed or wiped"
	case videos:
		summary = size(total) + " wiped"
	}
	fmt.Fprintf(u.w, "\nDone: %s. %s.\n", strings.Join(parts, ", "), summary)
	noteTrimmed(u.w, trimmed)
	if embedded > 0 {
		fmt.Fprintf(u.w, "Warning: %d SVG with embedded images that may still hold metadata.\n", embedded)
	}
	if recolored > 0 {
		fmt.Fprintf(u.w, "Warning: %d with a colour profile removed. Convert originals to sRGB before cleaning to keep their colours.\n", recolored)
	}
	if dimmed > 0 {
		fmt.Fprintf(u.w, "Warning: %d with an HDR gain map removed. The copies may look less bright on HDR screens.\n", dimmed)
	}
	if kept > 0 {
		fmt.Fprintf(u.w, "Note: %d with an HDR gain map kept. %s\n", kept, gainMapNote)
	}
	if exists {
		fmt.Fprintln(u.w, "Existing copies are never replaced. Delete them first or choose another folder with -out.")
	}
	if counts["failed"] > 0 {
		return errReported
	}
	return nil
}

type outcome struct {
	status, detail string
	removed        int64
	video, trimmed bool
	embedded       bool // an SVG holds images that were not cleaned
	color          colorChange
}

func (o options) cleanFile(f inputFile) (outcome, error) {
	if f.err != nil {
		return outcome{}, f.err
	}
	s, err := openSource(f.path)
	if err != nil {
		return outcome{}, err
	}
	defer s.close()
	stem := strings.TrimSuffix(f.path, filepath.Ext(f.path))
	copyName := o.out == "" && f.dest == cleanName(f.path) && strings.HasSuffix(stem, "_clean")
	r := outcome{status: "cleaned", detail: "nothing to remove", video: s.video != nil && !s.audio, trimmed: s.report.HiddenVideo}
	var write func(*os.File) error
	var same bool
	if s.video != nil {
		profile := s.report.ColorProfile
		r.color.lostProfile = profile != "" && profile != "sRGB"
		write = func(dst *os.File) error { return s.stream(dst, &r) }
		if o.overwrite || copyName || s.audio {
			same = s.verify() == nil
		}
	} else {
		result, err := gometawipe.Clean(s.data)
		if err != nil {
			return outcome{}, err
		}
		same = bytes.Equal(s.data, result)
		r.embedded, r.color = hasEmbeddedImages(result), compareColor(s.data, result)
		if !same {
			r.removed = int64(max(0, len(s.data)-len(result)))
			r.detail = size(r.removed) + " removed"
			if r.removed == 0 { // HEIC and AVIF
				r.detail = "metadata cleared in place"
			}
		}
		write = imageWriter(result)
	}
	switch {
	case same && o.overwrite:
		r.status, r.detail = "already clean", ""
		return r, nil
	case same && copyName:
		// Repeating "gometawipe *.jpg" also matches the copies from the last run.
		r.status, r.detail = "skipped", "already a clean copy"
		return r, nil
	case o.overwrite:
		err = replaceFile(f.path, write)
	default:
		err = writeCopy(f, write)
	}
	if err != nil {
		return outcome{}, err
	}
	if r.video {
		r.detail = size(r.removed) + " wiped"
	} else if s.audio && !same {
		r.detail = size(r.removed) + " removed"
	}
	return r, nil
}

func writeCopy(f inputFile, write func(*os.File) error) error {
	perm, err := outputPerm(f.path)
	if err != nil {
		return err
	}
	if f.path != "-" {
		if err := makeDir(filepath.Dir(f.dest), filepath.Dir(f.path), f.root); err != nil {
			return err
		}
	}
	return writeOutput(f.dest, write, perm)
}
