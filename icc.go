package gometawipe

import (
	"bytes"
	"encoding/binary"
	"hash/adler32"
	"math"
	"unicode/utf16"
)

const (
	profileSRGB  = "sRGB"
	profileP3    = "Display P3"
	profileAdobe = "Adobe RGB"
	profileOther = "unrecognised"
)

// Curves and colorants are stored as ICC s15Fixed16 numbers.
const (
	curveSRGB  = "para\x00\x00\x00\x00\x00\x03\x00\x00\x00\x02\x66\x66\x00\x00\xf2\xa7\x00\x00\x0d\x59\x00\x00\x13\xd0\x00\x00\x0a\x5b"
	curveAdobe = "curv\x00\x00\x00\x00\x00\x00\x00\x01\x02\x33\x00\x00"
)

type colorSpace struct {
	name, description string
	primaries         [9]int32 // red, green and blue XYZ, adapted to D50
	curve             string
}

var colorSpaces = []colorSpace{
	{profileSRGB, "", [9]int32{0x6fa2, 0x38f5, 0x0390, 0x6299, 0xb785, 0x18da, 0x24a0, 0x0f84, 0xb6cf}, curveSRGB},
	{profileP3, "Display P3", [9]int32{0x83df, 0x3dbe, -0x45, 0x4abf, 0xb137, 0x0ab9, 0x2838, 0x110b, 0xc8b9}, curveSRGB},
	{profileAdobe, "Compatible with Adobe RGB (1998)", [9]int32{0x9c18, 0x4fa5, 0x04fc, 0x348d, 0xa02c, 0x0f95, 0x2631, 0x102f, 0xbe9c}, curveAdobe},
}

// genericICC returns a fixed profile for a colour space other than sRGB, which
// viewers assume by default. It returns nil when no profile should be written.
func genericICC(name string) []byte {
	for _, s := range colorSpaces {
		if s.name == name && s.description != "" {
			return s.icc()
		}
	}
	return nil
}

func (s colorSpace) icc() []byte {
	be := binary.BigEndian
	numbers := func(kind string, values ...int32) string {
		b := []byte(kind + "\x00\x00\x00\x00")
		for _, v := range values {
			b = be.AppendUint32(b, uint32(v))
		}
		return string(b)
	}
	text := func(v string) string {
		b := []byte("mluc\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x0cenUS")
		b = be.AppendUint32(b, uint32(2*len(v)))
		b = be.AppendUint32(b, 28)
		for _, c := range utf16.Encode([]rune(v)) {
			b = be.AppendUint16(b, c)
		}
		return string(b)
	}
	p := s.primaries
	tags := []struct{ name, data string }{
		{"desc", text(s.description)},
		{"cprt", text("No copyright")},
		{"wtpt", numbers("XYZ ", 0xf6d6, 0x10000, 0xd32d)},
		// Bradford adaptation from D65 to the D50 connection space.
		{"chad", numbers("sf32", 0x10c42, 0x05de, -0x0cda, 0x0793, 0xfd90, -0x045e, -0x025d, 0x03dc, 0xc06e)},
		{"rXYZ", numbers("XYZ ", p[0:3]...)},
		{"gXYZ", numbers("XYZ ", p[3:6]...)},
		{"bXYZ", numbers("XYZ ", p[6:9]...)},
		{"rTRC", s.curve},
		{"gTRC", s.curve},
		{"bTRC", s.curve},
	}
	// The header has no device, creator or platform, and the date is a constant.
	out := make([]byte, 128)
	copy(out[8:], "\x04\x00\x00\x00mntrRGB XYZ \x07\xd0\x00\x01\x00\x01\x00\x00\x00\x00\x00\x00acsp")
	copy(out[68:], "\x00\x00\xf6\xd6\x00\x01\x00\x00\x00\x00\xd3\x2d")
	out = be.AppendUint32(out, uint32(len(tags)))
	var data []byte
	start, offset, last := len(out)+12*len(tags), 0, ""
	for _, tag := range tags {
		if tag.data != last { // the three curves share one copy
			data = append(data, make([]byte, -len(data)&3)...)
			offset, last = start+len(data), tag.data
			data = append(data, tag.data...)
		}
		out = append(out, tag.name...)
		out = be.AppendUint32(out, uint32(offset))
		out = be.AppendUint32(out, uint32(len(tag.data)))
	}
	out = append(out, data...)
	out = append(out, make([]byte, -len(out)&3)...)
	be.PutUint32(out, uint32(len(out)))
	return out
}

