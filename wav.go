package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// planWAV returns the parts of the cleaned file and its length.
func planWAV(src io.ReaderAt, size int64, report *Report) ([]audioPart, int64, error) {
	fail := func(err error) ([]audioPart, int64, error) { return nil, 0, err }
	invalid := errors.New("invalid WAV container")
	le := binary.LittleEndian
	head := []byte("RIFF\x00\x00\x00\x00WAVE")
	var parts []audioPart
	var format, sound bool
	chunks := 0
	for pos := int64(12); pos < size; { // some recorders leave the total size wrong
		var h [8]byte
		n := int64(-1)
		if size-pos >= 8 {
			if _, err := src.ReadAt(h[:], pos); err != nil && !errors.Is(err, io.EOF) {
				return fail(err)
			}
			n = int64(le.Uint32(h[4:]))
		}
		fits := n >= 0 && n <= size-pos-8
		if sound && (!fits || !printable(h[:4])) {
			if err := wavTrailer(src, pos, size); err != nil {
				return fail(err)
			}
			break
		}
		if !fits {
			return fail(io.ErrUnexpectedEOF)
		}
		if chunks++; chunks > 250000 {
			return fail(errors.New("too many WAV chunks"))
		}
		kind, start := string(h[:4]), pos+8
		pos = start + n + n&1
		switch kind {
		case "fmt ", "fact":
			if kind == "fmt " && (format || sound || n < 14) || kind == "fact" && n < 4 {
				return fail(invalid)
			}
			keep := int64(4)
			if kind == "fmt " {
				format = true
				keep = min(n, 18+math.MaxUint16)
			}
			body, err := readRange(src, start, keep)
			if err != nil {
				return fail(err)
			}
			if kind == "fmt " && keep >= 18 {
				body = body[:min(keep, 18+int64(le.Uint16(body[16:])))]
			}
			head = append(le.AppendUint32(append(head, kind...), uint32(len(body))), body...)
			if len(body)&1 != 0 {
				head = append(head, 0)
			}
		case "data":
			if !format || sound {
				return fail(invalid)
			}
			if n == 0 {
				return fail(errors.New("the WAV holds no sound, or its recording was not finished"))
			}
			sound = true
			parts = append(parts, audioPart{append(head, h[:]...), start, start + n})
			head = make([]byte, n&1)
		default:
			if kind == "LIST" && n >= 4 {
				list, err := readRange(src, start, 4)
				if err != nil {
					return fail(err)
				}
				if string(list) == "wavl" {
					return fail(errors.New("WAV wave lists are unsupported"))
				}
			}
			if report == nil {
				continue
			}
			// The part of a very large chunk that is read is enough to report it.
			body, err := readRange(src, start, min(n, maxMovie))
			if err != nil {
				return fail(err)
			}
			report.riff(kind, body)
		}
	}
	if !sound {
		return fail(io.ErrUnexpectedEOF)
	}
	parts = append(parts, audioPart{head: head})
	var total int64
	for _, p := range parts {
		total += int64(len(p.head)) + p.end - p.start
	}
	if total-8 > math.MaxUint32 {
		return fail(errors.New("the WAV is larger than its format allows"))
	}
	le.PutUint32(parts[0].head[4:], uint32(total-8))
	return parts, total, nil
}

// printable tells a chunk name from other data that follows the sound.
func printable(p []byte) bool {
	for _, c := range p {
		if c < ' ' || c > '~' {
			return false
		}
	}
	return true
}

// wavTrailer applies the limit in trailer without loading the data.
func wavTrailer(src io.ReaderAt, pos, end int64) error {
	buf := make([]byte, 32<<10)
	junk := 0
	for pos < end {
		p := buf[:min(int64(len(buf)), end-pos)]
		if _, err := io.ReadFull(io.NewSectionReader(src, pos, int64(len(p))), p); err != nil {
			return err
		}
		if junk += len(p) - bytes.Count(p, []byte{0}); junk > maxJunk {
			return errJunk
		}
		pos += int64(len(p))
	}
	return nil
}
