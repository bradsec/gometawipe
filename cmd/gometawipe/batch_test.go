package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var quiet = &ui{w: io.Discard}

func TestBatch(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "originals")
	nested := filepath.Join(src, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("<svg><!--secret--><text>example</text></svg>")
	for _, name := range []string{"one.svg", "nested/two.SVG", "skip.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := (options{check: true}).inspect([]string{src}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "copies")
	clean := options{out: out}
	if err := clean.clean([]string{src}, quiet); err != nil {
		t.Fatal(err)
	}
	if err := clean.clean([]string{src}, quiet); err == nil {
		t.Fatal("reused existing output")
	}
	for _, name := range []string{"one.svg", "nested/two.SVG"} {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil || string(data) != "<svg><text>example</text></svg>" {
			t.Fatal(name, err)
		}
		input, err := os.ReadFile(filepath.Join(src, name))
		if err != nil || !bytes.Equal(input, original) {
			t.Fatal("source changed")
		}
	}
	if _, err := os.Stat(filepath.Join(out, "skip.txt")); !os.IsNotExist(err) {
		t.Fatal("included unrelated file")
	}
}
func TestPartialBatch(t *testing.T) {
	dir := t.TempDir()
	bad, good := filepath.Join(dir, "bad.png"), filepath.Join(dir, "good.svg")
	if err := os.WriteFile(bad, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(good, []byte("<svg/>"), 0600); err != nil {
		t.Fatal(err)
	}
	o := options{out: filepath.Join(dir, "out")}
	if o.clean([]string{bad, good}, quiet) == nil {
		t.Fatal("missing failure")
	}
	if _, err := os.Stat(filepath.Join(o.out, "good.svg")); err != nil {
		t.Fatal(err)
	}
}

func TestCollisionAndMissingInput(t *testing.T) {
	root := t.TempDir()
	var files []string
	for _, s := range []string{"first", "second"} {
		dir := filepath.Join(root, s)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "same.svg")
		if err := os.WriteFile(path, []byte("<svg>"+s+"</svg>"), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	o := options{out: filepath.Join(root, "out")}
	if o.clean(files, quiet) == nil {
		t.Fatal("accepted collision")
	}
	b, err := os.ReadFile(filepath.Join(o.out, "same.svg"))
	if err != nil || string(b) != "<svg>first</svg>" {
		t.Fatal("wrong file retained", err)
	}
	o.out = filepath.Join(root, "other")
	if o.clean([]string{filepath.Join(root, "missing"), files[0]}, quiet) == nil {
		t.Fatal("missing input undetected")
	}
	if _, err := os.Stat(filepath.Join(o.out, "same.svg")); err != nil {
		t.Fatal(err)
	}
}

func TestReportsSkippedFiles(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "roll")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	scan := "scan\n.tiff"
	if runtime.GOOS == "windows" {
		scan = "scan.tiff" // control characters are not allowed in names
	}
	for _, name := range []string{"a.svg", "IMG_1.dng", scan} {
		if err := os.WriteFile(filepath.Join(src, name), []byte("<svg/>"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a.svg", filepath.Join(src, "link.svg")); err != nil {
		t.Skip("symlinks unavailable")
	}
	files, skipped, err := (options{}).inputs([]string{src})
	want := []string{filepath.Join(src, "IMG_1.dng"), filepath.Join(src, "link.svg"), filepath.Join(src, scan)}
	if err != nil || len(files) != 1 || !slices.Equal(skipped, want) {
		t.Fatal(files, skipped, err)
	}
	var log bytes.Buffer
	reportSkipped(&log, skipped)
	if got := log.String(); strings.Count(got, "\n") != 4 || !strings.Contains(got, "IMG_1.dng") || !strings.Contains(got, "files skipped: 3") {
		t.Fatal(got)
	}
}

func TestInspectReportsWriteErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "a.svg", dirtySVG)
	closed, err := os.Create("out")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	stdout := os.Stdout
	os.Stdout = closed
	defer func() { os.Stdout = stdout }()
	if err := (options{check: true}).inspect([]string{"a.svg"}); !errors.Is(err, os.ErrClosed) {
		t.Error("lost report undetected", err)
	}
}

// The system resolves link/.. to the parent of the link's target.
func TestOverwriteThroughLinkParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves .. by name")
	}
	t.Chdir(t.TempDir())
	write(t, "a/album/x.svg", dirtySVG)
	write(t, "b/album/x.svg", dirtySVG)
	write(t, "b/child/y.svg", dirtySVG)
	if err := os.Symlink("../b/child", "a/link"); err != nil {
		t.Skip(err)
	}
	if _, err := cli(t, "-overwrite", "a/link/../album"); err != nil {
		t.Error(err)
	}
	wantFile(t, "a/album/x.svg", dirtySVG)
	wantFile(t, "b/album/x.svg", cleanSVG)
}
