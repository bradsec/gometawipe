package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
)

// HEIC and AVIF files hold numbered items: picture tiles, and metadata such as
// EXIF. Cleaning overwrites the metadata where it stands, so nothing moves and
// every offset in the file stays valid.

var errHEIF = errors.New("invalid HEIC or AVIF structure")

const (
	exifStart = "\x00\x00\x00\x06Exif\x00\x00" // offset of the TIFF header, then a prefix
	emptyTIFF = "MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00"
	emptyXMP  = `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`
)

type span struct{ start, end int }

type heifItem struct {
	kind, content string // content is the MIME type
	info          span   // names after the type
	parts         []span
	props         []int
	describes     []uint32
}

type heif struct {
	data, out []byte
	report    *Report
	items     map[uint32]*heifItem
	order     []uint32
	media     []span // bodies of mdat and idat
	idat      span
	props     []heifProp
	streams   video // finds labels inside the coded pictures
}

type heifProp struct {
	kind      string
	box       span
	body      int
	essential bool
	gain      bool // marks an Apple gain map
	stream    *stream
}

// heifFormat returns "heic", "avif" or "".
func heifFormat(data []byte) string {
	kind, body, _ := nextBox(data)
	if kind != "ftyp" || len(body) < 8 {
		return ""
	}
	format := ""
	for i := 0; i+4 <= len(body); i += 4 {
		if i == 4 {
			continue
		}
		switch string(body[i : i+4]) {
		case "avif", "avis":
			return "avif"
		case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "mif2", "miaf", "msf1":
			format = "heic"
		}
	}
	return format
}

func cleanHEIF(data []byte, report *Report) ([]byte, error) {
	h := &heif{data: data, out: bytes.Clone(data), report: report, items: map[uint32]*heifItem{}}
	h.streams.report = report
	var meta span
	end := 0
	var spare []heifProp
	for pos := 0; pos < len(data); {
		kind, body, rest := nextBox(data[pos:])
		if kind == "" {
			break // appended data, which is cut off below
		}
		next := len(data) - len(rest)
		b := heifProp{kind: kind, box: span{pos, next}, body: next - len(body)}
		switch kind {
		case "ftyp":
			if pos != 0 {
				return nil, errHEIF
			}
		case "meta":
			if meta.end != 0 {
				return nil, errHEIF
			}
			meta, end = span{b.body, next}, next
		case "mdat":
			h.media = append(h.media, span{b.body, next})
			end = next
		case "moov", "moof":
			return nil, errors.New("image sequences are unsupported")
		default:
			spare = append(spare, b)
		}
		pos = next
	}
	if meta.end == 0 {
		return nil, errHEIF
	}
	if err := h.meta(meta); err != nil {
		return nil, err
	}
	for _, b := range spare {
		h.drop(b)
	}
	if err := h.pictures(); err != nil {
		return nil, err
	}
	if tail := bytes.TrimRight(data[end:], "\x00"); len(tail) > 0 && report != nil && len(spare) == 0 {
		report.detail("Image appended data", "present")
	}
	if report != nil {
		// The rotation is a property of the picture. EXIF only repeats it.
		report.Orientation = 0
		for i, f := range report.Details {
			if name, ok := strings.CutPrefix(f.Name, "Video "); ok {
				report.Details[i].Name = "Image " + name
			}
		}
		return nil, nil
	}
	return h.out[:end], nil
}

// drop turns a box into empty space.
func (h *heif) drop(b heifProp) {
	body := h.data[b.body:b.box.end]
	if h.report != nil && len(bytes.Trim(body, "\x00")) > 0 {
		switch b.kind {
		case "mpvd":
			h.report.detail("Image motion video", "present")
		case "xml ", "bxml":
			if len(body) > 4 {
				h.report.xmp(body[4:])
			}
		case "jumb":
			h.report.observe("C2PA", h.data[b.box.start:b.box.end])
		case "uuid":
			h.report.videoTags(b.kind, body, 0)
		default:
			h.report.detail("Image private data", "present")
		}
	}
	copy(h.out[b.box.start+4:], "free")
	clear(h.out[b.body:b.box.end])
}

