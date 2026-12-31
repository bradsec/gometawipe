package gometawipe

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"testing"
)

// privateICC returns a valid profile with identifying header fields and trailing data.
func privateICC(name string) []byte {
	for _, s := range colorSpaces {
		if s.name == name {
			p := append(s.icc(), "private serial"...)
			copy(p[48:], "PRIV")
			copy(p[80:], "PRIV")
			binary.BigEndian.PutUint32(p, uint32(len(p)))
			return p
		}
	}
	panic(name)
}

// setTag overwrites the start of a tag in a copy of the profile.
func setTag(p []byte, name, data string) []byte {
	p = bytes.Clone(p)
	i := 132 + bytes.Index(p[132:], []byte(name))
	copy(p[binary.BigEndian.Uint32(p[i+4:]):], data)
	return p
}

func withPNGChunk(src []byte, kind string, data []byte) []byte {
	return bytes.Join([][]byte{src[:33], pngChunk(kind, data), src[33:]}, nil)
}

func colorPNG(t *testing.T) []byte { return fixture(t, "png") }

func colorJPEG(t *testing.T) []byte {
	var b bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	im.SetNRGBA(0, 0, color.NRGBA{31, 63, 97, 255})
	if err := jpeg.Encode(&b, im, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func colorWebP(t *testing.T, icc []byte) []byte {
	pixels, err := hex.DecodeString("2f000000000710fd8ffe0722a2ff01")
	if err != nil {
		t.Fatal(err)
	}
	if icc == nil {
		return webpFile(webpChunk("VP8X", make([]byte, 10)), webpChunk("VP8L", pixels))
	}
	return webpFile(webpChunk("VP8X", []byte{0x20, 0, 0, 0, 0, 0, 0, 0, 0, 0}), webpChunk("ICCP", icc), webpChunk("VP8L", pixels))
}

func TestReplacesColorProfiles(t *testing.T) {
	jpg, png := colorJPEG(t), colorPNG(t)
	build := map[string]func([]byte) []byte{
		"jpeg": func(icc []byte) []byte { return bytes.Join([][]byte{jpg[:2], jpegProfile(icc), jpg[2:]}, nil) },
		"png":  func(icc []byte) []byte { return withPNGChunk(png, "iCCP", pngProfile(icc)) },
		"webp": func(icc []byte) []byte { return colorWebP(t, icc) },
	}
	plain := map[string][]byte{"jpeg": jpg, "png": png, "webp": colorWebP(t, nil)}
	other := setTag(privateICC(profileP3), "rXYZ", "XYZ \x00\x00\x00\x00\x00\x00\x00\x00")
	for format, with := range build {
		for _, name := range []string{profileP3, profileAdobe, profileSRGB, profileOther} {
			icc := other
			if name != profileOther {
				icc = privateICC(name)
			}
			dirty := with(icc)
			want := plain[format]
			if generic := genericICC(name); generic != nil {
				want = with(generic)
			}
			if r, err := Detect(dirty); err != nil || r.ColorProfile != name {
				t.Errorf("%s %s detected as %q, %v", format, name, r.ColorProfile, err)
			}
			got, err := Clean(dirty)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s %s: unexpected output, %v", format, name, err)
			}
			if err := VerifyClean(got); err != nil {
				t.Errorf("%s %s: %v", format, name, err)
			}
			if VerifyClean(dirty) == nil {
				t.Errorf("%s %s: accepted the original profile", format, name)
			}
		}
	}
	// The same length must not hide a changed chunk.
	tampered := bytes.Replace(genericICC(profileP3), []byte("\x00N\x00o\x00 "), []byte("\x00I\x00d\x007"), 1)
	if VerifyClean(build["png"](tampered)) == nil {
		t.Error("accepted a tampered generic profile")
	}
}

func TestIdentifyICC(t *testing.T) {
	p3 := privateICC(profileP3)
	table := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), 1024)
	for i := range 1024 {
		y, _ := evalCurve([]byte(curveSRGB), float64(i)/1023)
		table = binary.BigEndian.AppendUint16(table, uint16(math.Round(y*65535)))
	}
	// Point all three curves at a table, as version 2 profiles do.
	sampled := append(bytes.Clone(p3), table...)
	for _, name := range []string{"rTRC", "gTRC", "bTRC"} {
		i := 132 + bytes.Index(sampled[132:], []byte(name))
		binary.BigEndian.PutUint32(sampled[i+4:], uint32(len(p3)))
		binary.BigEndian.PutUint32(sampled[i+8:], uint32(len(table)))
	}
	retag := func(from, to string) []byte { return bytes.Replace(p3, []byte(from), []byte(to), 1) }
	for name, test := range map[string]struct {
		icc  []byte
		want string
	}{
		"sampled curve": {sampled, profileP3},
		"wrong gamma":   {setTag(p3, "rTRC", "para\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x99\x99"), profileOther},
		"bad curve":     {setTag(p3, "rTRC", "curv\x00\x00\x00\x00\xff\xff\xff\xff"), profileOther},
		"lookup table":  {retag("cprt", "A2B0"), profileOther},
		"missing curve": {retag("gTRC", "none"), profileOther},
		"cmyk":          {retag("RGB ", "CMYK"), profileOther},
		"empty":         {nil, profileOther},
	} {
		if got := identifyICC(test.icc); got != test.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	for i := range p3 {
		identifyICC(p3[:i]) // must not panic
	}
}

