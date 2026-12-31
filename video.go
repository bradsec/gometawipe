package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxMovie = 64 << 20

type videoBox struct {
	kind             string
	start, body, end int64
	data             []byte
}

type videoPatch struct {
	start, end int64
	text       string // replaces the bytes, instead of fill
	fill       byte
}

type mediaRange struct {
	start, end int64
	keep       bool
	stream     *stream // nil when the samples hold no readable labels
	fixed      int64
	sizes      []byte // one entry per sample unless fixed is set
}

type video struct {
	report        *Report
	patches       []videoPatch
	media, chunks []mediaRange
	boxes         int
	hasVideo      bool
	hasSound      bool
	soundOnly     bool // the file type promises no moving picture
	movieScale    int64
	dropped       int
	refused       error // a problem found where no error can be returned
}

func videoStart(kind string) bool {
	switch kind {
	case "ftyp", "moov", "mdat", "wide", "free":
		return true
	}
	return false
}

// DetectVideo inspects a MOV, MP4 or M4A without loading its media samples.
func DetectVideo(src io.ReaderAt, size int64) (Report, error) {
	r := Report{PixelVerdict: "unknown"}
	v := video{report: &r}
	if err := v.plan(src, size); err != nil {
		return Report{}, err
	}
	return r, nil
}

// VerifyVideo checks whether another cleaning pass would change the video.
func VerifyVideo(src io.ReaderAt, size int64) error {
	v := video{}
	if err := v.plan(src, size); err != nil {
		return err
	}
	// A final sample can extend beyond the last patch.
	var last [1]byte
	if _, err := src.ReadAt(last[:], size-1); err != nil {
		return err
	}
	// The plan holds a replacement or fill only where the bytes differ from it.
	// Only zero ranges need comparing.
	buf := make([]byte, 256<<10)
	for _, p := range v.patches {
		if p.text != "" || p.fill != 0 {
			return errMetadata
		}
		for pos := p.start; pos < p.end; {
			block := buf[:min(int64(len(buf)), p.end-pos)]
			if _, err := src.ReadAt(block, pos); err != nil {
				return err
			}
			for _, b := range block {
				if b != 0 {
					return errMetadata
				}
			}
			pos += int64(len(block))
		}
	}
	return nil
}

// StreamVideo copies a MOV, MP4 or M4A to dst without changing its length or
// sample offsets. It validates the movie before writing. src must stay
// unchanged throughout the copy.
func StreamVideo(dst io.Writer, src io.ReaderAt, size int64) error {
	v := video{}
	if err := v.plan(src, size); err != nil {
		return err
	}
	buf := make([]byte, 32<<10)
	for pos := int64(0); pos < size; {
		block := buf[:min(int64(len(buf)), size-pos)]
		if _, err := src.ReadAt(block, pos); err != nil {
			return err
		}
		v.apply(block, pos)
		n, err := dst.Write(block)
		if err != nil {
			return err
		}
		if n != len(block) {
			return io.ErrShortWrite
		}
		pos += int64(n)
	}
	return nil
}

// A patch may span several output buffers.
func (v *video) apply(block []byte, pos int64) {
	end := pos + int64(len(block))
	for len(v.patches) > 0 {
		p := v.patches[0]
		if p.start >= end {
			return
		}
		start := max(pos, p.start)
		q := block[start-pos : min(p.end, end)-pos]
		if p.text != "" {
			copy(q, p.text[start-p.start:])
		} else {
			for i := range q {
				q[i] = p.fill
			}
		}
		if p.end > end {
			return
		}
		v.patches = v.patches[1:]
	}
}

func cleanVideo(data []byte, r *Report) ([]byte, error) {
	v := video{report: r}
	if err := v.plan(bytes.NewReader(data), int64(len(data))); err != nil {
		return nil, err
	}
	if r != nil {
		return nil, nil
	}
	out := bytes.Clone(data)
	v.apply(out, 0)
	return out, nil
}

func (v *video) zero(start, end int64) {
	if start >= end {
		return
	}
	if n := len(v.patches); n > 0 && v.patches[n-1].end == start && v.patches[n-1].text == "" && v.patches[n-1].fill == 0 {
		v.patches[n-1].end = end
		return
	}
	v.patch(videoPatch{start: start, end: end})
}

