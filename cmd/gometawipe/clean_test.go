package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const dirtySVG, cleanSVG = "<svg><!--secret--></svg>", "<svg></svg>"

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("%s: got %q, %v, want %q", path, got, err, want)
	}
}

// cli runs a command line the way main does and returns the status output.
func cli(t *testing.T, args ...string) (string, error) {
	t.Helper()
	o, paths, err := parseArgs(args)
	if err != nil {
		t.Fatal(args, err)
	}
	var log bytes.Buffer
	err = o.clean(paths, &ui{w: &log})
	return log.String(), err
}

func TestDefaultNames(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "a.b.svg", dirtySVG)
	write(t, "noext", dirtySVG)
	write(t, "photos/sub/c.svg", dirtySVG)
	write(t, "photos/notes.txt", "x")
	log, err := cli(t, "a.b.svg", "noext", "photos/")
	if err != nil {
		t.Fatal(log, err)
	}
	wantFile(t, "a.b_clean.svg", cleanSVG)
	wantFile(t, "noext_clean", cleanSVG)
	wantFile(t, filepath.Join("photos_clean", "sub", "c.svg"), cleanSVG)
	wantFile(t, "a.b.svg", dirtySVG)
	wantFile(t, "photos/sub/c.svg", dirtySVG)
	if !strings.Contains(log, "3 cleaned, 1 skipped") || !strings.Contains(log, "notes.txt") {
		t.Error(log)
	}

	// Repeating the command keeps the earlier results and does not stack suffixes.
	log, err = cli(t, "a.b.svg", "a.b_clean.svg")
	if err == nil || !strings.Contains(log, "already exists") || !strings.Contains(log, "1 failed, 1 skipped") {
		t.Error(log, err)
	}
	if _, err := os.Stat("a.b_clean_clean.svg"); !os.IsNotExist(err) {
		t.Error("cleaned a clean copy again")
	}
	// The name alone is not proof that a file is clean.
	write(t, "room_clean.svg", dirtySVG)
	if log, err := cli(t, "room_clean.svg"); err != nil {
		t.Error(log, err)
	}
	wantFile(t, "room_clean_clean.svg", cleanSVG)
}

func TestCurrentDirectory(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "photos", "a.svg"), dirtySVG)
	t.Chdir(filepath.Join(root, "photos"))
	if log, err := cli(t, "."); err != nil {
		t.Fatal(log, err)
	}
	wantFile(t, filepath.Join(root, "photos_clean", "a.svg"), cleanSVG)
}

func TestTwoPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "a.svg", dirtySVG)
	write(t, "b.svg", dirtySVG)
	write(t, "photos/c.svg", dirtySVG)
	for _, args := range [][]string{{"a.svg", "new.svg"}, {"photos", "cleaned"}, {"a.svg", "folder/"}, {"a.svg", "b.svg"}} {
		if log, err := cli(t, args...); err != nil {
			t.Error(args, log, err)
		}
	}
	for _, path := range []string{"new.svg", "cleaned/c.svg", "folder/a.svg", "a_clean.svg", "b_clean.svg"} {
		wantFile(t, path, cleanSVG)
	}
	wantFile(t, "b.svg", dirtySVG)
	if log, err := cli(t, "missing.svg", "other.svg"); err == nil || !strings.Contains(log, "2 failed") {
		t.Error(log, err)
	}
}

func TestOut(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "a.svg", dirtySVG)
	write(t, "photos/b.svg", dirtySVG)
	write(t, "photos/out/keep.svg", dirtySVG)
	for _, args := range [][]string{{"-out", "one.svg", "a.svg"}, {"a.svg", "-out", "photos/out"}, {"photos", "-out", "photos/out"}} {
		if log, err := cli(t, args...); err != nil {
			t.Error(args, log, err)
		}
	}
	wantFile(t, "one.svg", cleanSVG)
	wantFile(t, "photos/out/a.svg", cleanSVG)
	wantFile(t, "photos/out/b.svg", cleanSVG)
	wantFile(t, "photos/out/keep.svg", dirtySVG)
	if _, err := os.Stat("photos/out/out"); !os.IsNotExist(err) {
		t.Error("scanned the output folder")
	}
}

func TestOverwrite(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "photos/a.svg", dirtySVG)
	write(t, "photos/bad.png", "corrupt")
	write(t, "photos/done.svg", cleanSVG)
	if err := os.Chmod("photos/a.svg", 0640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat("photos/a.svg")
	if err != nil {
		t.Fatal(err)
	}
	log, err := cli(t, "photos", "-overwrite")
	if err == nil || !strings.Contains(log, "1 cleaned, 1 already clean, 1 failed") {
		t.Error(log, err)
	}
	wantFile(t, "photos/a.svg", cleanSVG)
	wantFile(t, "photos/bad.png", "corrupt")
	after, err := os.Stat("photos/a.svg")
	if err != nil || after.Mode() != before.Mode() {
		t.Error("permissions changed", err)
	}
	entries, err := os.ReadDir("photos")
	if err != nil || len(entries) != 3 {
		t.Error("left extra files", entries, err)
	}
	if replaceFile("photos/a.svg", imageWriter([]byte(dirtySVG))) == nil {
		t.Error("replaced original with unverified data")
	}
	// With -overwrite a missing second path is an input, never an output.
	if _, err := cli(t, "-overwrite", "photos/a.svg", "missing.svg"); err == nil {
		t.Error("missing input undetected")
	}
}