// boxes visits the boxes that fill a range.
func (h *heif) boxes(s span, visit func(heifProp) error) error {
	for s.start < s.end {
		kind, body, rest := nextBox(h.data[s.start:s.end])
		if kind == "" {
			return errHEIF
		}
		next := s.end - len(rest)
		if err := visit(heifProp{kind: kind, box: span{s.start, next}, body: next - len(body)}); err != nil {
			return err
		}
		s.start = next
	}
	return nil
}

func (h *heif) meta(s span) error {
	if s.end-s.start < 4 {
		return errHEIF
	}
	s.start += 4
	found := map[string]heifProp{}
	err := h.boxes(s, func(b heifProp) error {
		switch b.kind {
		case "hdlr", "pitm", "iloc", "iinf", "iref", "iprp", "idat", "grpl", "dinf":
			if _, ok := found[b.kind]; ok {
				return errHEIF
			}
			found[b.kind] = b
		case "ipro":
			return errors.New("protected images are unsupported")
		default:
			h.drop(b)
		}
		return nil
	})
	if err != nil {
		return err
	}
	b := found["hdlr"]
	if p := h.data[b.body:b.box.end]; len(p) < 24 || string(p[8:12]) != "pict" {
		return errHEIF
	}
	clear(h.out[b.body+24 : b.box.end])
	// A longer box can name an outside file.
	if b, ok := found["dinf"]; ok && b.box.end-b.body != 28 {
		h.drop(b)
	}
	if b, ok := found["idat"]; ok {
		h.idat = span{b.body, b.box.end}
		h.media = append(h.media, h.idat)
	}
	for _, step := range []struct {
		kind string
		read func(heifProp) error
	}{{"iinf", h.infos}, {"iloc", h.locations}, {"iref", h.references}, {"iprp", h.properties}} {
		b, ok := found[step.kind]
		if !ok {
			if step.kind == "iref" {
				continue
			}
			return errHEIF
		}
		if err := step.read(b); err != nil {
			return err
		}
	}
	return nil
}

// numbers reads big-endian integers. It sets bad when the data ends early.
type numbers struct {
	p   []byte
	bad bool
}

func (n *numbers) next(width int) uint64 {
	if len(n.p) < width {
		n.p, n.bad = nil, true
		return 0
	}
	var v uint64
	for _, b := range n.p[:width] {
		v = v<<8 | uint64(b)
	}
	n.p = n.p[width:]
	return v
}

// wide returns the width of a number that grew in later versions of a box.
func wide(yes bool) int {
	if yes {
		return 4
	}
	return 2
}

func (h *heif) infos(b heifProp) error {
	n := numbers{p: h.data[b.body:b.box.end]}
	version := n.next(4) >> 24
	n.next(wide(version > 0))
	if n.bad {
		return errHEIF
	}
	return h.boxes(span{b.box.end - len(n.p), b.box.end}, func(b heifProp) error {
		n := numbers{p: h.data[b.body:b.box.end]}
		version := n.next(4) >> 24
		if b.kind != "infe" || version != 2 && version != 3 {
			return errHEIF
		}
		id := uint32(n.next(wide(version == 3)))
		protected := n.next(2)
		kind := binary.BigEndian.AppendUint32(nil, uint32(n.next(4)))
		if n.bad || protected != 0 || h.items[id] != nil {
			return errHEIF
		}
		item := &heifItem{kind: string(kind), info: span{b.box.end - len(n.p), b.box.end}}
		h.items[id] = item
		h.order = append(h.order, id)
		clear(h.out[item.info.start:item.info.end])
		if item.kind == "mime" {
			_, rest, _ := bytes.Cut(n.p, []byte{0})
			content, _, _ := bytes.Cut(rest, []byte{0})
			item.content = string(content)
			if item.content == "application/rdf+xml" && len(n.p) >= len(content)+2 {
				copy(h.out[item.info.start+1:], content)
			}
		}
		return nil
	})
}

