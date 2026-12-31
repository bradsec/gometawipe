//go:build js && wasm

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"syscall/js"

	"github.com/bradsec/gometawipe"
)

// audioOutput assembles the cleaned WAV or FLAC. The sound refers to the original file,
// so a long recording does not need a second copy in browser storage.
type audioOutput struct {
	src          *blobReader
	parts        js.Value
	original     hash.Hash
	clean        hash.Hash
	pos, percent int64 // how much of the original is hashed
	progress     js.Value
	buf          []byte
}

func (w *audioOutput) Write(p []byte) (int, error) {
	w.clean.Write(p)
	a := js.Global().Get("Uint8Array").New(len(p))
	js.CopyBytesToJS(a, p)
	w.parts.Call("push", a)
	return len(p), nil
}

// ReadFrom receives the sound from gometawipe.StreamAudio.
func (w *audioOutput) ReadFrom(r io.Reader) (int64, error) {
	section, ok := r.(*io.SectionReader)
	if !ok {
		return 0, errors.New("unexpected audio source")
	}
	_, start, n := section.Outer()
	if err := w.advance(start, false); err != nil {
		return 0, err
	}
	if err := w.advance(start+n, true); err != nil {
		return 0, err
	}
	w.parts.Call("push", w.src.blob.Call("slice", start, start+n))
	return n, nil
}

// advance hashes the original up to end, and also the copy if the bytes are kept.
func (w *audioOutput) advance(end int64, kept bool) error {
	for w.pos < end {
		p := w.buf[:min(int64(len(w.buf)), end-w.pos)]
		if _, err := w.src.ReadAt(p, w.pos); err != nil {
			return err
		}
		w.original.Write(p)
		if kept {
			w.clean.Write(p)
		}
		w.pos += int64(len(p))
		if percent := w.pos * 100 / w.src.size; percent > w.percent {
			w.percent = percent
			w.progress.Invoke(percent)
		}
	}
	return nil
}

func processAudio(src *blobReader, before gometawipe.Report, progress js.Value) map[string]any {
	fail := func(err error) map[string]any { return map[string]any{"error": err.Error()} }
	out := audioOutput{src: src, parts: js.Global().Get("Array").New(), original: sha256.New(), clean: sha256.New(), progress: progress, buf: make([]byte, 256<<10)}
	if err := gometawipe.StreamAudio(&out, src, src.size); err != nil {
		return fail(err)
	}
	if err := out.advance(src.size, false); err != nil {
		return fail(err)
	}
	clean := js.Global().Get("Blob").New(out.parts, map[string]any{"type": "audio/" + before.Format})
	reader := newBlobReader(clean)
	if gometawipe.VerifyAudio(reader, reader.size) != nil {
		return map[string]any{"error": "Could not verify the cleaned file."}
	}
	after, err := gometawipe.DetectAudio(reader, reader.size)
	if err != nil {
		return fail(err)
	}
	original, cleaned := hex.EncodeToString(out.original.Sum(nil)), hex.EncodeToString(out.clean.Sum(nil))
	return map[string]any{"report": reportJSON(before, nil), "remaining": reportJSON(after, nil), "clean": clean, "same": original == cleaned, "sha256": original, "cleanSHA256": cleaned}
}