func (v *video) drop(b videoBox) {
	if b.kind != "free" && b.kind != "wide" && b.kind != "skip" {
		v.patches = append(v.patches, videoPatch{start: b.start + 4, end: b.start + 8, text: "free"})
	}
	v.zero(b.body, b.end)
}

func topBox(src io.ReaderAt, pos, size int64) (videoBox, error) {
	var h [16]byte
	var b videoBox
	if size-pos < 8 {
		return b, errors.New("trailing bytes after video boxes")
	}
	if _, err := src.ReadAt(h[:8], pos); err != nil {
		return b, err
	}
	if pos == 0 {
		prefix := bytes.TrimSpace(bytes.TrimPrefix(h[:4], []byte("\ufeff")))
		if !videoStart(string(h[4:8])) || bytes.HasPrefix(prefix, []byte("<")) || bytes.HasPrefix(h[:], []byte{0xff, 0xd8}) {
			return b, ErrUnsupportedFormat
		}
	}
	n := int64(binary.BigEndian.Uint32(h[:]))
	header := int64(8)
	switch n {
	case 0:
		n = size - pos
	case 1:
		if size-pos < 16 {
			return b, io.ErrUnexpectedEOF
		}
		if _, err := src.ReadAt(h[8:], pos+8); err != nil {
			return b, err
		}
		n = int64(binary.BigEndian.Uint64(h[8:]))
		header = 16
	}
	if n < header || n > size-pos {
		return b, errors.New("invalid video box size")
	}
	return videoBox{string(h[4:8]), pos, pos + header, pos + n, nil}, nil
}

func (v *video) plan(src io.ReaderAt, size int64) error {
	if size < 8 {
		return ErrUnsupportedFormat
	}
	if magic, err := readRange(src, 0, 4); err != nil {
		return err
	} else if string(magic) == matroskaStart {
		return v.matroska(src, size)
	}
	var movie videoBox
	var ftyp bool
	if v.report != nil {
		v.report.Format = "mov"
	}
	format := "mov"
	for pos := int64(0); pos < size; {
		b, err := topBox(src, pos, size)
		if err != nil {
			return err
		}
		v.boxes++
		if v.boxes > 250000 {
			return errors.New("too many video boxes")
		}
		n := b.end - b.body
		if b.kind == "moov" || b.kind == "ftyp" {
			if n > maxMovie || b.kind == "ftyp" && n > 4096 {
				return fmt.Errorf("%s box too large", b.kind)
			}
			b.data = make([]byte, n)
			if _, err := src.ReadAt(b.data, b.body); err != nil {
				return err
			}
		}
		switch b.kind {
		case "ftyp":
			if ftyp {
				return errors.New("duplicate ftyp")
			}
			ftyp = true
			format, err = videoFormat(b.data)
			if err != nil {
				return err
			}
			v.soundOnly = format == "m4a"
		case "moov":
			if movie.kind != "" {
				return errors.New("duplicate moov")
			}
			movie = b
		case "mdat":
			v.media = append(v.media, mediaRange{start: b.body, end: b.end})
		case "moof", "mvex", "cmov", "sinf", "pssh", "trak", "encv", "enca":
			return unsupportedBox(b.kind)
		default:
			if v.report != nil && n <= maxMovie && (b.kind == "meta" || b.kind == "udta" || b.kind == "uuid" || b.kind == "XMP_" || b.kind == "XMP ") {
				b.data = make([]byte, n)
				if _, err := src.ReadAt(b.data, b.body); err != nil {
					return err
				}
				v.report.videoTags(b.kind, b.data, 0)
			}
			v.drop(b)
		}
		pos = b.end
	}
	if movie.kind != "" {
		if err := v.walk(movie, nil); err != nil {
			return err
		}
	}
	if !v.hasVideo {
		if !v.hasSound || format == "mov" {
			return errors.New("no video track in movie")
		}
		format = "m4a"
	}
	if v.report != nil {
		v.report.Format = format
		if v.dropped > 0 {
			v.report.detail("Video data tracks", strconv.Itoa(v.dropped))
		}
		if format == "m4a" {
			for i, f := range v.report.Details {
				if name, ok := strings.CutPrefix(f.Name, "Video "); ok {
					v.report.Details[i].Name = "Audio " + name
				}
			}
		}
	}
	if err := v.gaps(); err != nil {
		return err
	}
	if err := v.labels(src); err != nil {
		return err
	}
	if v.refused != nil {
		return v.refused
	}
	slices.SortFunc(v.patches, func(a, b videoPatch) int { return cmp.Compare(a.start, b.start) })
	return nil
}

