package gometawipe

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// An iPhone photo can store a second, greyscale JPEG after the main one. It says
// which areas to brighten on an HDR screen. Without it the photo looks duller.
// Two numbers in the EXIF maker note, or one in the XMP of the second JPEG,
// say how far to brighten.

const (
	xmpHeader     = "http://ns.adobe.com/xap/1.0/\x00"
	appleGainMap  = "urn:com:apple:photo:2020:aux:hdrgainmap"
	isoGainMap    = "urn:iso:std:iso:ts:21496:-1\x00"
	makerHeader   = "Apple iOS\x00\x00\x01MM"
	makerHeadroom = 0x21
	makerGain     = 0x30
	makerScale    = 10000 // denominator of rewritten values
)

// gainMap holds what a viewer needs to apply an Apple gain map.
type gainMap struct {
	image    []byte // cleaned JPEG
	version  string
	headroom string // from XMP, empty in older photos
}

// findGainMap looks for an Apple gain map in the data after the main picture.
// found is true, with a nil result, for one that cannot be kept.
func (s *jpegScan) findGainMap(data []byte) (g *gainMap, found bool) {
	found = s.mpf != nil && s.otherGainMap
	order := tiffOrder(s.mpf)
	if order == nil {
		return nil, found
	}
	entry := tiffEntry(s.mpf, order, order.Uint32(s.mpf[4:]), 0xb002)
	if entry == nil || order.Uint16(entry[2:]) != 7 {
		return nil, found
	}
	size, pos := uint64(order.Uint32(entry[4:])), uint64(order.Uint32(entry[8:]))
	if size < 32 || size%16 != 0 || pos+size > uint64(len(s.mpf)) {
		return nil, found
	}
	entries := s.mpf[pos : pos+size]
	if order.Uint32(entries[8:]) != 0 {
		return nil, found
	}
	// Bound rescans even if many entries overlap.
	budget := 2 * uint64(len(s.rest))
	seen := make(map[[2]uint64]bool)
	for entries = entries[16:]; len(entries) > 0; entries = entries[16:] {
		n := uint64(order.Uint32(entries[4:]))
		at := uint64(s.mpfAt) + uint64(order.Uint32(entries[8:]))
		key := [2]uint64{at, n}
		if at < uint64(len(data)-len(s.rest)) || at+n > uint64(len(data)) || n > budget || seen[key] {
			continue
		}
		seen[key] = true
		budget -= n
		aux, err := scanJPEG(data[at:at+n], nil, nil)
		if err != nil {
			continue
		}
		found = found || aux.otherGainMap
		if aux.gainXMP == nil {
			continue
		}
		g := &gainMap{aux.out, xmpNumber(aux.gainXMP, "HDRGainMapVersion"), xmpNumber(aux.gainXMP, "HDRGainMapHeadroom")}
		if aux.components != 1 || !s.sameShape(aux) ||
			g.version != "65536" && g.version != "131072" || g.headroom == "" && !s.hasHDR {
			found = true
			continue
		}
		return g, true
	}
	return nil, found
}

// sameShape rejects a gain map left over from before a crop, which would show
// what the crop removed. Halved sizes can be rounded by a pixel.
func (s *jpegScan) sameShape(aux *jpegScan) bool {
	diff := int64(s.width)*int64(aux.height) - int64(s.height)*int64(aux.width)
	return aux.width <= s.width && aux.height <= s.height && max(diff, -diff) <= int64(max(s.width, s.height))
}

// xmpNumber reads a small decimal from an element or attribute, with at most
// four decimal places. It returns "" if there is none.
func xmpNumber(xmp []byte, name string) string {
	_, v, ok := strings.Cut(string(xmp), "HDRGainMap:"+name)
	if !ok {
		return ""
	}
	v = strings.TrimLeft(v, "=\"'>")
	digits := func(s string) int { return len(s) - len(strings.TrimLeft(s, "0123456789")) }
	n := digits(v)
	if n == 0 || n > 6 {
		return ""
	}
	end := n
	if n < len(v) && v[n] == '.' {
		d := digits(v[n+1:])
		if d == 0 {
			return ""
		}
		end += 1 + d
		n += 1 + min(4, d)
	}
	if end == len(v) || !strings.ContainsRune("\"'< \t\r\n", rune(v[end])) {
		return ""
	}
	return v[:n]
}

func tiffOrder(tiff []byte) binary.ByteOrder {
	if len(tiff) >= 8 {
		switch string(tiff[:4]) {
		case "II*\x00":
			return binary.LittleEndian
		case "MM\x00*":
			return binary.BigEndian
		}
	}
	return nil
}

