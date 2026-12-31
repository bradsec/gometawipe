package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"slices"
	"strings"
	"time"
)

// WebM and MKV files are nested elements. Cleaning turns an element into empty
// space of the same length, so the positions stored elsewhere stay valid.

const matroskaStart = "\x1a\x45\xdf\xa3"

const (
	mkvSegment  = 0x18538067
	mkvCluster  = 0x1f43b675
	mkvSeekHead = 0x114d9b74
	mkvInfo     = 0x1549a966
	mkvTracks   = 0x1654ae6b
	mkvCues     = 0x1c53bb6b
	mkvTags     = 0x1254c367
	mkvFiles    = 0x1941a469
	mkvChapters = 0x1043a770
	mkvVoid     = 0xec
)

var errMatroska = errors.New("invalid WebM or MKV structure")

type mkvElement struct {
	id               uint32
	start, body, end int64
	open             bool // the length is unknown
}

func mkvTop(id uint32) bool {
	switch id {
	case mkvSegment, mkvCluster, mkvSeekHead, mkvInfo, mkvTracks, mkvCues, mkvTags, mkvFiles, mkvChapters:
		return true
	}
	return false
}

func mkvNext(src io.ReaderAt, pos, limit int64) (mkvElement, error) {
	var h [12]byte
	p := h[:min(12, limit-pos)]
	e := mkvElement{start: pos}
	if _, err := src.ReadAt(p, pos); err != nil && !errors.Is(err, io.EOF) {
		return e, err
	}
	idWidth := bits.LeadingZeros8(p[0]) + 1
	if idWidth > 4 || len(p) <= idWidth {
		return e, errMatroska
	}
	for _, b := range p[:idWidth] {
		e.id = e.id<<8 | uint32(b)
	}
	n, width, open := mkvNumber(p[idWidth:])
	if width == 0 {
		return e, errMatroska
	}
	e.body = pos + int64(idWidth+width)
	e.end, e.open = limit, open
	if !open {
		if n > uint64(limit-e.body) {
			return e, io.ErrUnexpectedEOF
		}
		e.end = e.body + int64(n)
	}
	return e, nil
}

// mkvNumber reads a variable length number. All ones means unknown.
func mkvNumber(p []byte) (n uint64, width int, unknown bool) {
	if len(p) == 0 || p[0] == 0 {
		return 0, 0, false
	}
	width = bits.LeadingZeros8(p[0]) + 1
	if width > len(p) {
		return 0, 0, false
	}
	n = uint64(p[0]) & (1<<(8-width) - 1)
	for _, b := range p[1:width] {
		n = n<<8 | uint64(b)
	}
	return n, width, n == 1<<(7*width)-1
}

type matroska struct {
	*video
	src    io.ReaderAt
	tracks map[uint64]*stream
	uid    uint64
}

func (v *video) matroska(src io.ReaderAt, size int64) error {
	m := matroska{video: v, src: src, tracks: map[uint64]*stream{}}
	head, err := mkvNext(src, 0, size)
	if err != nil {
		return err
	}
	if head.open || head.end-head.body > 4096 {
		return errMatroska
	}
	format := ""
	err = m.each(head, func(e mkvElement) error {
		switch e.id {
		case 0x4282:
			p, err := m.read(e)
			switch string(bytes.TrimRight(p, "\x00")) {
			case "webm":
				format = "webm"
			case "matroska":
				format = "mkv"
			}
			return err
		case 0x4286, 0x42f7, 0x42f2, 0x42f3, 0x4287, 0x4285: // versions and limits
			return nil
		}
		return m.void(e)
	})
	if err != nil {
		return err
	}
	if format == "" {
		return ErrUnsupportedFormat
	}
	if v.report != nil {
		v.report.Format = format
	}
	if head.end >= size {
		return io.ErrUnexpectedEOF
	}
	segment, err := mkvNext(src, head.end, size)
	if err != nil {
		return err
	}
	if segment.id != mkvSegment {
		return errMatroska
	}
	clusters := false
	for pos := segment.body; pos < segment.end; {
		e, err := mkvNext(src, pos, segment.end)
		if err != nil {
			return err
		}
		if e.open && e.id != mkvCluster {
			return errMatroska
		}
		switch e.id {
		case mkvCluster:
			if len(m.tracks) == 0 {
				return errors.New("WebM or MKV without tracks before its media")
			}
			clusters = true
			if e.end, err = m.cluster(e); err != nil {
				return err
			}
		case mkvSeekHead:
			err = m.each(e, m.seek)
		case mkvInfo:
			err = m.each(e, m.info)
		case mkvTracks:
			err = m.each(e, m.track)
		case mkvCues:
		default:
			err = m.void(e)
		}
		if err != nil {
			return err
		}
		pos = e.end
	}
	if !clusters {
		return errors.New("no media in WebM or MKV")
	}
	if err := m.trailer(segment.end, size); err != nil {
		return err
	}
	if v.refused != nil {
		return v.refused
	}
	slices.SortFunc(v.patches, func(a, b videoPatch) int { return cmp.Compare(a.start, b.start) })
	return nil
}