func (h *heif) locations(b heifProp) error {
	n := numbers{p: h.data[b.body:b.box.end]}
	version := n.next(4) >> 24
	sizes := n.next(2)
	offset, length, base, index := int(sizes>>12), int(sizes>>8&15), int(sizes>>4&15), int(sizes&15)
	if version > 2 || offset != 4 && offset != 8 || length != 4 && length != 8 || base != 0 && base != 4 && base != 8 {
		return errHEIF
	}
	if version == 0 {
		index = 0
	}
	if index != 0 && index != 4 && index != 8 {
		return errHEIF
	}
	for range n.next(wide(version == 2)) {
		id := uint32(n.next(wide(version == 2)))
		method := uint64(0)
		if version > 0 {
			method = n.next(2) & 15
		}
		source := n.next(2)
		start := n.next(base)
		count := n.next(2)
		item := h.items[id]
		if n.bad || method > 1 || source != 0 || item == nil || item.parts != nil {
			return errHEIF
		}
		area := span{0, len(h.data)}
		if method == 1 {
			area = h.idat
		}
		for range count {
			n.next(index)
			at, size := n.next(offset), n.next(length)
			room := uint64(area.end - area.start)
			if n.bad || start > room || at > room-start || size > room-start-at || size == 0 {
				return errHEIF
			}
			from := area.start + int(start+at)
			item.parts = append(item.parts, span{from, from + int(size)})
		}
	}
	if n.bad {
		return errHEIF
	}
	return nil
}

func (h *heif) references(b heifProp) error {
	if b.box.end-b.body < 4 {
		return errHEIF
	}
	width := wide(h.data[b.body] > 0)
	return h.boxes(span{b.body + 4, b.box.end}, func(b heifProp) error {
		n := numbers{p: h.data[b.body:b.box.end]}
		item := h.items[uint32(n.next(width))]
		for range n.next(2) {
			to := uint32(n.next(width))
			if b.kind == "cdsc" && item != nil && !n.bad {
				item.describes = append(item.describes, to)
			}
		}
		if n.bad {
			return errHEIF
		}
		return nil
	})
}

func (h *heif) properties(b heifProp) error {
	err := h.boxes(span{b.body, b.box.end}, func(b heifProp) error {
		switch b.kind {
		case "ipco":
			if h.props != nil {
				return errHEIF
			}
			return h.boxes(span{b.body, b.box.end}, func(b heifProp) error {
				h.props = append(h.props, b)
				return nil
			})
		case "ipma":
			return h.associations(b)
		}
		h.drop(b)
		return nil
	})
	if err != nil {
		return err
	}
	for i := range h.props {
		if err := h.property(&h.props[i]); err != nil {
			return err
		}
	}
	return nil
}

func (h *heif) associations(b heifProp) error {
	n := numbers{p: h.data[b.body:b.box.end]}
	head := n.next(4)
	width := 1 + int(head&1)
	for range n.next(4) {
		item := h.items[uint32(n.next(wide(head>>24 > 0)))]
		for range n.next(1) {
			v := int(n.next(width))
			mark := 1 << (8*width - 1)
			i := v&^mark - 1
			if n.bad || i >= len(h.props) || item == nil {
				return errHEIF
			}
			if i < 0 {
				continue
			}
			item.props = append(item.props, i)
			h.props[i].essential = h.props[i].essential || v&mark != 0
		}
		if n.bad {
			return errHEIF
		}
	}
	return nil
}

