package gometawipe

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// orientedEXIF is a little-endian TIFF block holding a private camera make and an orientation.
func orientedEXIF(o byte) []byte {
	return append([]byte("II*\x00\x08\x00\x00\x00\x02\x00"+
		"\x0f\x01\x02\x00\x04\x00\x00\x00ABC\x00"+
		"\x12\x01\x03\x00\x01\x00\x00\x00"), o, 0, 0, 0, 0, 0, 0, 0)
}

func TestJPEGKeepsOnlyOrientation(t *testing.T) {
	src := fixture(t, "jpeg")
	segment := func(o byte) []byte { return jpegSegment(0xe1, append([]byte("Exif\x00\x00"), orientedEXIF(o)...)) }
	for o := byte(0); o <= 9; o++ {
		dirty := bytes.Join([][]byte{src[:2], segment(o), segment(3), src[2:]}, nil)
		got, err := Clean(dirty)
		if err != nil {
			t.Fatal(err)
		}
		want := int(o)
		switch o {
		case 0, 9:
			want = 3 // invalid values fall through to the next EXIF segment
		case 1:
			want = 0 // upright needs no metadata
		}
		r, err := Detect(got)
		if err != nil || r.Orientation != want || len(r.Details) != 0 || bytes.Contains(got, []byte("ABC")) {
			t.Fatalf("orientation %d: %+v, %v", o, r, err)
		}
		if want == 0 && !bytes.Equal(got, src) {
			t.Fatalf("orientation %d left metadata", o)
		}
		if err := VerifyClean(got); err != nil {
			t.Fatalf("orientation %d: %v", o, err)
		}
		if VerifyClean(dirty) == nil {
			t.Fatalf("orientation %d: accepted camera metadata", o)
		}
	}
}

func TestWebPKeepsOnlyOrientation(t *testing.T) {
	riff := func(kind string, p []byte) []byte {
		b := append(binary.LittleEndian.AppendUint32([]byte(kind), uint32(len(p))), p...)
		if len(p)%2 != 0 {
			b = append(b, 0)
		}
		return b
	}
	header := riff("VP8X", []byte{0x08, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	frame := riff("VP8L", []byte{0x2f, 0, 0, 0, 0})
	build := func(chunks ...[]byte) []byte {
		body := bytes.Join(append([][]byte{[]byte("WEBP")}, chunks...), nil)
		return riff("RIFF", body)
	}
	got, err := Clean(build(header, frame, riff("EXIF", orientedEXIF(6)), riff("EXIF", orientedEXIF(3))))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Detect(got)
	if err != nil || r.Orientation != 6 || len(r.Details) != 0 || got[20] != 0x08 {
		t.Fatalf("%+v, flags %#x, %v", r, got[20], err)
	}
	if err := VerifyClean(got); err != nil {
		t.Fatal(err)
	}
	upright, err := Clean(build(header, frame, riff("EXIF", orientedEXIF(1))))
	if err != nil || upright[20] != 0 || bytes.Contains(upright, []byte("EXIF")) {
		t.Fatal("kept redundant EXIF", err)
	}
}