func TestStdinMix(t *testing.T) {
	for _, args := range [][]string{{"a", "b", "-"}, {"-overwrite", "-"}, {"-out", "d", "-"}} {
		o, paths, err := parseArgs(args)
		if err == nil {
			err = o.clean(paths, &ui{w: io.Discard})
		}
		if err == nil || !strings.Contains(err.Error(), "stdin") {
			t.Error(args, err)
		}
	}
}

func TestProgress(t *testing.T) {
	var log bytes.Buffer
	u := ui{w: &log, live: true, total: 2}
	u.file("cleaned", "a.svg")
	u.file("failed", "bad.svg")
	u.clear()
	if got := log.String(); !strings.Contains(got, "1/2") || !strings.Contains(got, "2/2") || strings.Contains(got, "\x1b") || !strings.HasSuffix(got, "\r") {
		t.Errorf("%q", got)
	}
	for n, want := range map[int64]string{12: "12 B", 1536: "1.5 KiB", 3 << 20: "3.0 MiB"} {
		if got := size(n); got != want {
			t.Error(got, want)
		}
	}
}

func TestCopiesKeepPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	t.Chdir(t.TempDir())
	write(t, "photos/private/a.svg", dirtySVG) // folders 0700, file 0600
	write(t, "one.svg", dirtySVG)
	for _, args := range [][]string{{"photos"}, {"photos", "-out", "new/deep"}, {"one.svg", "photos", "-out", "mixed"}, {"one.svg"}} {
		if log, err := cli(t, args...); err != nil {
			t.Fatal(args, log, err)
		}
	}
	if err := (options{}).run("one.svg", "run.svg"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		"photos_clean": 0700, "photos_clean/private": 0700, "photos_clean/private/a.svg": 0600,
		"new/deep": 0700, "new/deep/private": 0700,
		"mixed/photos/private": 0700, "mixed/one.svg": 0600, "one_clean.svg": 0600, "run.svg": 0600,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: got %v, %v, want %v", path, info, err, want)
		}
	}
}

func TestEmbeddedImageWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "a.svg", `<svg><image href="data:image/png;base64,AA=="/></svg>`)
	write(t, "b.svg", dirtySVG)
	for _, args := range [][]string{{"a.svg", "b.svg"}, {"-overwrite", "a.svg", "b.svg"}} {
		log, err := cli(t, args...)
		if err != nil || !strings.Contains(log, "warning       a.svg") || strings.Contains(log, "warning       b.svg") || !strings.Contains(log, "Warning: 1 SVG") {
			t.Error(log, err)
		}
	}
}

func TestProfileWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	chunk := func(kind, data string) string {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		b = append(b, kind+data...)
		return string(binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:])))
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	src := b.String()
	for name, cicp := range map[string]string{"srgb.png": "\x01\x0d\x00\x01", "p3.png": "\x0c\x0d\x00\x01", "hdr.png": "\x09\x10\x00\x01"} {
		write(t, name, src[:33]+chunk("cICP", cicp)+src[33:])
	}
	log, err := cli(t, "srgb.png", "p3.png", "hdr.png")
	if err != nil || strings.Count(log, "warning  ") != 1 || !strings.Contains(log, "warning       hdr.png") || !strings.Contains(log, "Warning: 1 with a colour profile removed") {
		t.Error(log, err)
	}
}

// gainMapFile returns a picture with an indexed second one that holds the XMP.
func gainMapFile(t *testing.T, xmp string) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	src := b.String()
	aux := src[:2] + "\xff\xe1" + string(binary.BigEndian.AppendUint16(nil, uint16(len(xmp)+2))) + xmp + src[2:]
	index := []byte("\xff\xe2\x00\x40MPF\x00MM\x00*\x00\x00\x00\x08\x00\x01" +
		"\xb0\x02\x00\x07\x00\x00\x00\x20\x00\x00\x00\x1a\x00\x00\x00\x00")
	entries := make([]byte, 32)
	size := len(src) + len(index) + len(entries)
	binary.BigEndian.PutUint32(entries[4:], uint32(size))
	binary.BigEndian.PutUint32(entries[20:], uint32(len(aux)))
	binary.BigEndian.PutUint32(entries[24:], uint32(size-10))
	return src[:2] + string(index) + string(entries) + src[2:] + aux
}

func TestGainMapWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "ultra.jpg", gainMapFile(t, "hdrgm:Version"))
	log, err := cli(t, "ultra.jpg")
	if err != nil || !strings.Contains(log, "warning       ultra.jpg") || !strings.Contains(log, "Warning: 1 with an HDR gain map removed") || strings.Contains(log, "Note:") {
		t.Error(log, err)
	}
}

// A kept map can show what an edit hid, so people must hear about it.
func TestKeptGainMapNote(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "iphone.jpg", gainMapFile(t, "urn:com:apple:photo:2020:aux:hdrgainmap HDRGainMap:HDRGainMapVersion='65536' HDRGainMap:HDRGainMapHeadroom='2'"))
	log, err := cli(t, "iphone.jpg")
	if err != nil || !strings.Contains(log, "Note: 1 with an HDR gain map kept") || strings.Contains(log, "arning") {
		t.Error(log, err)
	}
}
