//go:build js && wasm

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"syscall/js"

	"github.com/bradsec/gometawipe"
)

const (
	partSize  = 2 << 20
	maxLoaded = 128 << 20 // engine.js applies the same limit
)

// Cache adjacent reads so small box headers and stream blocks share one Blob slice.
type blobReader struct {
	blob, reader js.Value
	size, start  int64
	data         []byte
}

func newBlobReader(blob js.Value) *blobReader {
	return &blobReader{blob: blob, reader: js.Global().Get("FileReaderSync").New(), size: int64(blob.Get("size").Float()), data: make([]byte, 0, partSize)}
}

func (r *blobReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for len(p) > 0 {
		if off < 0 || off >= r.size {
			return n, io.EOF
		}
		if off < r.start || off-r.start >= int64(len(r.data)) {
			end := min(off+partSize, r.size)
			slice := r.blob.Call("slice", off, end)
			array := js.Global().Get("Uint8Array").New(r.reader.Call("readAsArrayBuffer", slice))
			r.start = off
			r.data = r.data[:end-off]
			if js.CopyBytesToGo(r.data, array) != len(r.data) {
				return n, io.ErrUnexpectedEOF
			}
		}
		k := copy(p, r.data[off-r.start:])
		p = p[k:]
		off += int64(k)
		n += k
	}
	return n, nil
}

// blobParts assembles the cleaned copy. Unchanged runs refer to the original
// file, so a large video does not need a second copy in browser storage.
type blobParts struct {
	src, parts js.Value
	changed    []byte
	start, pos int64 // the unchanged run not yet added
}

func (w *blobParts) add(p []byte, same bool) {
	w.pos += int64(len(p))
	if same {
		w.flush()
		return
	}
	w.keep(w.pos - int64(len(p)))
	w.changed = append(w.changed, p...)
	w.start = w.pos
	if len(w.changed) >= partSize {
		w.flush()
	}
}

func (w *blobParts) keep(end int64) {
	if end > w.start {
		w.parts.Call("push", w.src.Call("slice", w.start, end))
	}
}

func (w *blobParts) flush() {
	if len(w.changed) == 0 {
		return
	}
	a := js.Global().Get("Uint8Array").New(len(w.changed))
	js.CopyBytesToJS(a, w.changed)
	w.parts.Call("push", js.Global().Get("Blob").New([]any{a}))
	w.changed = w.changed[:0]
}

// The original bytes are still in the reader's cache when StreamVideo writes.
type videoOutput struct {
	original io.Reader
	parts    blobParts
	hash     hash.Hash // of the original
	clean    hash.Hash
	buf      []byte
	same     bool
	total    int64
	done     int64
	percent  int64
	progress js.Value // called with each new whole percentage
}

func (w *videoOutput) Write(p []byte) (int, error) {
	if cap(w.buf) < len(p) {
		w.buf = make([]byte, len(p))
	}
	b := w.buf[:len(p)]
	if _, err := io.ReadFull(w.original, b); err != nil {
		return 0, err
	}
	w.hash.Write(b)
	w.clean.Write(p)
	same := bytes.Equal(b, p)
	w.same = w.same && same
	w.parts.add(p, same)
	w.done += int64(len(p))
	if percent := w.done * 100 / w.total; percent > w.percent {
		w.percent = percent
		w.progress.Invoke(percent)
	}
	return len(p), nil
}

func processVideo(_ js.Value, args []js.Value) (result any) {
	defer func() {
		if recover() != nil {
			result = map[string]any{"error": "Could not process this file."}
		}
	}()
	src := newBlobReader(args[0])
	before, err := gometawipe.DetectVideo(src, src.size)
	if errors.Is(err, gometawipe.ErrUnsupportedFormat) {
		if before, err = gometawipe.DetectAudio(src, src.size); err == nil {
			return processAudio(src, before, args[1])
		}
		// The name can be wrong, so try the other formats too.
		if errors.Is(err, gometawipe.ErrUnsupportedFormat) && src.size <= maxLoaded {
			input := make([]byte, src.size)
			if _, err := src.ReadAt(input, 0); err != nil {
				return map[string]any{"error": err.Error()}
			}
			return processBytes(input)
		}
	}
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	parts := js.Global().Get("Array").New()
	out := videoOutput{original: io.NewSectionReader(src, 0, src.size), parts: blobParts{src: args[0], parts: parts}, hash: sha256.New(), clean: sha256.New(), same: true, total: src.size, progress: args[1]}
	if err := gometawipe.StreamVideo(&out, src, src.size); err != nil {
		return map[string]any{"error": err.Error()}
	}
	out.parts.flush()
	out.parts.keep(src.size)
	mime := "video/mp4"
	switch before.Format {
	case "mov":
		mime = "video/quicktime"
	case "webm":
		mime = "video/webm"
	case "mkv":
		mime = "video/x-matroska"
	case "m4a":
		mime = "audio/mp4"
	}
	clean := js.Global().Get("Blob").New(parts, map[string]any{"type": mime})
	reader := newBlobReader(clean)
	if reader.size != src.size || gometawipe.VerifyVideo(reader, reader.size) != nil {
		return map[string]any{"error": "Could not verify the cleaned file."}
	}
	after, err := gometawipe.DetectVideo(reader, reader.size)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return map[string]any{"report": reportJSON(before, nil), "remaining": reportJSON(after, nil), "clean": clean, "same": out.same, "losesProfile": before.ColorProfile != "" && before.ColorProfile != "sRGB", "sha256": hex.EncodeToString(out.hash.Sum(nil)), "cleanSHA256": hex.EncodeToString(out.clean.Sum(nil))}
}
