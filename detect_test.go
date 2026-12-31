package gometawipe

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

func TestDetection(t *testing.T) {
	src := fixture(t, "jpeg")
	msg := []byte("JP000000jumb0000jumdc2pa c2pa.soft-binding Applied imperceptible SynthID watermark. Added visible watermark")
	head := binary.BigEndian.AppendUint16([]byte{255, 235}, uint16(len(msg)+2))
	dirty := bytes.Join([][]byte{src[:2], head, msg, src[2:]}, nil)
	r, err := Detect(dirty)
	if err != nil || !r.C2PA || !r.SoftBinding || !r.SynthID || !r.Visible || !r.Watermark || r.PixelVerdict != "unknown" {
		t.Fatal(r, err)
	}
	clean, err := Clean(dirty)
	if err != nil {
		t.Fatal(err)
	}
	r, err = Detect(append(clean, msg...))
	if err != nil || !reflect.DeepEqual(r, Report{Format: "jpeg", PixelVerdict: "unknown"}) {
		t.Fatal(r, err)
	}
}

func jpegSegment(marker byte, payload []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{255, marker}, uint16(len(payload)+2)), payload...)
}

func TestMetadata(t *testing.T) {
	src := fixture(t, "jpeg")
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x02\x00" +
		"\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00" +
		"\x25\x88\x04\x00\x01\x00\x00\x00\x26\x00\x00\x00" +
		"\x00\x00\x00\x00\x01\x00\x01\x00\x02\x00\x02\x00\x00\x00N\x00\x00\x00\x00\x00\x00\x00")
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta/>")
	r, err := Detect(bytes.Join([][]byte{src[:2], jpegSegment(225, exif), jpegSegment(225, xmp), src[2:]}, nil))
	if err != nil || !r.EXIF || !r.GPS || r.Orientation != 6 || !r.XMP {
		t.Fatal(r, err)
	}
	var truncated Report
	truncated.observe("eXIf", exif[6:20])
	if !truncated.EXIF || truncated.GPS || truncated.Orientation != 0 {
		t.Fatal(truncated)
	}
}

func TestCompressedText(t *testing.T) {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write([]byte("dcterms:provenance SynthID"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for kind, header := range map[string]string{"iTXt": "XML:com.adobe.xmp\x00\x01\x00\x00\x00", "zTXt": "XML:com.adobe.xmp\x00\x00"} {
		var r Report
		r.observe(kind, append([]byte(header), buf.Bytes()...))
		if !r.XMP || !r.SynthID || !r.ProvenanceReference {
			t.Fatal(kind, r)
		}
	}
}

func TestMetadataDetails(t *testing.T) {
	src := fixture(t, "jpeg")
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x03\x00" +
		"\x0f\x01\x02\x00\x04\x00\x00\x00ABC\x00" +
		"\x10\x01\x02\x00\x05\x00\x00\x00\xff\xff\xff\xff" +
		"\x69\x87\x04\x00\x01\x00\x00\x00\x32\x00\x00\x00\x00\x00\x00\x00" +
		"\x01\x00\x03\x90\x02\x00\x14\x00\x00\x00\x44\x00\x00\x00\x00\x00\x00\x002025:01:01 12:00:00\x00")
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00" + `<rdf:Description xmp:CreatorTool="Tool"><dc:creator><rdf:Seq><rdf:li>A &amp; B</rdf:li></rdf:Seq></dc:creator></rdf:Description>`)
	r, err := Detect(bytes.Join([][]byte{src[:2], jpegSegment(225, exif), jpegSegment(225, xmp), jpegSegment(254, []byte("hello\nworld")), jpegSegment(226, []byte("ICC_PROFILE\x00")), src[2:]}, nil))
	want := []Field{{"EXIF Make", "ABC"}, {"EXIF DateTimeOriginal", "2025:01:01 12:00:00"}, {"XMP CreatorTool", "Tool"}, {"XMP creator", "A & B"}, {"JPEG Comment", "hello world"}, {"ICC profile", "unrecognised"}}
	if err != nil || !reflect.DeepEqual(r.Details, want) {
		t.Fatal(r, err)
	}
}

func TestTextDetails(t *testing.T) {
	var r Report
	r.observe("iTXt", []byte("prompt\x00\x00\x00en\x00\x00café"))
	r.observe("tEXt", []byte("Author\x00Andr\xe9"))
	r.observe("COM", []byte("a\x00b"))
	if !reflect.DeepEqual(r.Details, []Field{{"PNG prompt", "café"}, {"PNG Author", "André"}}) {
		t.Fatal(r.Details)
	}
	for range 40 {
		r.observe("COM", bytes.Repeat([]byte("a"), 1000))
	}
	if len(r.Details) != 32 || len(r.Details[2].Value) != 512 {
		t.Fatal("missing detail limits")
	}
}

func TestLongPrompt(t *testing.T) {
	var r Report
	r.observe("iTXt", append([]byte("prompt\x00\x00\x00\x00\x00a"), bytes.Repeat([]byte("é"), 300)...))
	if len(r.Details) != 1 || !bytes.HasSuffix([]byte(r.Details[0].Value), []byte("é...")) {
		t.Fatal(r.Details)
	}
}

func TestJoinedEmojiPromptIsReported(t *testing.T) {
	var r Report
	r.observe("iTXt", []byte("prompt\x00\x00\x00\x00\x00family 👨\u200d👩\u200d👧"))
	if !reflect.DeepEqual(r.Details, []Field{{"PNG prompt", "family 👨\u200d👩\u200d👧"}}) {
		t.Fatal(r.Details)
	}
}

func TestInvisibleControlsDoNotHideText(t *testing.T) {
	var r Report
	r.observe("COM", []byte("a\u202eb\u200bc"))
	if !reflect.DeepEqual(r.Details, []Field{{"JPEG Comment", "abc"}}) {
		t.Fatalf("%q", r.Details)
	}
}

func TestIdentifyingEXIF(t *testing.T) {
	for tag, name := range map[string]string{"\x01\x3c": "HostComputer", "\xa4\x30": "CameraOwnerName", "\xa4\x31": "BodySerialNumber", "\xa4\x35": "LensSerialNumber"} {
		var r Report
		r.exif([]byte("MM\x00*\x00\x00\x00\x08\x00\x01" + tag + "\x00\x02\x00\x00\x00\x04abc\x00\x00\x00\x00\x00"))
		if !reflect.DeepEqual(r.Details, []Field{{"EXIF " + name, "abc"}}) {
			t.Errorf("%s: %v", name, r.Details)
		}
	}
}

func TestCompressedTextTotalLimit(t *testing.T) {
	text := func(s string) []byte {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		w.Write([]byte(s))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return append([]byte("key\x00\x00"), b.Bytes()...)
	}
	large, small, marker := text(strings.Repeat("a", 1<<20)), text(""), text(strings.Repeat("a", 100)+"SynthID")
	for name, tc := range map[string]struct {
		filler []byte
		count  int
	}{"large": {large, 17}, "small": {small, 300}} {
		var r Report
		for range tc.count {
			r.observe("zTXt", tc.filler)
		}
		if bytes.Contains(marker, []byte("SynthID")) {
			t.Fatal("marker is not compressed")
		}
		r.observe("zTXt", marker)
		if r.SynthID {
			t.Errorf("%s: inflated text beyond the limit for one image", name)
		}
		// Uncompressed text costs nothing extra and is always inspected.
		r.observe("iTXt", []byte("key\x00\x00\x00\x00\x00SynthID"))
		if !r.SynthID {
			t.Errorf("%s: skipped uncompressed text", name)
		}
	}
}