// identifyICC names the colour space of an untrusted profile from its colour
// data. Descriptions are ignored because they can claim anything.
func identifyICC(p []byte) string {
	be := binary.BigEndian
	if len(p) < 132 || string(p[16:24]) != "RGB XYZ " || string(p[36:40]) != "acsp" {
		return profileOther
	}
	count := be.Uint32(p[128:])
	if count > 256 || uint64(len(p)) < 132+12*uint64(count) {
		return profileOther
	}
	tags := map[string][]byte{}
	for i := range int(count) {
		entry := p[132+12*i:]
		offset, size := uint64(be.Uint32(entry[4:])), uint64(be.Uint32(entry[8:]))
		if offset+size > uint64(len(p)) {
			return profileOther
		}
		name := string(entry[:4])
		switch name {
		case "A2B0", "A2B1", "A2B2", "D2B0", "D2B1", "D2B2", "D2B3":
			return profileOther // lookup tables override the primaries and curves
		}
		tags[name] = p[offset : offset+size]
	}
	var primaries [9]int32
	for i, name := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		tag := tags[name]
		if len(tag) < 20 || string(tag[:4]) != "XYZ " {
			return profileOther
		}
		for j := range 3 {
			primaries[3*i+j] = int32(be.Uint32(tag[8+4*j:]))
		}
	}
	for _, s := range colorSpaces {
		if s.matches(primaries, tags) {
			return s.name
		}
	}
	return profileOther
}

func (s colorSpace) matches(primaries [9]int32, tags map[string][]byte) bool {
	// Profile makers round differently. These limits are far below the
	// differences between the supported colour spaces.
	const primaryLimit, curveLimit = 0.003, 0.005
	for i, v := range primaries {
		if math.Abs(float64(v)-float64(s.primaries[i])) > primaryLimit*65536 {
			return false
		}
	}
	for _, name := range []string{"rTRC", "gTRC", "bTRC"} {
		for i := range 65 {
			x := float64(i) / 64
			got, ok := evalCurve(tags[name], x)
			want, _ := evalCurve([]byte(s.curve), x)
			if !ok || !(math.Abs(got-want) <= curveLimit) { // also rejects NaN
				return false
			}
		}
	}
	return true
}

// evalCurve applies a tone curve to x, which must be from 0 to 1.
func evalCurve(tag []byte, x float64) (float64, bool) {
	be := binary.BigEndian
	if len(tag) < 12 {
		return 0, false
	}
	switch string(tag[:4]) {
	case "curv":
		n, table := uint64(be.Uint32(tag[8:])), tag[12:]
		if n > uint64(len(table)/2) {
			return 0, false
		}
		switch n {
		case 0:
			return x, true
		case 1:
			return math.Pow(x, float64(be.Uint16(table))/256), true
		}
		pos := x * float64(n-1)
		i := min(int(pos), int(n)-2)
		a, b := float64(be.Uint16(table[2*i:])), float64(be.Uint16(table[2*i+2:]))
		return (a + (b-a)*(pos-float64(i))) / 65535, true
	case "para":
		kind := be.Uint16(tag[8:])
		size, ok := map[uint16]int{0: 1, 3: 5, 4: 7}[kind]
		if !ok || len(tag) < 12+4*size {
			return 0, false
		}
		v := [7]float64{0, 1} // gamma, a, b, c, d, e, f
		for i := range size {
			v[i] = float64(int32(be.Uint32(tag[12+4*i:]))) / 65536
		}
		if x < v[4] {
			return v[3]*x + v[6], true
		}
		return math.Pow(v[1]*x+v[2], v[0]) + v[5], true
	}
	return 0, false
}

// jpegICC joins the numbered APP2 segments that hold one profile.
type jpegICC struct {
	data        []byte
	next, total byte
	found, bad  bool
}

func (j *jpegICC) add(segment []byte) {
	p, ok := bytes.CutPrefix(segment, []byte("ICC_PROFILE\x00"))
	if !ok {
		return
	}
	j.found = true
	if len(p) < 2 || p[0] != j.next+1 || p[0] > p[1] || j.total != 0 && p[1] != j.total {
		j.bad = true
		return
	}
	j.next, j.total = p[0], p[1]
	j.data = append(j.data, p[2:]...)
}

func (j *jpegICC) name() string {
	switch {
	case !j.found:
		return ""
	case j.bad || j.next != j.total:
		return profileOther
	}
	return identifyICC(j.data)
}

func jpegProfile(icc []byte) []byte {
	out := binary.BigEndian.AppendUint16([]byte{0xff, 0xe2}, uint16(16+len(icc)))
	return append(append(out, "ICC_PROFILE\x00\x01\x01"...), icc...)
}

// pngProfile returns the data of an iCCP chunk. The stored zlib block keeps the
// bytes identical across Go releases, so VerifyClean accepts older output.
func pngProfile(icc []byte) []byte {
	out := []byte("ICC\x00\x00\x78\x01\x01")
	out = binary.LittleEndian.AppendUint16(out, uint16(len(icc)))
	out = binary.LittleEndian.AppendUint16(out, ^uint16(len(icc)))
	out = append(out, icc...)
	return binary.BigEndian.AppendUint32(out, adler32.Checksum(icc))
}

// identifyCICP names the colour space of a PNG cICP chunk.
func identifyCICP(p []byte) string {
	switch string(p) {
	case "\x01\x0d\x00\x01":
		return profileSRGB
	case "\x0c\x0d\x00\x01":
		return profileP3
	}
	return profileOther
}