func videoFormat(p []byte) (string, error) {
	if len(p) < 8 || len(p)%4 != 0 {
		return "", ErrUnsupportedFormat
	}
	format := ""
	for i := 0; i < len(p); i += 4 {
		if i == 4 {
			continue
		}
		switch string(p[i : i+4]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1", "avif", "avis", "miaf", "mif2":
			return "", ErrUnsupportedFormat
		case "M4A ", "M4B ", "M4P ":
			if i == 0 {
				return "m4a", nil
			}
		case "qt  ":
			if format == "" {
				format = "mov"
			}
		case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso7", "iso8", "iso9",
			"mp41", "mp42", "avc1", "M4V ", "M4VH", "M4VP", "hvc1", "hev1", "av01", "3gp4", "3gp5", "3gp6", "3g2a", "F4V ":
			if format == "" {
				format = "mp4"
			}
		}
	}
	if format == "" {
		return "", ErrUnsupportedFormat
	}
	return format, nil
}

func unsupportedBox(k string) error {
	switch k {
	case "moof", "mvex":
		return errors.New("fragmented MP4 and MOV files are unsupported")
	case "cmov":
		return errors.New("compressed movie headers are unsupported")
	case "moov", "mdat", "trak":
		return fmt.Errorf("unexpected nested %s", k)
	}
	return fmt.Errorf("encrypted files are unsupported (%s)", k)
}

// children uses absolute offsets even when the movie follows a multi-gigabyte mdat.
func (v *video) children(b videoBox, skip int, visit func(videoBox) error) error {
	if skip > len(b.data) {
		return fmt.Errorf("short %s box", b.kind)
	}
	p := b.data[skip:]
	for len(p) > 0 {
		if len(p) == 4 && binary.BigEndian.Uint32(p) == 0 && skip == 78 {
			break
		}
		kind, data, rest := nextBox(p)
		if kind == "" {
			return fmt.Errorf("invalid box in %s", b.kind)
		}
		v.boxes++
		if v.boxes > 250000 {
			return errors.New("too many video boxes")
		}
		end := b.end - int64(len(rest))
		child := videoBox{kind, b.end - int64(len(p)), end - int64(len(data)), end, data}
		switch kind {
		case "moov", "mdat", "mvex", "moof", "cmov", "sinf", "pssh", "encv", "enca":
			return unsupportedBox(kind)
		}
		if err := visit(child); err != nil {
			return err
		}
		p = rest
	}
	return nil
}

type videoTrack struct {
	kind   string
	tables map[string]videoBox
	groups []videoBox
	// The stream of each sample description, in order.
	streams []*stream
}

