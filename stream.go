package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strconv"
)

const (
	maxLabel   = 16 << 20 // bytes in one unit of labels
	maxPatches = 2 << 20  // hours of video with a label on every picture
)

var (
	errLabel   = errors.New("a label inside the video is too large to inspect")
	errPatches = errors.New("too many labels inside the video")
)

// patch adds a change unless there are too many. Every plan checks refused.
func (v *video) patch(p videoPatch) {
	if len(v.patches) >= maxPatches {
		v.refused = errPatches
		return
	}
	v.patches = append(v.patches, p)
}

// stream describes how a video track stores its coded units.
type stream struct {
	codec   string // "avcC", "hvcC" or "av1C"
	width   int    // bytes in each unit length
	profile byte
}

// stream reads a decoder configuration, which can hold labels of its own.
func (v *video) stream(b videoBox) *stream {
	p := b.data
	switch {
	case b.kind == "avcC" && len(p) >= 7:
		return &stream{b.kind, int(p[4]&3) + 1, p[1]}
	case b.kind == "hvcC" && len(p) >= 23:
		s := &stream{codec: b.kind, width: int(p[21]&3) + 1}
		pos := 23
		for range p[22] {
			if len(p)-pos < 3 {
				break
			}
			count := binary.BigEndian.Uint16(p[pos+1:])
			pos += 3
			for range count {
				if len(p)-pos < 2 {
					return s
				}
				n := int(binary.BigEndian.Uint16(p[pos:]))
				pos += 2
				if n > len(p)-pos {
					return s
				}
				if n > 2 && s.sei(p[pos]) {
					v.sei(p[pos+2:pos+n], b.body+int64(pos)+2, s)
				}
				pos += n
			}
		}
		return s
	case b.kind == "av1C" && len(p) >= 4:
		if err := v.obus(bytes.NewReader(p), 4, int64(len(p)), b.body); err != nil {
			v.refused = err
		}
		return &stream{codec: b.kind}
	}
	return nil
}

func (s *stream) sei(header byte) bool {
	if s.codec == "avcC" {
		return header&31 == 6
	}
	kind := header >> 1 & 63
	return kind == 39 || kind == 40
}

// labels finds text that encoders and generators write between the pictures.
// It runs after gaps, which checks that retained chunks lie inside the media
// and do not overlap. A damaged sample is left as it is.
func (v *video) labels(src io.ReaderAt) error {
	for _, c := range v.chunks {
		if !c.keep || c.stream == nil {
			continue
		}
		for pos, i := c.start, 0; pos < c.end; i += 4 {
			n := c.fixed
			if n == 0 {
				n = u32(c.sizes[i:])
			}
			var err error
			if c.stream.codec == "av1C" {
				err = v.obus(src, pos, pos+n, 0)
			} else {
				err = v.units(src, pos, pos+n, c.stream)
			}
			if err != nil {
				return err
			}
			pos += n
		}
	}
	return nil
}

func (v *video) units(src io.ReaderAt, pos, end int64, s *stream) error {
	head := 1
	if s.codec == "hvcC" {
		head = 2
	}
	var h [6]byte
	for end-pos > int64(s.width+head) {
		p := h[:s.width+head]
		if _, err := src.ReadAt(p, pos); err != nil {
			return err
		}
		var n int64
		for _, b := range p[:s.width] {
			n = n<<8 | int64(b)
		}
		pos += int64(s.width)
		if n > end-pos {
			return nil
		}
		if n > int64(head) && s.sei(p[s.width]) {
			if n > maxLabel {
				return errLabel
			}
			body := make([]byte, n-int64(head))
			if _, err := src.ReadAt(body, pos+int64(head)); err != nil {
				return err
			}
			v.sei(body, pos+int64(head), s)
		}
		pos += n
	}
	return nil
}