// appleHDR reads the two HDR values from the maker note in a TIFF block, in
// units of 1/makerScale.
func appleHDR(tiff []byte) (values [2]uint32, ok bool) {
	order := tiffOrder(tiff)
	if order == nil {
		return values, false
	}
	sub := tiffEntry(tiff, order, order.Uint32(tiff[4:]), 0x8769)
	if sub == nil {
		return values, false
	}
	entry := tiffEntry(tiff, order, order.Uint32(sub[8:]), 0x927c)
	if entry == nil {
		return values, false
	}
	size, offset := uint64(order.Uint32(entry[4:])), uint64(order.Uint32(entry[8:]))
	if offset+size > uint64(len(tiff)) {
		return values, false
	}
	note := tiff[offset : offset+size]
	if !bytes.HasPrefix(note, []byte(makerHeader)) {
		return values, false
	}
	be := binary.BigEndian
	for i, tag := range []uint16{makerHeadroom, makerGain} {
		entry := tiffEntry(note, be, uint32(len(makerHeader)), tag)
		if entry == nil || be.Uint16(entry[2:]) != 10 || be.Uint32(entry[4:]) != 1 {
			return values, false
		}
		pos := uint64(be.Uint32(entry[8:]))
		if pos+8 > uint64(len(note)) {
			return values, false
		}
		num, den := int32(be.Uint32(note[pos:])), int32(be.Uint32(note[pos+4:]))
		if num < 0 || den <= 0 || int64(num) > 100*int64(den) {
			return values, false
		}
		// Rounding down keeps a value on the same side of the limits in Apple's formula.
		values[i] = uint32(int64(num) * makerScale / int64(den))
	}
	return values, true
}

// tiffEntry returns the 12 bytes of one directory entry, or nil.
func tiffEntry(data []byte, order binary.ByteOrder, offset uint32, tag uint16) []byte {
	if uint64(offset)+2 > uint64(len(data)) {
		return nil
	}
	p := data[offset:]
	count := int(order.Uint16(p))
	for p = p[2:]; count > 0 && len(p) >= 12; count-- {
		if order.Uint16(p) == tag {
			return p[:12]
		}
		p = p[12:]
	}
	return nil
}

// hdrEXIF builds a TIFF block with the two HDR values and an orientation, which
// is left out if the picture is upright.
func hdrEXIF(o int, values [2]uint32) []byte {
	be := binary.BigEndian
	note := []byte(makerHeader + "\x00\x02" +
		"\x00\x21\x00\x0a\x00\x00\x00\x01\x00\x00\x00\x2c" +
		"\x00\x30\x00\x0a\x00\x00\x00\x01\x00\x00\x00\x34\x00\x00\x00\x00")
	for _, v := range values {
		note = be.AppendUint32(be.AppendUint32(note, v), makerScale)
	}
	out := []byte("MM\x00*\x00\x00\x00\x08\x00\x01")
	if o > 1 {
		out = []byte("MM\x00*\x00\x00\x00\x08\x00\x02\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string(rune(o)) + "\x00\x00")
	}
	sub := uint32(len(out) + 16)
	out = be.AppendUint32(append(out, "\x87\x69\x00\x04\x00\x00\x00\x01"...), sub)
	out = append(out, "\x00\x00\x00\x00\x00\x01\x92\x7c\x00\x07"...)
	out = be.AppendUint32(out, uint32(len(note)))
	out = be.AppendUint32(out, sub+18)
	return append(append(out, 0, 0, 0, 0), note...)
}

func (g *gainMap) jpeg() []byte {
	const format = `<apdi:NativeFormat>1278226488</apdi:NativeFormat><apdi:StoredFormat>1278226488</apdi:StoredFormat>` + // 8-bit greyscale
		`<apdi:AuxiliaryImageType>` + appleGainMap + `</apdi:AuxiliaryImageType>`
	return bytes.Join([][]byte{g.image[:2], segment(0xe1, xmpHeader+gainXMP(format, g.version, g.headroom)), g.image[2:]}, nil)
}

// gainXMP describes a gain map. HEIC files give its format elsewhere.
func gainXMP(format, version, headroom string) string {
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about=""`
	if format != "" {
		xmp += ` xmlns:apdi="http://ns.apple.com/pixeldatainfo/1.0/"`
	}
	xmp += ` xmlns:HDRGainMap="http://ns.apple.com/HDRGainMap/1.0/">` + format +
		`<HDRGainMap:HDRGainMapVersion>` + version + `</HDRGainMap:HDRGainMapVersion>`
	if headroom != "" {
		xmp += `<HDRGainMap:HDRGainMapHeadroom>` + headroom + `</HDRGainMap:HDRGainMapHeadroom>`
	}
	return xmp + `</rdf:Description></rdf:RDF></x:xmpmeta>`
}

// mpfSize is the length of the segment that pictureIndex returns.
const mpfSize = 90

// pictureIndex builds the Multi-Picture Format segment that locates the second
// picture. at is the position of the segment in the file. The first picture has
// mainSize bytes, and the second follows it.
func pictureIndex(at int, mainSize, auxSize int64) []byte {
	if mainSize >= 1<<32 || auxSize >= 1<<32 {
		return nil
	}
	be := binary.BigEndian
	b := []byte("MPF\x00MM\x00*\x00\x00\x00\x08\x00\x03" +
		"\xb0\x00\x00\x07\x00\x00\x00\x040100" +
		"\xb0\x01\x00\x04\x00\x00\x00\x01\x00\x00\x00\x02" +
		"\xb0\x02\x00\x07\x00\x00\x00\x20\x00\x00\x00\x32\x00\x00\x00\x00" +
		"\x00\x03\x00\x00")
	b = be.AppendUint32(b, uint32(mainSize))
	b = append(b, make([]byte, 12)...)
	b = be.AppendUint32(b, uint32(auxSize))
	b = be.AppendUint32(b, uint32(mainSize-int64(at)-8)) // counted from the MM header
	return segment(0xe2, string(append(b, 0, 0, 0, 0)))
}

func segment(marker byte, payload string) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(2+len(payload))), payload...)
}