func (h *heif) property(b *heifProp) error {
	body := h.data[b.body:b.box.end]
	switch b.kind {
	case "auxC":
		b.gain = bytes.Contains(body, []byte(appleGainMap))
		return nil
	case "ispe", "pixi", "irot", "imir", "clap", "pasp", "clli", "mdcv", "cclv", "amve", "rloc", "lsel",
		"a1op", "a1lx", "tols", "cmin", "cmex", "ndwt", "reve":
		return nil
	case "hvcC", "av1C":
		b.stream = h.streams.stream(videoBox{b.kind, int64(b.box.start), int64(b.body), int64(b.box.end), body})
		if b.stream == nil {
			return errHEIF
		}
		return nil
	case "colr":
		if len(body) < 4 {
			return errHEIF
		}
		if kind := string(body[:4]); kind != "prof" && kind != "rICC" {
			return nil
		}
		if icc := h.profile(body[4:]); icc != nil {
			p := h.out[b.body+4 : b.box.end]
			clear(p)
			copy(p, icc)
			binary.BigEndian.PutUint32(p, uint32(len(p))) // the padding belongs to the profile
			return nil
		}
	}
	if b.essential {
		return errors.New("unsupported HEIC or AVIF property")
	}
	h.drop(*b)
	return nil
}

// profile returns a generic profile that fits in place of an embedded one.
func (h *heif) profile(p []byte) []byte {
	name := identifyICC(p)
	h.report.profile(name)
	if len(p) < 20 || string(p[16:20]) != "RGB " {
		return nil
	}
	for _, s := range colorSpaces {
		if s.name == name || name == profileOther && s.name == profileSRGB {
			s.description = cmp.Or(s.description, s.name)
			if icc := s.icc(); len(icc) <= len(p) {
				return icc
			}
		}
	}
	return nil
}

// pictures keeps the coded pictures and overwrites everything around them.
func (h *heif) pictures() error {
	var keep, wipe []span
	gain := map[uint32]bool{}
	total := 0
	for _, id := range h.order {
		item := h.items[id]
		for _, i := range item.props {
			if h.props[i].gain {
				gain[id] = true
			}
		}
		switch item.kind {
		case "hvc1", "av01", "grid", "iovl", "iden", "tmap":
			keep = append(keep, item.parts...)
			for _, p := range item.parts {
				total += p.end - p.start
			}
		case "Exif", "mime", "uri ":
			wipe = append(wipe, item.parts...)
			for _, p := range item.parts {
				total += p.end - p.start
			}
		default:
			return errors.New("unsupported HEIC or AVIF item")
		}
		if h.report != nil && (gain[id] || item.kind == "tmap") {
			h.report.GainMap = true
		}
	}
	if len(keep) == 0 {
		return errors.New("no picture in HEIC or AVIF")
	}
	// Pictures may share data, but not enough to make scanning slow.
	if total > 2*len(h.data) {
		return errHEIF
	}
	byStart := func(a, b span) int { return cmp.Compare(a.start, b.start) }
	keep, wipe = slices.Clone(keep), slices.Clone(wipe)
	slices.SortFunc(keep, byStart)
	slices.SortFunc(wipe, byStart)
	slices.SortFunc(h.media, byStart)
	if !within(keep, h.media) || !within(wipe, h.media) || overlap(keep, wipe) {
		return errHEIF
	}
	for _, m := range h.media {
		clear(h.out[m.start:m.end])
	}
	at := 0
	for _, p := range keep {
		if p.start = max(p.start, at); p.end > p.start {
			copy(h.out[p.start:p.end], h.data[p.start:])
			at = p.end
		}
	}
	for _, id := range h.order {
		item := h.items[id]
		if slices.Contains([]string{"Exif", "mime", "uri "}, item.kind) {
			h.metadata(item, gain)
		} else if err := h.labels(item); err != nil {
			return err
		}
	}
	if h.streams.refused != nil {
		return h.streams.refused
	}
	slices.SortFunc(h.streams.patches, func(a, b videoPatch) int { return cmp.Compare(a.start, b.start) })
	h.streams.apply(h.out, 0)
	return nil
}

func within(parts, areas []span) bool {
	for _, p := range parts {
		for len(areas) > 0 && p.start >= areas[0].end {
			areas = areas[1:]
		}
		if len(areas) == 0 || p.start < areas[0].start || p.end > areas[0].end {
			return false
		}
	}
	return true
}