func TestJPEGProfileSegments(t *testing.T) {
	src, icc := colorJPEG(t), privateICC(profileP3)
	part := func(seq, total byte, data []byte) []byte {
		return jpegSegment(0xe2, append([]byte("ICC_PROFILE\x00"+string([]byte{seq, total})), data...))
	}
	exif := jpegSegment(0xe1, append([]byte("Exif\x00\x00"), orientedEXIF(6)...))
	first, second := part(1, 2, icc[:100]), part(2, 2, icc[100:])
	for _, test := range []struct {
		name  string
		parts [][]byte
		want  string
	}{
		{"split", [][]byte{first, second}, profileP3},
		{"with orientation", [][]byte{first, exif, second}, profileP3},
		{"missing part", [][]byte{first}, profileOther},
		{"out of order", [][]byte{second, first}, profileOther},
	} {
		dirty := bytes.Join([][]byte{src[:2], bytes.Join(test.parts, nil), src[2:]}, nil)
		r, err := Detect(dirty)
		if err != nil || r.ColorProfile != test.want {
			t.Errorf("%s: %q, %v", test.name, r.ColorProfile, err)
		}
		got, err := Clean(dirty)
		if err != nil || bytes.Contains(got, []byte("ICC_PROFILE")) != (test.want == profileP3) {
			t.Errorf("%s: %v", test.name, err)
		}
		if err := VerifyClean(got); err != nil {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

func TestProfileNeedsColorImage(t *testing.T) {
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	src := j.Bytes()
	got, err := Clean(bytes.Join([][]byte{src[:2], jpegProfile(privateICC(profileP3)), src[2:]}, nil))
	if err != nil || !bytes.Equal(got, src) {
		t.Fatal("wrote an RGB profile to a grey image", err)
	}
}

func TestPNGCICP(t *testing.T) {
	src := colorPNG(t)
	adobe := pngProfile(privateICC(profileAdobe))
	for data, want := range map[string]string{
		"\x0c\x0d\x00\x01": profileP3,
		"\x01\x0d\x00\x01": profileSRGB,
		"\x09\x10\x00\x01": profileOther,
		"bad size":         profileOther,
	} {
		dirty := withPNGChunk(withPNGChunk(src, "iCCP", adobe), "cICP", []byte(data))
		r, err := Detect(dirty)
		if err != nil || r.ColorProfile != want {
			t.Errorf("%q: %q, %v", data, r.ColorProfile, err)
		}
		clean := src
		if want == profileP3 {
			clean = withPNGChunk(src, "iCCP", pngProfile(genericICC(profileP3)))
		}
		if got, err := Clean(dirty); err != nil || !bytes.Equal(got, clean) {
			t.Errorf("%q: unexpected output, %v", data, err)
		}
	}
}

func TestGenericProfilesHoldNoPrivateData(t *testing.T) {
	for _, name := range []string{profileP3, profileAdobe} {
		p := genericICC(name)
		if len(p)%4 != 0 || int(binary.BigEndian.Uint32(p)) != len(p) || identifyICC(p) != name {
			t.Errorf("%s: malformed profile", name)
		}
		if strings.Trim(string(p[40:68]), "\x00") != "" || strings.Trim(string(p[80:128]), "\x00") != "" {
			t.Errorf("%s: identifying header fields", name)
		}
	}
}