func (v *video) walk(parent videoBox, t *videoTrack) error {
	var required string
	switch parent.kind {
	case "moov":
		required = "mvhd"
	case "trak":
		required = "tkhd"
	case "mdia":
		required = "mdhd"
	}
	var header, container bool
	var tracks []videoBox
	err := v.children(parent, 0, func(b videoBox) error {
		if b.kind == required {
			if header {
				return fmt.Errorf("duplicate %s", required)
			}
			header = true
		}
		key := parent.kind + "/" + b.kind
		if b.kind == "trak" && parent.kind != "moov" {
			return unsupportedBox("trak")
		}
		switch key {
		case "moov/trak":
			tracks = append(tracks, b)
			return nil
		case "moov/mvhd", "trak/tkhd", "mdia/mdhd":
			if err := v.times(b); err != nil {
				return err
			}
			if b.kind == "mvhd" {
				v.movieScale = u32(b.data[12+8*int(b.data[0]):])
			}
			if b.kind == "mdhd" {
				t.tables[b.kind] = b
			}
			return nil
		case "trak/mdia", "mdia/minf", "minf/stbl":
			if container {
				return fmt.Errorf("duplicate %s", b.kind)
			}
			container = true
			return v.walk(b, t)
		case "trak/edts", "trak/tapt", "minf/dinf":
			return v.walk(b, t)
		case "tapt/clef", "tapt/prof", "tapt/enof", "minf/vmhd", "minf/smhd":
			return nil
		case "mdia/hdlr", "minf/hdlr":
			if len(b.data) < 24 {
				return errors.New("short video handler")
			}
			if parent.kind == "mdia" {
				if t.kind != "" {
					return errors.New("duplicate media handler")
				}
				t.kind = string(b.data[8:12])
			}
			v.zero(b.body+24, b.end)
			return nil
		case "stbl/sgpd", "stbl/sbgp":
			t.groups = append(t.groups, b)
			return nil
		case "edts/elst", "dinf/dref", "stbl/stsd", "stbl/stts", "stbl/ctts", "stbl/cslg", "stbl/stss",
			"stbl/sdtp", "stbl/stsc", "stbl/stsz", "stbl/stco", "stbl/co64":
			if _, ok := t.tables[b.kind]; ok {
				return fmt.Errorf("duplicate %s", b.kind)
			}
			t.tables[b.kind] = b
			return nil
		}
		switch b.kind {
		case "mdia", "minf", "stbl", "dinf", "mvhd", "tkhd", "mdhd":
			return fmt.Errorf("unexpected %s inside %s", b.kind, parent.kind)
		}
		if v.report != nil {
			v.report.videoTags(b.kind, b.data, 0)
		}
		v.drop(b)
		return nil
	})
	if err == nil && required != "" && !header {
		return fmt.Errorf("missing %s", required)
	}
	if err != nil {
		return err
	}
	// Read the movie timescale and reject mvex before interpreting track tables.
	for _, b := range tracks {
		if err := v.track(b); err != nil {
			return err
		}
	}
	return nil
}

func (v *video) track(b videoBox) error {
	track := videoTrack{tables: make(map[string]videoBox)}
	before := len(v.patches)
	if err := v.walk(b, &track); err != nil {
		return err
	}
	picture := track.kind == "vide"
	if picture && v.soundOnly {
		// Audiobooks and podcasts store chapter pictures as a video track.
		if !track.artwork() {
			return errors.New("audio files with a video track are unsupported")
		}
		picture = false
	}
	keep := picture || track.kind == "soun"
	if err := v.samples(&track, keep); err != nil {
		return err
	}
	if keep && v.report != nil && !v.report.HiddenVideo {
		hidden, err := track.hidden(v.movieScale)
		if err != nil {
			return err
		}
		v.report.HiddenVideo = hidden
	}
	if !keep {
		v.patches = v.patches[:before]
		v.drop(b)
		v.dropped++
	}
	v.hasVideo = v.hasVideo || picture
	v.hasSound = v.hasSound || track.kind == "soun"
	return nil
}

// artwork reports whether every sample description is a still picture.
func (t *videoTrack) artwork() bool {
	p := t.tables["stsd"].data
	if len(p) < 16 {
		return false
	}
	for p = p[8:]; len(p) > 0; {
		kind, _, rest := nextBox(p)
		if kind != "jpeg" && kind != "png " {
			return false
		}
		p = rest
	}
	return true
}

func (v *video) times(b videoBox) error {
	p := b.data
	if len(p) < 12 || p[0] > 1 {
		return fmt.Errorf("invalid %s timestamps", b.kind)
	}
	width := 4 + 4*int(p[0])
	minimum := 24
	switch b.kind {
	case "mvhd":
		minimum = 100
	case "tkhd":
		minimum = 84
	}
	if len(p) < minimum+12*int(p[0]) {
		return fmt.Errorf("short %s header", b.kind)
	}
	if v.report != nil {
		for i, label := range []string{"CreateDate", "ModifyDate"} {
			q := p[4+i*width:]
			n := uint64(binary.BigEndian.Uint32(q))
			if width == 8 {
				n = binary.BigEndian.Uint64(q)
			}
			if n != 0 && n <= math.MaxInt64 {
				v.report.detail("Video "+label, time.Unix(int64(n)-2082844800, 0).UTC().Format(time.RFC3339))
			}
		}
	}
	v.zero(b.body+4, b.body+int64(4+2*width))
	return nil
}