// trailer clears what follows the segment, unless it is more media.
func (m *matroska) trailer(pos, size int64) error {
	start := pos
	for pos < size {
		e, err := mkvNext(m.src, pos, size)
		if err != nil {
			break
		}
		if e.id == 0x1a45dfa3 || mkvTop(e.id) {
			return errors.New("several files joined in one WebM or MKV are unsupported")
		}
		if e.id != mkvVoid || e.open {
			break
		}
		pos = e.end
	}
	if err := wavTrailer(m.src, pos, size); err != nil {
		return err
	}
	if start < size {
		m.zero(start, size)
	}
	return nil
}

func (m *matroska) each(parent mkvElement, visit func(mkvElement) error) error {
	for pos := parent.body; pos < parent.end; {
		e, err := mkvNext(m.src, pos, parent.end)
		if err != nil {
			return err
		}
		if m.boxes++; m.boxes > 250000 || e.open {
			return errMatroska
		}
		if err := visit(e); err != nil {
			return err
		}
		pos = e.end
	}
	return nil
}

func (m *matroska) read(e mkvElement) ([]byte, error) {
	if e.end-e.body > maxMovie {
		return nil, errors.New("WebM or MKV metadata too large")
	}
	return readRange(m.src, e.body, e.end-e.body)
}

func (m *matroska) number(e mkvElement) (uint64, error) {
	if e.end-e.body > 8 {
		return 0, errMatroska
	}
	p, err := m.read(e)
	n := numbers{p: p}
	return n.next(len(p)), err
}

// void reports an element and turns it into empty space.
func (m *matroska) void(e mkvElement) error {
	if m.report != nil {
		if err := m.describe(e); err != nil {
			return err
		}
	}
	if e.id == mkvVoid {
		m.zero(e.body, e.end)
		return nil
	}
	n := e.end - e.start
	text := string([]byte{mkvVoid, 0x80 | byte(n-2)})
	if n >= 9 {
		text = string(binary.BigEndian.AppendUint64([]byte{mkvVoid}, 1<<56|uint64(n-9)))
	}
	m.patch(videoPatch{start: e.start, end: e.start + int64(len(text)), text: text})
	m.zero(e.start+int64(len(text)), e.end)
	return nil
}

