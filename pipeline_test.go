package gometawipe

import (
	"bytes"
	"testing"
)

func TestVerifyClean(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		src := fixture(t, format)
		if err := VerifyClean(src); err != nil {
			t.Fatal(err)
		}
		if VerifyClean(append(src, "private"...)) == nil {
			t.Fatal("accepted trailer")
		}
	}
}
func TestStreamPNG(t *testing.T) {
	src := fixture(t, "png")
	dirty := bytes.Join([][]byte{src[:33], chunk("caBX"), src[33:], []byte("trailer")}, nil)
	var b bytes.Buffer
	if err := StreamPNG(&b, bytes.NewReader(dirty)); err != nil || !bytes.Equal(b.Bytes(), src) {
		t.Fatal(err)
	}
	dirty[44] ^= 1
	if StreamPNG(&b, bytes.NewReader(dirty)) == nil {
		t.Fatal("accepted corrupt chunk")
	}
}