var errTables = errors.New("inconsistent video sample tables")

func u32(p []byte) int64 { return int64(binary.BigEndian.Uint32(p)) }

func tableRows(b videoBox, width int) ([]byte, error) {
	p := b.data
	if len(p) < 8 || (p[0] != 0 && (b.kind != "ctts" || p[0] != 1)) || int64(len(p)-8) != u32(p[4:])*int64(width) {
		return nil, fmt.Errorf("%w: invalid %s count", errTables, b.kind)
	}
	return p[8:], nil
}

func (v *video) entries(b videoBox, visit func(videoBox) error) (int64, error) {
	var count int64
	if err := v.children(b, 8, func(entry videoBox) error {
		count++
		return visit(entry)
	}); err != nil {
		return 0, err
	}
	if count == 0 || b.data[0] != 0 || count != u32(b.data[4:]) {
		return 0, errTables
	}
	return count, nil
}

func (v *video) descriptions(t *videoTrack, keep bool) (int64, error) {
	refs, err := v.entries(t.tables["dref"], func(b videoBox) error {
		if len(b.data) < 4 || b.data[3]&1 == 0 {
			return errors.New("external video data reference")
		}
		v.zero(b.body+4, b.end)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return v.entries(t.tables["stsd"], func(b videoBox) error {
		p := b.data
		if len(p) < 8 {
			return errTables
		}
		ref := int64(binary.BigEndian.Uint16(p[6:]))
		if ref == 0 || ref > refs {
			return errTables
		}
		if !keep {
			return nil
		}
		if len(p) < 28 {
			return errors.New("short media sample entry")
		}
		v.zero(b.body, b.body+6)
		v.zero(b.body+12, b.body+16)
		n := 78
		if t.kind == "vide" {
			if len(p) < n {
				return errors.New("short visual sample entry")
			}
			v.zero(b.body+42, b.body+74)
		} else {
			switch binary.BigEndian.Uint16(p[8:]) {
			case 0:
				n = 28
			case 1:
				n = 44
			case 2:
				n = 64
			default:
				return errors.New("unknown audio sample entry version")
			}
		}
		var s *stream
		err := v.children(b, n, func(c videoBox) error {
			if t.kind == "vide" && s == nil {
				s = v.stream(c)
			}
			return v.extension(c)
		})
		t.streams = append(t.streams, s)
		return err
	})
}

func (v *video) extension(b videoBox) error {
	// Retain decoder configuration, audio layout, colour and display geometry.
	switch b.kind {
	case "avcC", "hvcC", "esds", "chan", "pasp", "clap", "fiel", "btrt",
		"dvcC", "dvvC", "vpcC", "av1C", "dOps", "dfLa", "dac3", "dec3", "alac", "srat", "mdcv", "clli", "amve", "gama":
		return nil
	case "damr":
		// AMR players need this box, but not the encoder name at its start.
		v.zero(b.body, min(b.body+4, b.end))
		return nil
	case "colr":
		kind := string(b.data[:min(4, len(b.data))])
		switch kind {
		case "nclx", "nclc":
			return nil
		case "prof", "rICC":
			// An ICC profile can identify a device, and its colour data can be unique.
			v.report.profile(identifyICC(b.data[4:]))
		}
	case "wave":
		return v.children(b, 0, func(c videoBox) error {
			switch c.kind {
			case "frma", "enda", "mp4a", "\x00\x00\x00\x00":
				return nil
			case "wave":
				return errors.New("nested wave box")
			}
			return v.extension(c)
		})
	}
	v.drop(b)
	return nil
}

func checkGroup(b videoBox, samples int64) error {
	p := b.data
	if len(p) < 12 {
		return errTables
	}
	if string(p[4:8]) == "seig" {
		return unsupportedBox("seig")
	}
	version := p[0]
	p = p[8:]
	if b.kind == "sbgp" {
		if version > 1 || len(p) < 4+4*int(version) {
			return errTables
		}
		p = p[4*int(version):]
		if u32(p)*8 != int64(len(p)-4) {
			return errTables
		}
		for p = p[4:]; len(p) > 0; p = p[8:] {
			samples -= u32(p)
			if samples < 0 {
				return errTables
			}
		}
		return nil
	}
	// Version zero has type-specific sizes and no length fields.
	if version == 0 {
		if u32(p) > int64(len(p)-4) {
			return errTables
		}
		return nil
	}
	if version > 2 || len(p) < 4+4*int(version) {
		return errTables
	}
	width := u32(p)
	p = p[4*int(version):]
	n := u32(p)
	p = p[4:]
	if width != 0 {
		if n > int64(len(p))/width || n*width != int64(len(p)) {
			return errTables
		}
		return nil
	}
	for range n {
		if len(p) < 4 || u32(p) > int64(len(p)-4) {
			return errTables
		}
		p = p[4+u32(p):]
	}
	if len(p) > 0 {
		return errTables
	}
	return nil
}

func (v *video) samples(t *videoTrack, keep bool) error {
	m := t.tables
	if t.kind == "" {
		return errors.New("missing video handler")
	}
	descs, err := v.descriptions(t, keep)
	if err != nil {
		return err
	}
	sizes := m["stsz"].data
	if len(sizes) < 12 || sizes[0] != 0 {
		return errTables
	}
	fixed, count := u32(sizes[4:]), u32(sizes[8:])
	sizes = sizes[12:]
	if fixed == 0 && int64(len(sizes)) != count*4 || fixed != 0 && len(sizes) != 0 {
		return errTables
	}
	for _, k := range []string{"stts", "ctts"} {
		if _, ok := m[k]; !ok && k == "ctts" {
			continue
		}
		rows, err := tableRows(m[k], 8)
		if err != nil {
			return err
		}
		var total int64
		for len(rows) > 0 {
			total += u32(rows)
			if u32(rows) == 0 || total > count {
				return errTables
			}
			rows = rows[8:]
		}
		if total != count {
			return errTables
		}
	}
	if b, ok := m["stss"]; ok {
		rows, err := tableRows(b, 4)
		if err != nil {
			return err
		}
		var last int64
		for len(rows) > 0 {
			if u32(rows) <= last || u32(rows) > count {
				return errTables
			}
			last = u32(rows)
			rows = rows[4:]
		}
	}
	if b, ok := m["sdtp"]; ok && int64(len(b.data)) != 4+count {
		return errTables
	}
	if b, ok := m["cslg"]; ok && (len(b.data) < 4 || b.data[0] > 1 || len(b.data) != 24+20*int(b.data[0])) {
		return errTables
	}
	for _, group := range t.groups {
		if err := checkGroup(group, count); err != nil {
			return err
		}
	}
	runs, err := tableRows(m["stsc"], 12)
	if err != nil {
		return err
	}
	offsets, width := m["stco"], 4
	if b, ok := m["co64"]; ok {
		if offsets.kind != "" {
			return errTables
		}
		offsets, width = b, 8
	}
	rows, err := tableRows(offsets, width)
	if err != nil {
		return err
	}
	if len(rows)/width > 1<<20-len(v.chunks) {
		return errors.New("too many video chunks")
	}
	if len(rows) == 0 {
		if count != 0 || len(runs) != 0 || t.kind == "vide" {
			return errTables
		}
		return nil
	}
	if len(runs) == 0 || u32(runs) != 1 {
		return errTables
	}
	for chunk := int64(1); len(rows) > 0; chunk++ {
		if len(runs) > 12 && u32(runs[12:]) == chunk {
			runs = runs[12:]
		}
		n, desc := u32(runs[4:]), u32(runs[8:])
		if n == 0 || n > count || desc == 0 || desc > descs {
			return errTables
		}
		count -= n
		start := u32(rows)
		if width == 8 {
			start = int64(binary.BigEndian.Uint64(rows))
		}
		rows = rows[width:]
		var length int64
		all := sizes
		if fixed != 0 {
			if n > math.MaxInt64/fixed {
				return errTables
			}
			length = n * fixed
		} else {
			for range n {
				length += u32(sizes)
				sizes = sizes[4:]
			}
		}
		if start < 0 || length > math.MaxInt64-start {
			return errTables
		}
		c := mediaRange{start: start, end: start + length, keep: keep, fixed: fixed, sizes: all[:len(all)-len(sizes)]}
		if keep {
			c.stream = t.streams[desc-1]
		}
		v.chunks = append(v.chunks, c)
	}
	if count != 0 || len(runs) != 12 {
		return errTables
	}
	return nil
}

func (v *video) gaps() error {
	slices.SortFunc(v.chunks, func(a, b mediaRange) int { return cmp.Compare(a.start, b.start) })
	chunks := v.chunks
	for _, m := range v.media {
		pos := m.start
		for len(chunks) > 0 && chunks[0].start < m.end {
			c := chunks[0]
			chunks = chunks[1:]
			if c.start < m.start || c.end > m.end {
				return errors.New("sample outside mdat")
			}
			// Dropped tracks may reference bytes also used by a retained track.
			if !c.keep || c.start == c.end {
				continue
			}
			if c.start < pos {
				return errors.New("overlapping media chunks")
			}
			v.zero(pos, c.start)
			pos = c.end
		}
		v.zero(pos, m.end)
	}
	if len(chunks) != 0 {
		return errors.New("sample outside mdat")
	}
	return nil
}

const c2paUUID = "\xd8\xfe\xc3\xd6\x1b\x0e\x48\x3c\x92\x97\x58\x28\x87\x7e\xc4\x81"

func (r *Report) videoTags(kind string, p []byte, depth int) {
	if depth > 4 {
		return
	}
	switch kind {
	case "uuid":
		if len(p) >= 16 && string(p[:16]) == "\xbe\x7a\xcf\xcb\x97\xa9\x42\xe8\x9c\x71\x99\x94\x91\xe3\xaf\xac" {
			r.observe("XMP", p[16:])
		}
		// A version, a purpose and an offset come before the manifest.
		if body, ok := bytes.CutPrefix(p, []byte(c2paUUID)); ok && len(body) > 4 {
			r.C2PA = true
			if purpose, store, ok := bytes.Cut(body[4:], []byte{0}); ok && string(purpose) == "manifest" && len(store) > 8 {
				r.observe("C2PA", store[8:])
			}
		}
	case "XMP_", "XMP ":
		r.observe("XMP", p)
	case "loci":
		r.GPS = true
		if len(p) < 6 {
			return
		}
		_, coords, ok := bytes.Cut(p[6:], []byte{0})
		if !ok || len(coords) < 13 {
			return
		}
		fixed := func(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }
		alt := fixed(coords[9:])
		r.videoLocation(fixed(coords[5:]), fixed(coords[1:]), &alt)
	case "udta", "meta", "ilst":
		if kind == "meta" && len(p) >= 4 && u32(p) == 0 {
			p = p[4:]
		}
		var keys []string
		var list []byte
		for len(p) > 0 {
			k, q, rest := nextBox(p)
			if k == "" {
				return
			}
			p = rest
			switch k {
			case "keys":
				if len(q) < 8 {
					continue
				}
				count := u32(q[4:])
				q = q[8:]
				for i := int64(0); i < count && i < 65536; i++ {
					ns, key, tail := nextBox(q)
					if ns == "" {
						break
					}
					q = tail
					name := ""
					if ns == "mdta" && len(key) <= 256 {
						name = strings.TrimPrefix(string(key), "com.apple.quicktime.")
					}
					keys = append(keys, name)
				}
			case "ilst":
				list = q
			default:
				r.videoTags(k, q, depth+1)
			}
		}
		for len(list) > 0 {
			k, q, rest := nextBox(list)
			if k == "" {
				return
			}
			list = rest
			if i := u32([]byte(k)); i > 0 && i <= int64(len(keys)) {
				k = keys[i-1]
			}
			for len(q) > 0 {
				name, value, tail := nextBox(q)
				if name == "" {
					break
				}
				if name == "name" && k == "----" && len(value) >= 4 {
					k = string(value[4:])
				}
				if name == "data" && len(value) >= 8 {
					r.videoValue(k, value[8:])
				}
				q = tail
			}
		}
	default:
		if kind[0] == 0xa9 && len(p) >= 4 {
			if n := int(binary.BigEndian.Uint16(p)); n <= len(p)-4 {
				p = p[4 : 4+n]
			}
		}
		r.videoValue(kind, p)
	}
}

func (r *Report) videoValue(k string, p []byte) {
	var label string
	switch k {
	case "location.ISO6709", "\xa9xyz":
		r.GPS = true
		r.isoLocation(strings.TrimRight(preview(p), "\x00 /"))
		return
	case "make", "\xa9mak":
		label = "Make"
	case "model", "\xa9mod":
		label = "Model"
	case "software", "\xa9swr", "\xa9too", "\xa9enc":
		label = "Software"
	case "creationdate", "\xa9day":
		label = "CreateDate"
	case "title", "displayname", "\xa9nam":
		label = "title"
	case "author", "\xa9aut":
		label = "creator"
	case "artist", "\xa9ART", "aART":
		label = "Artist"
	case "copyright", "\xa9cpy", "cprt":
		label = "Copyright"
	case "comment", "\xa9cmt":
		label = "Comment"
	case "description", "\xa9des", "desc", "ldes":
		label = "Description"
	case "covr":
		r.detail("Video artwork", "present")
		return
	case "apID", "ownr": // the store account that bought the file
		label = "Account"
	case "AIGC", "prompt", "workflow":
		label = k
	case "\xa9lyr":
		label = "Lyrics"
	case "\xa9wrt":
		label = "creator"
	case "album", "\xa9alb":
		label = "Album"
	case "camera.lens_model":
		label = "LensModel"
	default:
		return
	}
	r.detail("Video "+label, strings.TrimRight(preview(p), "\x00"))
}

func (r *Report) isoLocation(s string) {
	var values [3]float64
	for i := range values {
		if len(s) < 2 || s[0] != '+' && s[0] != '-' {
			return
		}
		n := len(s)
		if j := strings.IndexAny(s[1:], "+-"); j >= 0 {
			n = j + 1
		}
		x, err := strconv.ParseFloat(s[:n], 64)
		if err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
			return
		}
		values[i] = x
		s = s[n:]
		if i == 1 && s == "" {
			r.videoLocation(values[0], values[1], nil)
			return
		}
	}
	if s == "" {
		r.videoLocation(values[0], values[1], &values[2])
	}
}

func (r *Report) videoLocation(lat, lon float64, alt *float64) {
	if r.Location == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
		r.Location = &Location{Latitude: lat, Longitude: lon, Altitude: alt}
	}
}