func (m *matroska) seek(e mkvElement) error {
	keep := false
	if e.id == 0x4dbb {
		err := m.each(e, func(e mkvElement) error {
			if e.id != 0x53ab {
				return nil
			}
			id, err := m.number(e)
			switch id {
			case mkvCluster, mkvSeekHead, mkvInfo, mkvTracks, mkvCues:
				keep = true
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	if keep {
		return nil
	}
	return m.void(e)
}

func (m *matroska) info(e mkvElement) error {
	switch e.id {
	case 0x2ad7b1, 0x4489: // time scale and duration
		return nil
	case 0x4d80, 0x5741: // required, so only the names of the programs go
		if m.report != nil {
			if err := m.describe(e); err != nil {
				return err
			}
		}
		m.zero(e.body, e.end)
		return nil
	}
	return m.void(e)
}

func (m *matroska) track(entry mkvElement) error {
	if entry.id != 0xae {
		return m.void(entry)
	}
	m.uid++
	var number uint64
	var codec string
	var private mkvElement
	encoded := false
	err := m.each(entry, func(e mkvElement) error {
		var err error
		switch e.id {
		case 0xd7:
			number, err = m.number(e)
		case 0x73c5: // a random number, which only the removed tags refer to
			var have []byte
			if have, err = m.read(e); err != nil {
				return err
			}
			if len(have) == 0 || len(have) > 8 || len(have) == 1 && m.uid > 255 {
				return errMatroska
			}
			want := make([]byte, len(have))
			for i, n := len(want)-1, m.uid; i >= 0; i, n = i-1, n>>8 {
				want[i] = byte(n)
			}
			if !bytes.Equal(have, want) {
				m.patch(videoPatch{start: e.body, end: e.end, text: string(want)})
			}
		case 0x86:
			var p []byte
			p, err = m.read(e)
			codec = string(bytes.TrimRight(p, "\x00"))
		case 0x63a2:
			private = e
		case 0x6d80:
			encoded = true
		case 0x83, 0xb9, 0x88, 0x55aa, 0x55ab, 0x55ac, 0x55ad, 0x55ae, 0x55af, 0x9c, 0x6de7, 0x6df8, 0x23e383, 0x234e7a,
			0x55ee, 0x41e4, 0x22b59c, 0x22b59d, 0x56aa, 0x56bb, 0xe0, 0xe1, 0xe2, 0x6fab, 0x23314f:
		default:
			return m.void(e)
		}
		return err
	})
	if err != nil {
		return err
	}
	if _, ok := m.tracks[number]; ok || number == 0 {
		return errMatroska
	}
	m.tracks[number] = nil
	kind := map[string]string{"V_MPEG4/ISO/AVC": "avcC", "V_MPEGH/ISO/HEVC": "hvcC", "V_AV1": "av1C"}[codec]
	if encoded || kind == "" && !slices.Contains([]string{"A_VORBIS", "V_THEORA", "A_FLAC"}, codec) {
		return nil
	}
	if private.end == 0 {
		if kind == "av1C" { // the configuration is optional
			m.tracks[number] = &stream{codec: kind}
			return nil
		}
		return errors.New("WebM or MKV track without its codec settings")
	}
	p, err := m.read(private)
	if err != nil {
		return err
	}
	switch codec {
	case "A_VORBIS":
		return m.xiph(p, private.body, "\x03vorbis")
	case "V_THEORA":
		return m.xiph(p, private.body, "\x81theora")
	case "A_FLAC":
		return m.flac(p, private.body)
	}
	m.tracks[number] = m.stream(videoBox{kind, private.start, private.body, private.end, p})
	return nil
}

// flac blanks the metadata blocks that can come with the settings of FLAC sound.
func (m *matroska) flac(p []byte, base int64) error {
	pos := 0
	if bytes.HasPrefix(p, []byte("fLaC")) {
		pos = 4
	}
	first := pos
	for final := false; !final; {
		if len(p)-pos < 4 {
			return errMatroska
		}
		kind, n := p[pos]&0x7f, int(p[pos+1])<<16|int(p[pos+2])<<8|int(p[pos+3])
		final = p[pos]&0x80 != 0
		start := pos + 4
		if n > len(p)-start {
			return errMatroska
		}
		if (pos == first) != (kind == 0) || kind == 0 && n != 34 || kind == 127 || kind == 3 && n%18 != 0 {
			return errMatroska
		}
		block := p[start : start+n]
		switch kind {
		case 0, 3: // stream information and seek table
		case 4:
			used, err := m.comments(block, base+int64(start))
			if err != nil {
				return err
			}
			m.zero(base+int64(start+used), base+int64(start+n))
		default:
			if kind != 1 {
				m.report.audioData("application data", block)
				m.patch(videoPatch{start: base + int64(pos), end: base + int64(pos) + 1, text: string([]byte{p[pos]&0x80 | 1})})
			}
			m.zero(base+int64(start), base+int64(start+n))
		}
		pos = start + n
	}
	m.zero(base+int64(pos), base+int64(len(p)))
	return nil
}

// xiph blanks the comments in the three headers that Vorbis and Theora start with.
func (m *matroska) xiph(p []byte, base int64, magic string) error {
	if len(p) < 3 || p[0] != 2 {
		return errMatroska
	}
	pos := 1
	var sizes [2]int
	for i := range sizes {
		for pos < len(p) {
			b := p[pos]
			pos++
			sizes[i] += int(b)
			if b != 255 {
				break
			}
		}
	}
	start := pos + sizes[0] + 7
	end := start - 7 + sizes[1]
	if start > end || end > len(p) || string(p[start-7:start]) != magic {
		return errMatroska
	}
	used, err := m.comments(p[start:end], base+int64(start))
	if err != nil {
		return err
	}
	if start += used; magic[0] == 3 && start < end {
		start++ // Vorbis ends its comments with a framing byte
	}
	m.zero(base+int64(start), base+int64(end))
	return nil
}

// comments fills the text of Vorbis comments with spaces, except a channel mask.
// It returns the length of the comments.
func (m *matroska) comments(p []byte, base int64) (int, error) {
	pos, before := 0, len(m.patches)
	number := func() (int, bool) {
		if len(p)-pos < 4 {
			return 0, false
		}
		n := binary.LittleEndian.Uint32(p[pos:])
		pos += 4
		return int(n), uint64(n) <= uint64(len(p)-pos)
	}
	field := func() bool {
		n, ok := number()
		if !ok {
			return false
		}
		text := p[pos : pos+n]
		if len(bytes.Trim(text, " ")) > 0 && !channelMask.Match(text) {
			m.patch(videoPatch{start: base + int64(pos), end: base + int64(pos+n), fill: ' '})
		}
		pos += n
		return true
	}
	if !field() {
		return 0, errMatroska
	}
	count, ok := number()
	if !ok {
		return 0, errMatroska
	}
	for range count {
		if !field() {
			return 0, errMatroska
		}
	}
	if len(m.patches) > before {
		m.report.vorbis(p)
	}
	return pos, nil
}

// cluster checks a run of media and returns where it ends.
func (m *matroska) cluster(c mkvElement) (int64, error) {
	for pos := c.body; pos < c.end; {
		e, err := mkvNext(m.src, pos, c.end)
		if err != nil {
			return 0, err
		}
		if c.open && mkvTop(e.id) {
			return pos, nil
		}
		if e.open {
			return 0, errMatroska
		}
		switch e.id {
		case 0xe7, 0xa7, 0xab, 0x5854: // time, position and sizes
		case 0xa3:
			err = m.block(e)
		case 0xa0:
			for at := e.body; at < e.end && err == nil; {
				var q mkvElement
				if q, err = mkvNext(m.src, at, e.end); err != nil {
					break
				}
				switch q.id {
				case 0xa1:
					err = m.block(q)
				case 0x75a1, 0x9b, 0xfb, 0x75a2, 0xa4, 0xfa:
				default:
					err = m.void(q)
				}
				at = q.end
			}
		default:
			err = m.void(e)
		}
		if err = cmp.Or(err, m.refused); err != nil {
			return 0, err
		}
		pos = e.end
	}
	return c.end, nil
}

// block looks for labels in one coded picture.
func (m *matroska) block(e mkvElement) error {
	p, err := readRange(m.src, e.body, min(12, e.end-e.body))
	if err != nil {
		return err
	}
	number, width, _ := mkvNumber(p)
	if width == 0 || len(p) < width+3 {
		return errMatroska
	}
	s, ok := m.tracks[number]
	if !ok {
		return errors.New("WebM or MKV media without a track")
	}
	if s == nil {
		return nil
	}
	if p[width+2]&6 != 0 {
		return errors.New("several pictures in one WebM or MKV block are unsupported")
	}
	start := e.body + int64(width) + 3
	if s.codec == "av1C" {
		return m.obus(m.src, start, e.end, 0)
	}
	return m.units(m.src, start, e.end, s)
}

// describe reports what an element says before it is removed.
func (m *matroska) describe(e mkvElement) error {
	switch e.id {
	case mkvTags:
		return m.each(e, m.tag)
	case mkvFiles:
		return m.each(e, func(e mkvElement) error {
			if e.id != 0x61a7 {
				return nil
			}
			return m.each(e, func(e mkvElement) error {
				if e.id != 0x466e {
					return nil
				}
				p, err := m.read(e)
				m.report.detail("Video attached file", preview(p))
				return err
			})
		})
	case 0xbf, 0x4dbb: // checksum and index entry
		return nil
	case mkvChapters:
		m.report.detail("Video chapters", "present")
		return nil
	}
	name := map[uint32]string{0x7ba9: "title", 0x4d80: "Software", 0x5741: "Software", 0x7384: "File name", 0x536e: "Track name", 0x258688: "Software", 0x4461: "CreateDate"}[e.id]
	if e.id == 0x73a4 || name == "" && e.end-e.body > maxMovie {
		return nil // a random number, or too large to be text
	}
	p, err := m.read(e)
	if err != nil {
		return err
	}
	switch {
	case e.id == 0x4461 && len(p) == 8:
		since := time.Duration(int64(binary.BigEndian.Uint64(p))) // nanoseconds
		m.report.detail("Video CreateDate", time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC).Add(since).Format(time.RFC3339))
	case name != "":
		m.report.detail("Video "+name, strings.TrimRight(preview(p), "\x00"))
	case len(bytes.Trim(p, "\x00")) > 0:
		m.report.markers(p)
		m.report.detail("Video private data", "present")
	}
	return nil
}

func (m *matroska) tag(e mkvElement) error {
	if e.id != 0x7373 {
		return nil
	}
	return m.each(e, func(e mkvElement) error {
		if e.id != 0x67c8 {
			return nil
		}
		var name, value string
		err := m.each(e, func(e mkvElement) error {
			if e.id != 0x45a3 && e.id != 0x4487 && e.id != 0x4485 {
				return nil
			}
			p, err := m.read(e)
			switch e.id {
			case 0x45a3:
				name = strings.ToUpper(preview(p))
			case 0x4487:
				m.report.markers(p)
				value = strings.TrimRight(preview(p), "\x00")
			case 0x4485:
				value = "present"
			}
			return err
		})
		switch {
		case err != nil:
			return err
		case name == "DURATION" || name == "BPS" || strings.HasPrefix(name, "NUMBER_OF_") || strings.HasPrefix(name, "_STATISTICS_"):
		case strings.HasPrefix(name, "LOCATION") || strings.HasSuffix(name, "ISO6709"):
			if strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
				m.report.GPS = true
				m.report.isoLocation(strings.TrimRight(value, "/"))
				return nil
			}
			m.report.detail("Video Place", value)
		default:
			m.report.detail("Video "+cmp.Or(audioLabels[name], name), value)
		}
		return nil
	})
}