// overlap compares two sorted lists.
func overlap(a, b []span) bool {
	ends := [2]int{}
	for len(a) > 0 || len(b) > 0 {
		side, list := 0, &a
		if len(a) == 0 || len(b) > 0 && b[0].start < a[0].start {
			side, list = 1, &b
		}
		p := (*list)[0]
		if p.start < ends[1-side] {
			return true
		}
		ends[side] = max(ends[side], p.end)
		*list = (*list)[1:]
	}
	return false
}

// metadata reports an item, then writes what viewers need in its place.
func (h *heif) metadata(item *heifItem, gain map[uint32]bool) {
	var p []byte
	for _, s := range item.parts {
		p = append(p, h.data[s.start:s.end]...)
	}
	fill, text := byte(0), ""
	switch {
	case item.kind == "Exif":
		var tiff []byte
		if len(p) >= 4 {
			if at := uint64(binary.BigEndian.Uint32(p)); at <= uint64(len(p)-4) {
				tiff = p[4+at:]
			}
		}
		text = exifStart + emptyTIFF
		if values, ok := appleHDR(tiff); ok && len(gain) > 0 {
			text = exifStart + string(hdrEXIF(1, values))
		} else if bytes.Equal(bytes.TrimRight(p, "\x00"), []byte(strings.TrimRight(text, "\x00"))) {
			break
		}
		if h.report != nil {
			h.report.exif(tiff)
		}
	case item.content == "application/rdf+xml":
		fill, text = ' ', emptyXMP
		if slices.ContainsFunc(item.describes, func(id uint32) bool { return gain[id] }) {
			if version := xmpNumber(p, "HDRGainMapVersion"); version != "" {
				text = gainXMP("", version, xmpNumber(p, "HDRGainMapHeadroom"))
				break
			}
		}
		if h.report != nil && string(bytes.TrimRight(p, " ")) != text {
			h.report.xmp(p)
		}
	case h.report != nil && len(bytes.Trim(p, "\x00")) > 0:
		h.report.detail("Image private data", "present")
		if _, body, _ := nextBox(p); body != nil && string(p[4:8]) == "jumb" {
			h.report.observe("C2PA", p)
		}
	}
	if len(text) > len(p) {
		text = ""
	}
	for _, s := range item.parts {
		out := h.out[s.start:s.end]
		n := copy(out, text)
		text = text[n:]
		for i := range out[n:] {
			out[n+i] = fill
		}
	}
}

// labels finds encoder and generator notes inside a coded picture.
func (h *heif) labels(item *heifItem) error {
	var s *stream
	for _, i := range item.props {
		if s = h.props[i].stream; s != nil {
			break
		}
	}
	if s == nil || len(item.parts) == 0 {
		return nil
	}
	// A picture can be stored in pieces, so read it as one and move the patches after.
	v := &h.streams
	before, data := len(v.patches), h.data[item.parts[0].start:item.parts[0].end]
	if len(item.parts) > 1 {
		data = nil
		for _, p := range item.parts {
			data = append(data, h.data[p.start:p.end]...)
		}
	}
	src, size := bytes.NewReader(data), int64(len(data))
	var err error
	if s.codec == "av1C" {
		err = v.obus(src, 0, size, 0)
	} else {
		err = v.units(src, 0, size, s)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	found := slices.Clone(v.patches[before:])
	v.patches = v.patches[:before]
	// Patches are in order and do not overlap, so one pass over the pieces is enough.
	parts, at := item.parts, int64(0) // at is where the first piece starts in data
	for _, patch := range found {
		for patch.start < patch.end {
			next := at + int64(parts[0].end-parts[0].start)
			if patch.start >= next {
				parts, at = parts[1:], next
				continue
			}
			end, move := min(patch.end, next), int64(parts[0].start)-at
			v.patch(videoPatch{start: patch.start + move, end: end + move, fill: patch.fill})
			patch.start = end
		}
	}
	return nil
}
