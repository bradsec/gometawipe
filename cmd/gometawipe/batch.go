package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bradsec/gometawipe"
)

type inputFile struct {
	path, dest string
	root       string // output folder that mirrors an input folder, if any
	err        error
}

// makeDir creates the folder for a copy. Folders under root mirror the source
// folders, so they also take their permissions.
func makeDir(dest, src, root string) error {
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	if root == "" {
		return os.MkdirAll(dest, 0777)
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dest == root {
		err = os.MkdirAll(filepath.Dir(dest), 0777)
	} else {
		err = makeDir(filepath.Dir(dest), filepath.Dir(src), root)
	}
	if err != nil {
		return err
	}
	return os.Mkdir(dest, info.Mode().Perm()|0700)
}

// cleanName returns the default path of a clean copy: photo.jpg becomes photo_clean.jpg.
func cleanName(path string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + "_clean" + ext
}

// destDir returns the folder that receives the clean copies of dir.
func (o options) destDir(dir string, several bool) (string, error) {
	if o.check || o.overwrite || o.out != "" && !several {
		return o.out, nil
	}
	// Paths such as . and .. have no usable name of their own.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if filepath.Dir(abs) == abs {
		return "", fmt.Errorf("choose an output folder for %s with -out", dir)
	}
	if o.out != "" {
		return filepath.Join(o.out, filepath.Base(abs)), nil
	}
	if dir = filepath.Clean(dir); filepath.Base(dir) != filepath.Base(abs) {
		dir = abs
	}
	return dir + "_clean", nil
}

func (o options) destFile(path string) string {
	switch {
	case o.check || o.overwrite:
		return path
	case o.outFile:
		return o.out
	case o.out != "":
		return filepath.Join(o.out, filepath.Base(path))
	}
	return cleanName(path)
}

func supports(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".jpe", ".png", ".webp", ".gif", ".svg", ".heic", ".heif", ".avif", ".jxl",
		".mov", ".mp4", ".m4v", ".webm", ".mkv",
		".mp3", ".m4a", ".m4b", ".aac", ".flac", ".wav", ".aif", ".aiff", ".aifc", ".ogg", ".oga", ".opus":
		return true
	}
	return false
}

// Snapshot inputs before creating outputs so a nested output directory is never scanned.
func (o options) inputs(paths []string) ([]inputFile, []string, error) {
	var files []inputFile
	var skipped []string
	var outInfo os.FileInfo
	if o.out != "" {
		outInfo, _ = os.Stat(o.out) // nil when the folder is new
	}
	for _, path := range paths {
		if path == "-" {
			if len(paths) != 1 || !o.check {
				return nil, nil, errors.New(stdinProblem)
			}
			return []inputFile{{path: "-"}}, nil, nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			files = append(files, inputFile{path: path, err: err})
			continue
		}
		if info.Mode().IsRegular() {
			files = append(files, inputFile{path: path, dest: o.destFile(path)})
			continue
		}
		if !info.IsDir() {
			files = append(files, inputFile{path: path, err: errors.New("not a regular file or folder")})
			continue
		}
		// WalkDir resolves ".." by name, which is another folder when it follows a link.
		if named, err := os.Stat(filepath.Clean(path)); err != nil || !os.SameFile(info, named) {
			real, err := filepath.EvalSymlinks(path)
			if err != nil {
				files = append(files, inputFile{path: path, err: err})
				continue
			}
			path = real
		}
		dir, err := o.destDir(path, len(paths) > 1)
		if err != nil {
			return nil, nil, err
		}
		err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				files = append(files, inputFile{path: p, err: err})
				return nil
			}
			if d.IsDir() {
				// An output folder inside the input holds earlier results.
				if info, err := d.Info(); p != path && outInfo != nil && err == nil && os.SameFile(info, outInfo) {
					skipped = append(skipped, p)
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !supports(p) {
				skipped = append(skipped, p)
				return nil
			}
			name, err := filepath.Rel(path, p)
			if err != nil {
				return err
			}
			if !filepath.IsLocal(name) {
				return fmt.Errorf("invalid relative path %s", name)
			}
			dest := p
			if !o.check && !o.overwrite {
				dest = filepath.Join(dir, name)
			}
			files = append(files, inputFile{path: p, dest: dest, root: filepath.Clean(dir)})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	if len(files) == 0 {
		return nil, skipped, errors.New("no supported files found")
	}
	return files, skipped, nil
}

func (o options) inspect(paths []string) error {
	files, skipped, err := o.inputs(paths)
	reportSkipped(os.Stderr, skipped)
	if err != nil {
		return err
	}
	failures := 0
	for _, f := range files {
		err := f.err
		var r gometawipe.Report
		if err == nil {
			r, err = inspectFile(f.path)
		}
		if err != nil {
			failures++
			fmt.Fprintf(os.Stderr, "gometawipe: %q: %v\n", f.path, safe(err.Error()))
			continue
		}
		var text strings.Builder
		fmt.Fprintf(&text, "\n%q\n", f.path)
		for _, row := range findings(r, nil) {
			fmt.Fprintf(&text, "  %-22s %s\n", row.label, row.value)
		}
		if _, err := fmt.Print(text.String()); err != nil {
			return err
		}
	}
	if failures != 0 {
		return fmt.Errorf("%d of %d files failed", failures, len(files))
	}
	return nil
}

const skipReason = "unsupported type, link or output folder"

// Skipped files are not failures, but a private photo left out of a batch must be visible.
func reportSkipped(w io.Writer, paths []string) {
	for _, p := range paths {
		fmt.Fprintf(w, "gometawipe: skipped ("+skipReason+"): %q\n", p)
	}
	if len(paths) != 0 {
		fmt.Fprintf(w, "gometawipe: files skipped: %d\n", len(paths))
	}
}
