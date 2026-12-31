package gometawipe

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
)

// planAIFF returns the parts of the cleaned file and its length.
func planAIFF(src io.ReaderAt, size int64, report *Report) ([]audioPart, int64, error) {
	fail := func(err error) ([]audioPart, int64, error) { return nil, 0, err }
	be := binary.BigEndian
	head, err := readRange(src, 0, 12)
	if err != nil {
		return fail(err)
	}
	var parts []audioPart
	var format, sound bool
	chunks := 0
	for pos := int64(12); pos < size; {
		var kind string
		n := int64(-1)
		if size-pos >= 8 {
			h, err := readRange(src, pos, 8)
			if err != nil {
				return fail(err)
			}
			if printable(h[:4]) {
				kind, n = string(h[:4]), int64(be.Uint32(h[4:]))
			}
		}
		if n < 0 || n > size-pos-8 {
			if !format || !sound {
				return fail(io.ErrUnexpectedEOF)
			}
			if err := wavTrailer(src, pos, size); err != nil {
				return fail(err)
			}
			break
		}
		if chunks++; chunks > 250000 {
			return fail(errors.New("too many AIFF chunks"))
		}
		start := pos + 8
		pos = start + n + n&1
		switch kind {
		case "COMM", "FVER":
			if kind == "COMM" && (format || n < 18) || n > 1024 {
				return fail(errors.New("invalid AIFF format"))
			}
			format = format || kind == "COMM"
			body, err := readRange(src, start, n)
			if err != nil {
				return fail(err)
			}
			head = append(append(be.AppendUint32(append(head, kind...), uint32(n)), body...), make([]byte, n&1)...)
		case "SSND":
			if sound || n <= 8 {
				return fail(errors.New("invalid AIFF sound"))
			}
			sound = true
			h, err := readRange(src, start, 8)
			if err != nil {
				return fail(err)
			}
			// Players skip this many bytes before the first sample.
			skip := int64(be.Uint32(h))
			if skip >= n-8 || skip > maxJunk {
				return fail(errors.New("invalid AIFF sound"))
			}
			head = append(be.AppendUint32(append(head, kind...), uint32(n)), h...)
			head = append(head, make([]byte, skip)...)
			parts = append(parts, audioPart{head, start + 8 + skip, start + n})
			head = make([]byte, n&1)
		default:
			if report == nil {
				continue
			}
			body, err := readRange(src, start, min(n, maxMovie))
			if err != nil {
				return fail(err)
			}
			switch kind {
			case "NAME", "AUTH", "(c) ", "ANNO":
				name := map[string]string{"NAME": "title", "AUTH": "creator", "(c) ": "Copyright", "ANNO": "Comment"}[kind]
				report.markers(body)
				report.audioDetail(name, preview(body))
			case "COMT", "MARK", "INST", "MIDI":
				report.audioData("markers", body)
			case "PEAK": // as in WAV, but with the time stored in the other order
				if len(body) >= 8 {
					slices.Reverse(body[4:8])
				}
				report.riff(kind, body)
			default:
				report.riff(strings.ToValidUTF8(kind, ""), body)
			}
		}
	}
	if !format || !sound {
		return fail(io.ErrUnexpectedEOF)
	}
	parts = append(parts, audioPart{head: head})
	var total int64
	for _, p := range parts {
		total += int64(len(p.head)) + p.end - p.start
	}
	if total-8 > math.MaxUint32 {
		return fail(errors.New("the AIFF is larger than its format allows"))
	}
	be.PutUint32(parts[0].head[4:], uint32(total-8))
	return parts, total, nil
}