// Empty edits add presentation time without exposing any media. Count the
// union of played intervals because edits can repeat or reorder samples.
func (t *videoTrack) hidden(movieScale int64) (bool, error) {
	p := t.tables["elst"].data
	if p == nil {
		return false, nil
	}
	if len(p) < 8 || p[0] > 1 {
		return false, errors.New("invalid video edit list")
	}
	width := 12 + 8*int(p[0])
	if u32(p[4:])*int64(width) != int64(len(p)-8) {
		return false, errors.New("invalid video edit count")
	}
	md := t.tables["mdhd"].data
	clock := md[12+8*int(md[0]):]
	scale := float64(u32(clock))
	duration := uint64(u32(clock[4:]))
	if md[0] == 1 {
		duration = binary.BigEndian.Uint64(clock[4:])
	} else if duration == math.MaxUint32 {
		return false, nil
	}
	if scale == 0 || movieScale == 0 || duration == math.MaxUint64 {
		return false, nil
	}
	type interval struct{ start, end float64 }
	played := make([]interval, 0, len(p)/width)
	for p = p[8:]; len(p) > 0; p = p[width:] {
		length := uint64(u32(p))
		start := int64(int32(binary.BigEndian.Uint32(p[4:])))
		if width == 20 {
			length = binary.BigEndian.Uint64(p)
			start = int64(binary.BigEndian.Uint64(p[8:]))
		}
		if start == -1 {
			continue
		}
		rate := float64(int32(binary.BigEndian.Uint32(p[width-4:]))) / 65536
		a := float64(start)
		b := a + float64(length)*scale/float64(movieScale)*rate
		played = append(played, interval{max(0, min(a, b)), min(float64(duration), max(a, b))})
	}
	if len(played) == 0 {
		return false, nil
	}
	slices.SortFunc(played, func(a, b interval) int { return cmp.Compare(a.start, b.start) })
	var end, visible float64
	for _, e := range played {
		visible += max(0, e.end-max(end, e.start))
		end = max(end, e.end)
	}
	return float64(duration)-visible > scale, nil
}
