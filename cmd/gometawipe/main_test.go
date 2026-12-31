package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bradsec/gometawipe"
)

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "input file.png"), filepath.Join(dir, "output file.png")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, append(b.Bytes(), "secret"...), 0600); err != nil {
		t.Fatal(err)
	}
	dirty, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if writeOutput(dst, imageWriter(dirty), 0666) == nil {
		t.Fatal("published unverified data")
	}
	if err := (options{}).run(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := (options{}).run(src, dst); err == nil {
		t.Fatal("overwrote destination")
	}
	if err := (options{}).run(src, src); err == nil {
		t.Fatal("overwrote source")
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, b.Bytes()) {
		t.Fatal("incorrect output", err)
	}
}

func TestOutputUsesDefaultPermissions(t *testing.T) {
	dir := t.TempDir()
	plain, err := os.Create(filepath.Join(dir, "plain"))
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	want, err := plain.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeOutput(filepath.Join(dir, "out.svg"), imageWriter([]byte("<svg/>")), 0666); err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(filepath.Join(dir, "out.svg"))
	if err != nil || got.Mode() != want.Mode() {
		t.Fatal(got.Mode(), want.Mode(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("left extra files", entries, err)
	}
}

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"in.jpg out.jpg", ""},
		{"-out dir a b", ""},
		{"-check a b", ""},
		{"-detect a", ""},
		{"-version", ""},
		{"in.jpg", ""},
		{"a b c -overwrite", ""},
		{"a -out dir b", ""},
		{"-- -overwrite", ""},
		{"a -unknown", "-unknown"},
		{"a -overwrite -out dir", "cannot be combined"},
		{"a -overwrite -check", "cannot be combined"},
		{"-overwrite", "no input files"},
		{"-detect a b", "-detect needs exactly one input"},
		{"-check", "no input files"},
		{"-out dir", "no input files"},
		{"-out - a", "-out needs a folder"},
		{"-check -detect a", "cannot be combined"},
		{"-out dir -check a", "cannot be combined"},
		{"-version a", "-version takes no other arguments"},
		{"-unknown a b", "-unknown"},
	} {
		_, _, err := parseArgs(strings.Fields(tc.args))
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%q: got %v, want %q", tc.args, err, tc.want)
		}
	}
	for _, args := range [][]string{nil, {"-h"}, {"--help"}} {
		if _, _, err := parseArgs(args); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%q: got %v, want help", args, err)
		}
	}
}

func TestFindingsShortensOnCharacterBoundary(t *testing.T) {
	r := gometawipe.Report{Actions: []gometawipe.Action{{Action: "a", Description: "x" + strings.Repeat("é", 1000)}}}
	for _, row := range findings(r, nil) {
		if row.label == "Description" && row.value != "x"+strings.Repeat("é", 511)+"..." {
			t.Fatalf("%q", row.value[len(row.value)-12:])
		}
	}
}

// TestMain lets tests run the real command, including its exit code.
func TestMain(m *testing.M) {
	if os.Getenv("GOMETAWIPE_TEST_MAIN") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestCommandErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"-detect", "\x1b[31m.png"}, 1},
		{[]string{"-\x1b[31m"}, 2},
		{[]string{"-overwrite", "-"}, 2},
		{[]string{"-out", "d", "-"}, 2},
		{[]string{"-check", "a", "-"}, 2},
		{[]string{"a", "b", "-"}, 2},
	} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], tc.args...)
		cmd.Env = append(os.Environ(), "GOMETAWIPE_TEST_MAIN=1")
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != tc.code || bytes.ContainsRune(out, '\x1b') {
			t.Errorf("%q: exit %d, %q", tc.args, code, out)
		}
	}
}

