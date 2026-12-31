package main

import (
	"io"
	"strings"
	"testing"
)

func TestWipeCounter(t *testing.T) {
	w := wipeCounter{dst: io.Discard, src: strings.NewReader("udtaGPSkling")}
	if _, err := w.Write([]byte("free\x00\x00\x00\xff\xff\xff\xff\xff")); err != nil || w.wiped != 8 {
		t.Fatal(w.wiped, err)
	}
}

func TestWAVFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const clean = "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00TONE"
	const src = clean + "iXML\x06\x00\x00\x00secret"
	write(t, "a.wav", src)
	write(t, "b.wav", clean)
	log, err := cli(t, "a.wav", "b.wav")
	if err != nil || !strings.Contains(log, "14 B removed") || !strings.Contains(log, "nothing to remove") || strings.Contains(log, "wiped") {
		t.Fatal(log, err)
	}
	wantFile(t, "a.wav", src)
	wantFile(t, "a_clean.wav", clean)
	wantFile(t, "b_clean.wav", clean)
	log, err = cli(t, "-overwrite", "a.wav", "b.wav")
	if err != nil || !strings.Contains(log, "already clean") {
		t.Fatal(log, err)
	}
	wantFile(t, "a.wav", clean)
}
