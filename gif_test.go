package gometawipe

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

func TestCleanGIF(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black, color.White})
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{1, 2}, LoopCount: 3}); err != nil {
		t.Fatal(err)
	}
	want := b.Bytes()
	meta := []byte("!\xfe\x05Synth\x02ID\x00!\xff\x0bXMP DataXMP\x01X\x00!\xff\x0bC2PA_GIF\x01\x00\x00\x01Y\x00")
	dirty := bytes.Join([][]byte{want[:len(want)-1], meta, []byte(";private")}, nil)
	original := bytes.Clone(dirty)
	r, err := Detect(dirty)
	if err != nil || r.Format != "gif" || len(r.Details) != 1 || r.Details[0] != (Field{"GIF comment", "SynthID"}) {
		t.Fatal(r, err)
	}
	got, err := Clean(dirty)
	if err != nil || !r.SynthID || !r.XMP || !r.C2PA || !bytes.Equal(got, want) || !bytes.Equal(dirty, original) {
		t.Fatal(r, err)
	}
	again, err := Clean(got)
	if err != nil || !bytes.Equal(again, want) {
		t.Fatal("changed clean GIF", err)
	}
	for i := range dirty[:len(dirty)-7] {
		if _, err := cleanGIF(dirty[:i], nil); err == nil {
			t.Fatalf("accepted truncation %d", i)
		}
	}
}
