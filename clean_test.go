package gometawipe

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func fixture(t *testing.T, format string) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	im.SetNRGBA(0, 0, color.NRGBA{31, 63, 97, 254})
	var b bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&b, im, nil)
	} else {
		err = png.Encode(&b, im)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func chunk(name string) []byte {
	b := binary.BigEndian.AppendUint32(nil, 6)
	b = append(b, name+"secret"...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func TestClean(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		original := fixture(t, format)
		var dirty []byte
		if format == "png" {
			dirty = append(dirty, original[:33]...)
			for _, name := range []string{"caBX", "iTXt", "tEXt", "eXIf", "iCCP"} {
				dirty = append(dirty, chunk(name)...)
			}
			dirty = append(dirty, original[33:]...)
		} else {
			dirty = append(dirty, original[:2]...)
			for _, marker := range []byte{0xe1, 0xeb, 0xed, 0xfe} {
				dirty = append(dirty, 0xff, marker, 0, 8)
				dirty = append(dirty, "secret"...)
			}
			dirty = append(dirty, original[2:len(original)-2]...)
			dirty = append(dirty, 0xff, 0xfe, 0, 8)
			dirty = append(dirty, "secret"...)
			dirty = append(dirty, 0xff, 0xd9)
		}
		dirty = append(dirty, "secret"...)
		before := bytes.Clone(dirty)
		got, err := Clean(dirty)
		if err != nil || !bytes.Equal(got, original) || !bytes.Equal(before, dirty) {
			t.Fatalf("%s cleaning failed: %v", format, err)
		}
		for i := range original {
			if _, err := Clean(original[:i]); err == nil {
				t.Fatalf("%s accepted truncation at %d", format, i)
			}
		}
	}
}

func TestPNGRestrictions(t *testing.T) {
	p := fixture(t, "png")
	for _, name := range []string{"acTL", "ABCD"} {
		bad := bytes.Join([][]byte{p[:33], chunk(name), p[33:]}, nil)
		if _, err := Clean(bad); err == nil {
			t.Fatal(name)
		}
	}
	p[20] ^= 1
	if _, err := Clean(p); err == nil {
		t.Fatal("bad CRC")
	}
}
