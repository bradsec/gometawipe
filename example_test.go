package gometawipe_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"

	"github.com/bradsec/gometawipe"
)

// sample returns a small PNG with private data after the image.
func sample() []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		log.Fatal(err)
	}
	return append(b.Bytes(), "private note"...)
}

func ExampleClean() {
	data := sample()
	clean, err := gometawipe.Clean(data)
	if err != nil {
		log.Fatal(err)
	}
	if err := gometawipe.VerifyClean(clean); err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(data)-len(clean), "bytes removed")
	// Output: 12 bytes removed
}

func ExampleClean_unsupportedFormat() {
	_, err := gometawipe.Clean([]byte("not an image"))
	if errors.Is(err, gometawipe.ErrUnsupportedFormat) {
		fmt.Println("choose another file")
	}
	// Output: choose another file
}

func ExampleDetect() {
	report, err := gometawipe.Detect(sample())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Format, report.EXIF, report.GPS)
	// Output: png false false
}

func ExampleStreamPNG() {
	var clean bytes.Buffer
	if err := gometawipe.StreamPNG(&clean, bytes.NewReader(sample())); err != nil {
		log.Fatal(err)
	}
	fmt.Println(bytes.Contains(clean.Bytes(), []byte("private")))
	// Output: false
}