// sei blanks the user data messages in one supplemental information unit. It
// keeps timing, captions and HDR messages.
func (v *video) sei(raw []byte, base int64, s *stream) {
	// Encoders insert a 3 after two zeros. Decoders remove it before parsing.
	text, at := make([]byte, 0, len(raw)), make([]int, 0, len(raw))
	fixed := make([]bool, len(raw)) // bytes that keep the insertions valid
	zeros := 0
	for i, c := range raw {
		if zeros >= 2 && c == 3 {
			for j := i - 2; j < min(i+2, len(raw)); j++ {
				fixed[j] = true
			}
			zeros = 0
			continue
		}
		text, at = append(text, c), append(at, i)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	pos := 0
	number := func() int {
		n := 0
		for pos < len(text) {
			c := text[pos]
			pos++
			n += int(c)
			if c != 255 {
				return n
			}
		}
		return len(text) + 1
	}
	// The last byte marks the end of the unit.
	for pos < len(text)-1 {
		kind := number()
		n := number()
		if n > len(text)-pos {
			if kind != 5 {
				return
			}
			// Some hardware encoders cut this message short.
			n = max(0, len(text)-1-pos)
		}
		start := pos
		pos += n
		if n <= 0 || !s.private(kind, text[start:pos]) {
			continue
		}
		first := len(v.patches)
		for i := at[start]; i <= at[pos-1]; i++ {
			if fixed[i] {
				continue
			}
			if last := len(v.patches) - 1; last >= first && v.patches[last].end == base+int64(i) {
				v.patches[last].end++
			} else {
				v.patch(videoPatch{start: base + int64(i), end: base + int64(i) + 1, fill: 0xff})
			}
		}
		if blank(raw[at[start]:at[pos-1]+1], fixed[at[start]:]) {
			v.patches = v.patches[:first]
			continue
		}
		v.report.label(text[start:pos], kind == 5)
	}
}

func blank(p []byte, fixed []bool) bool {
	for i, c := range p {
		if c != 0xff && !fixed[i] {
			return false
		}
	}
	return true
}

var x264 = []byte("\xdc\x45\xe9\xbd\xe6\xd9\x48\xb7\x96\x2c\xd8\x20\xd9\x23\xee\xefx264 - core ")

func (s *stream) private(kind int, p []byte) bool {
	switch kind {
	case 4: // registered data, such as captions and HDR10+
		return aiLabel(p)
	case 5:
		// FFmpeg reads this version to decode files from old, faulty x264 builds.
		if rest, ok := bytes.CutPrefix(p, x264); ok && s.codec == "avcC" {
			digits := rest[:len(rest)-len(bytes.TrimLeft(rest, "0123456789"))]
			core, err := strconv.Atoi(string(digits))
			return err != nil || core >= 151 || core >= 34 && s.profile != 244
		}
		return true
	}
	return false
}

func aiLabel(p []byte) bool {
	return slices.ContainsFunc([]string{"c2pa", c2paUUID, "AIGC", "ContentProducer", "trainedAlgorithmicMedia", "kling-ai"}, func(s string) bool {
		return bytes.Contains(p, []byte(s))
	})
}

// obus turns private AV1 metadata into padding. It keeps HDR, scalability and
// time codes. base is the position of src in the file.
func (v *video) obus(src io.ReaderAt, pos, end, base int64) error {
	var h [10]byte
	for pos < end {
		p := h[:min(10, end-pos)]
		if _, err := src.ReadAt(p, pos); err != nil {
			return err
		}
		start, head := pos, 1+int(p[0]>>2&1)
		if p[0]&0x81 != 0 || head > len(p) {
			return nil
		}
		n := end - pos - int64(head)
		if p[0]&2 != 0 {
			size, width := binary.Uvarint(p[head:])
			if width <= 0 || size > uint64(n)-uint64(width) || width > int(n) {
				return nil
			}
			head += width
			n = int64(size)
		}
		pos += int64(head)
		if p[0]>>3&15 == 5 && n > 0 {
			if n > maxLabel {
				return errLabel
			}
			body := make([]byte, n)
			if _, err := src.ReadAt(body, pos); err != nil {
				return err
			}
			kind, width := binary.Uvarint(body)
			if width > 0 && (kind == 0 || kind > 5 || kind == 4 && aiLabel(body)) {
				v.patch(videoPatch{start: base + start, end: base + start + 1, fill: p[0]&0x87 | 15<<3})
				v.patch(videoPatch{start: base + pos, end: base + pos + n, fill: 0xff})
				v.report.label(body[width:], false)
			}
		}
		pos += n
	}
	return nil
}

// label reports text found inside a video stream. id says it starts with a UUID.
func (r *Report) label(p []byte, id bool) {
	if r == nil {
		return
	}
	if aiLabel(p) {
		r.C2PA = r.C2PA || bytes.Contains(p, []byte("c2pa")) || bytes.Contains(p, []byte(c2paUUID))
		r.markers(p)
	}
	if id && len(p) >= 16 {
		p = p[16:]
	}
	text, _, _ := bytes.Cut(p, []byte{0})
	before := len(r.Details)
	switch {
	case bytes.Contains(text, []byte("kling-ai")), bytes.Contains(text, []byte("AIGC")), bytes.Contains(text, []byte("ContentProducer")):
		r.detail("Video AIGC", preview(text))
	case bytes.HasPrefix(text, []byte("x264")), bytes.Contains(text, []byte("V265")), bytes.HasPrefix(text, []byte("x265")):
		r.detail("Video Software", preview(text))
	default:
		r.detail("Video stream note", preview(text))
	}
	if len(r.Details) == before {
		r.detail("Video stream data", "present")
	}
}