func TestExpand(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"a.svg", "b.svg", "c.png", "[x]/d.svg"} {
		write(t, name, cleanSVG)
	}
	got := expand([]string{"*.svg", "?.png", "[x]/*.svg", "[x]/d.svg", "*.gif", "-"})
	want := []string{"a.svg", "b.svg", "c.png", filepath.Join("[x]", "d.svg"), "[x]/d.svg", "*.gif", "-"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestActiveFindings(t *testing.T) {
	rows := findings(gometawipe.Report{Manifests: []gometawipe.Manifest{{Signer: "old"}, {Active: true, Signer: "A\nB", SignedAt: "date", Generator: "gen"}}, Location: &gometawipe.Location{Latitude: 45}}, nil)
	if len(rows) != 7 || rows[2].label != "C2PA" || rows[3] != (row{"Signed by (unverified)", `A\nB`}) || rows[4] != (row{"Signed at", "date"}) || rows[5] != (row{"Generator", "gen"}) {
		t.Fatal(rows)
	}
}

func trimmedClip(extra ...byte) string {
	words := func(ns ...uint32) []byte {
		var p []byte
		for _, n := range ns {
			p = binary.BigEndian.AppendUint32(p, n)
		}
		return p
	}
	box := func(k string, parts ...[]byte) []byte {
		p := bytes.Join(parts, nil)
		return append(append(words(uint32(len(p)+8)), k...), p...)
	}
	ft := box("ftyp", []byte("mp42"), words(0))
	data := box("mdat", []byte("VIDsecret\x00\x00"))
	entry := box("avc1", words(0, 1), make([]byte, 70), extra)
	stbl := box("stbl",
		box("stsd", words(0, 1), entry),
		box("stts", words(0, 1, 1, 3000)),
		box("stsc", words(0, 1, 1, 1, 1)),
		box("stsz", words(0, 3, 1)),
		box("stco", words(0, 1, uint32(len(ft)+8))))
	dinf := box("dinf", box("dref", words(0, 1), box("url ", words(1))))
	mdia := box("mdia", box("mdhd", words(0, 0, 0, 1000, 3000, 0)), box("hdlr", words(0, 0), []byte("vide"), words(0, 0, 0)), box("minf", dinf, stbl))
	edits := box("edts", box("elst", words(0, 1, 600, 2000, 1<<16)))
	moov := box("moov", box("mvhd", words(0, 0, 0, 600, 600), make([]byte, 80)), box("trak", box("tkhd", make([]byte, 84)), edits, mdia))
	return string(bytes.Join([][]byte{ft, data, moov}, nil))
}

func TestVideoFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	src := trimmedClip()
	names := []string{"film.MOV", "film.mp4", "film.m4v"}
	for _, name := range names {
		write(t, "clips/"+name, src)
	}
	log, err := cli(t, "clips/")
	if err != nil {
		t.Fatal(log, err)
	}
	if strings.Count(log, "6 B wiped") != 3 || !strings.Contains(log, "18 B wiped") || strings.Count(log, "Note: 3 files with trimmed parts still inside") != 1 {
		t.Error(log)
	}
	for _, name := range names {
		wantFile(t, "clips/"+name, src)
		wantFile(t, "clips_clean/"+name, strings.Replace(src, "secret", string(make([]byte, 6)), 1))
	}
}

func TestVideoProfileWarning(t *testing.T) {
	t.Chdir(t.TempDir())
	profile := "\x00\x00\x00\x17colrprofprivate ICC"
	write(t, "film.mov", trimmedClip([]byte(profile)...))
	log, err := cli(t, "film.mov")
	if err != nil || !strings.Contains(log, "colour profile removed") {
		t.Error(log, err)
	}
	log, err = cli(t, "film.mov", "copy.mov")
	if err != nil || !strings.Contains(log, "colour profile removed") {
		t.Error(log, err)
	}
	if out, err := os.ReadFile("copy.mov"); err != nil || bytes.Contains(out, []byte("private ICC")) {
		t.Error("retained profile", err)
	}
}

