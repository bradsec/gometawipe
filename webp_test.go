package gometawipe

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

func webpChunk(name string, b []byte) []byte {
	chunk := binary.LittleEndian.AppendUint32([]byte(name), uint32(len(b)))
	chunk = append(chunk, b...)
	if len(b)%2 != 0 {
		chunk = append(chunk, 0)
	}
	return chunk
}

func webpFile(parts ...[]byte) []byte {
	data := append([]byte("RIFF\x00\x00\x00\x00WEBP"), bytes.Join(parts, nil)...)
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	return data
}

func TestCleanWebP(t *testing.T) {
	// One-pixel red images encoded by libwebp.
	lossless, _ := hex.DecodeString("2f000000000710fd8ffe0722a2ff01")
	lossy, _ := hex.DecodeString("d001009d012a0100010001402625a00274ba01f80003b000fef2eb7ffcd815cd73eff7ffd2e0fd2e0fd2e0ffd2900000")
	vp8l := webpChunk("VP8L", lossless)
	vp8 := webpChunk("VP8 ", lossy)
	alpha := webpChunk("ALPH", []byte{0, 123})
	header := func(flags byte) []byte { return webpChunk("VP8X", []byte{flags, 0, 0, 0, 0, 0, 0, 0, 0, 0}) }
	meta := func(name string) []byte { return webpChunk(name, []byte("private")) }
	tests := [][]byte{webpFile(vp8l), webpFile(vp8), webpFile(header(16), alpha, vp8)}
	for _, want := range tests {
		got, err := cleanWebP(want, nil)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("changed clean WebP: %v", err)
		}
	}
	dirty := append(webpFile(header(0x3c), meta("ICCP"), meta("C2PA"), alpha, vp8, meta("EXIF"), meta("XMP "), meta("JUNK")), "tail"...)
	original := bytes.Clone(dirty)
	got, err := cleanWebP(dirty, nil)
	if err != nil || !bytes.Equal(got, tests[2]) || !bytes.Equal(dirty, original) {
		t.Fatalf("WebP strip: %v", err)
	}
	for i := range tests[2] {
		if _, err := cleanWebP(tests[2][:i], nil); err == nil {
			t.Fatalf("accepted truncation %d", i)
		}
	}
	for _, bad := range [][]byte{
		webpFile(), webpFile(meta("C2PA")), webpFile(header(2), vp8), webpFile(meta("ANIM"), vp8), webpFile(meta("ANMF"), vp8),
		webpFile(vp8l, vp8), webpFile(alpha, vp8), webpFile(header(16), alpha, vp8l), webpFile(vp8l, header(0)),
		webpFile(meta("VP8L")), webpFile(meta("VP8 ")), webpFile(meta("VP8X")), webpFile(vp8l, []byte("JUNK\xff\xff\xff\xff")),
	} {
		if _, err := cleanWebP(bad, nil); err == nil {
			t.Errorf("accepted %x", bad)
		}
	}
}

func TestWebPDetect(t *testing.T) {
	pixels, err := hex.DecodeString("2f000000000710fd8ffe0722a2ff01")
	if err != nil {
		t.Fatal(err)
	}
	src := webpFile(webpChunk("VP8L", pixels), webpChunk("C2PA", []byte("manifest")), webpChunk("XMP ", []byte("dcterms:provenance")), webpChunk("EXIF", []byte("SynthID")))
	report, err := Detect(src)
	if err != nil || !report.C2PA || !report.ProvenanceReference || !report.SynthID {
		t.Fatal(report, err)
	}
}

func TestAnimatedWebP(t *testing.T) {
	lossless, _ := hex.DecodeString("2f000000000710fd8ffe0722a2ff01")
	image := webpChunk("VP8L", lossless)
	header := func(flags byte) []byte { return webpChunk("VP8X", []byte{flags, 0, 0, 0, 0, 0, 0, 0, 0, 0}) }
	timing := webpChunk("ANIM", []byte{1, 2, 3, 4, 5, 0})
	frame := func(place byte, flags byte, parts ...[]byte) []byte {
		return webpChunk("ANMF", append([]byte{place, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 100, 0, 0, flags}, bytes.Join(parts, nil)...))
	}
	meta := func(name string) []byte { return webpChunk(name, []byte("private")) }
	want := webpFile(header(0x12), timing, frame(0, 2, image), frame(0, 1, image))
	dirty := webpFile(header(0xff), meta("C2PA"), timing, frame(0, 0xfe, image, meta("note")), meta("JUNK"), frame(0, 1, image), meta("EXIF"), meta("XMP "))
	got, err := Clean(dirty)
	if err != nil || !bytes.Equal(got, want) || VerifyClean(got) != nil || VerifyClean(dirty) == nil {
		t.Fatalf("%x, %v", got, err)
	}
	for name, bad := range map[string][]byte{
		"no timing":     webpFile(header(2), frame(0, 0, image)),
		"no frames":     webpFile(header(2), timing),
		"no flag":       webpFile(header(0), timing, frame(0, 0, image)),
		"two timings":   webpFile(header(2), timing, timing, frame(0, 0, image)),
		"outside":       webpFile(header(2), timing, frame(1, 0, image)),
		"empty frame":   webpFile(header(2), timing, frame(0, 0)),
		"two images":    webpFile(header(2), timing, frame(0, 0, image, image)),
		"cut frame":     webpFile(header(2), timing, frame(0, 0, image[:12])),
		"still image":   webpFile(header(2), timing, frame(0, 0, image), image),
		"short frame":   webpFile(header(2), timing, webpChunk("ANMF", []byte("short"))),
		"static + anim": webpFile(image, timing),
	} {
		if _, err := Clean(bad); err == nil {
			t.Error("accepted", name)
		}
	}
}