func TestVideoOverwrite(t *testing.T) {
	t.Chdir(t.TempDir())
	src := trimmedClip()
	clean := strings.Replace(src, "secret", string(make([]byte, 6)), 1)
	write(t, "film", src)
	write(t, "film_clean", clean)
	if log, err := cli(t, "film"); err == nil || !strings.Contains(log, "already exists") {
		t.Error(log, err)
	}
	if log, err := cli(t, "film_clean"); err != nil || !strings.Contains(log, "already a clean copy") {
		t.Error(log, err)
	}
	if log, err := cli(t, "-overwrite", "film"); err != nil || !strings.Contains(log, "Note: 1 file with trimmed parts still inside") {
		t.Error(log, err)
	}
	wantFile(t, "film", clean)
	if log, err := cli(t, "-overwrite", "film"); err != nil || !strings.Contains(log, "already clean") || !strings.Contains(log, "Anyone can recover them.") {
		t.Error(log, err)
	}
}

func TestLargeVideoCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	src := trimmedClip()
	header := binary.BigEndian.AppendUint32(nil, 129<<20)
	write(t, "film", src+string(header)+"free")
	if err := os.Truncate("film", int64(len(src))+(129<<20)); err != nil {
		t.Skip(err)
	}
	if err := (options{check: true}).inspect([]string{"film"}); err != nil {
		t.Fatal(err)
	}
}

func TestVideoPipe(t *testing.T) {
	t.Chdir(t.TempDir())
	src := trimmedClip()
	want := strings.Replace(src, "secret", string(make([]byte, 6)), 1)
	write(t, "film.mov", src)
	for _, name := range []string{"film.mov", "-"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], name, "-")
		cmd.Env = append(os.Environ(), "GOMETAWIPE_TEST_MAIN=1")
		cmd.Stdin = strings.NewReader(src)
		var log bytes.Buffer
		cmd.Stderr = &log
		out, err := cmd.Output()
		if err != nil || string(out) != want || strings.Count(log.String(), "Note: 1 file") != 1 {
			t.Errorf("%s: output length %d, %v, %s", name, len(out), err, &log)
		}
	}
}

func TestMixedTotals(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "film.mov", trimmedClip())
	write(t, "logo.svg", dirtySVG)
	log, err := cli(t, "film.mov", "logo.svg")
	if err != nil || !strings.Contains(log, size(int64(len(dirtySVG)-len(cleanSVG)+6))+" removed or wiped") {
		t.Error(log, err)
	}
}

func TestPartialVideo(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "film.mov", trimmedClip())
	fail := func(f *os.File) error {
		if _, err := f.WriteString("partial"); err != nil {
			t.Fatal(err)
		}
		return errors.New("write failed")
	}
	if err := writeOutput("copy.mov", fail, 0600); err == nil {
		t.Fatal("ignored write error")
	}
	if err := replaceFile("film.mov", fail); err == nil {
		t.Fatal("ignored replacement error")
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 1 {
		t.Error(entries, err)
	}
	wantFile(t, "film.mov", trimmedClip())
}

func TestSoundFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	chunk := func(kind, data string) string {
		return kind + string(binary.LittleEndian.AppendUint32(nil, uint32(len(data)))) + data
	}
	format := chunk("fmt ", "\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00")
	clean := chunk("RIFF", "WAVE"+format+chunk("data", "SOUND!"))
	src := chunk("RIFF", "WAVE"+format+chunk("data", "SOUND!")+chunk("LIST", "INFO"+chunk("IART", "secret")))
	write(t, "music/take.WAV", src)
	write(t, "music/notes.txt", "notes")
	log, err := cli(t, "music")
	if err != nil || !strings.Contains(log, "1 cleaned, 1 skipped. Removed 26 B") {
		t.Error(log, err)
	}
	wantFile(t, "music_clean/take.WAV", clean)
	for _, name := range []string{"a.mp3", "a.m4a", "a.m4b", "a.flac", "a.wav", "a.ogg", "a.oga", "a.opus"} {
		if !supports(name) {
			t.Errorf("supports(%q) = false", name)
		}
	}
}
