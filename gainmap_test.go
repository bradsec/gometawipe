package gometawipe

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

func grayJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// appleEXIF holds an orientation, a private camera make and a maker note with
// the two HDR values and a private one.
func appleEXIF(o byte, headroom, gain [2]uint32) []byte {
	be := binary.BigEndian
	b := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x03" +
		"\x01\x0f\x00\x02\x00\x00\x00\x04SER\x00" +
		"\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string(rune(o)) + "\x00\x00" +
		"\x87\x69\x00\x04\x00\x00\x00\x01\x00\x00\x00\x32\x00\x00\x00\x00" +
		"\x00\x01\x92\x7c\x00\x07\x00\x00\x00\x50\x00\x00\x00\x44\x00\x00\x00\x00" +
		"Apple iOS\x00\x00\x01MM\x00\x03" +
		"\x00\x11\x00\x02\x00\x00\x00\x07\x00\x00\x00\x48" +
		"\x00\x21\x00\x0a\x00\x00\x00\x01\x00\x00\x00\x38" +
		"\x00\x30\x00\x0a\x00\x00\x00\x01\x00\x00\x00\x40\x00\x00\x00\x00")
	for _, v := range []uint32{headroom[0], headroom[1], gain[0], gain[1]} {
		b = be.AppendUint32(b, v)
	}
	return append(b, "PRIVATE\x00"...)
}

const testGainXMP = xmpHeader + `<x:xmpmeta xmlns:x="adobe:ns:meta/"><private/><a>urn:com:apple:photo:2020:aux:hdrgainmap</a>` +
	`<HDRGainMap:HDRGainMapVersion>65536</HDRGainMap:HDRGainMapVersion></x:xmpmeta>`

func gainMapFile(main, exif, aux []byte, xmp string) []byte {
	return indexedJPEG(binary.BigEndian, main, exif, gainPicture(aux, xmp))
}

func gainPicture(aux []byte, xmp string) []byte {
	return bytes.Join([][]byte{aux[:2], jpegSegment(0xe1, []byte(xmp)), jpegSegment(0xfe, []byte("private")), aux[2:]}, nil)
}

func indexedJPEG(order binary.ByteOrder, main, exif []byte, pictures ...[]byte) []byte {
	header := append(bytes.Clone(main[:2]), jpegSegment(0xe1, exif)...)
	tiff := make([]byte, 26+16*(1+len(pictures)))
	copy(tiff, "MM")
	if order == binary.LittleEndian {
		copy(tiff, "II")
	}
	order.PutUint16(tiff[2:], 42)
	order.PutUint32(tiff[4:], 8)
	order.PutUint16(tiff[8:], 1)
	order.PutUint16(tiff[10:], 0xb002)
	order.PutUint16(tiff[12:], 7)
	order.PutUint32(tiff[14:], uint32(len(tiff)-26))
	order.PutUint32(tiff[18:], 26)
	offset := len(tiff) + len(main) - 2
	order.PutUint32(tiff[30:], uint32(len(header)+8+offset))
	for i, pic := range pictures {
		entry := tiff[42+i*16:]
		order.PutUint32(entry[4:], uint32(len(pic)))
		order.PutUint32(entry[8:], uint32(offset))
		offset += len(pic)
	}
	return bytes.Join([][]byte{header, jpegSegment(0xe2, append([]byte("MPF\x00"), tiff...)), main[2:], bytes.Join(pictures, nil), []byte("private trailer")}, nil)
}

func TestKeepsAppleGainMap(t *testing.T) {
	main, aux := colorJPEG(t), grayJPEG(t, 4, 4)
	for _, o := range []byte{1, 6} {
		dirty := gainMapFile(main, appleEXIF(o, [2]uint32{22671, 28901}, [2]uint32{0, 1}), aux, testGainXMP)
		// Portrait photos store other pictures before the gain map.
		withDepth := indexedJPEG(binary.LittleEndian, main, appleEXIF(o, [2]uint32{22671, 28901}, [2]uint32{0, 1}), grayJPEG(t, 8, 8), gainPicture(aux, testGainXMP))
		got, err := Clean(dirty)
		if err != nil {
			t.Fatal(err)
		}
		if other, err := Clean(withDepth); err != nil || !bytes.Equal(other, got) {
			t.Error("another embedded picture changed the output", err)
		}
		if err := VerifyClean(got); err != nil {
			t.Error(err)
		}
		if VerifyClean(dirty) == nil {
			t.Error("accepted private data")
		}
		for _, private := range []string{"SER", "PRIVATE", "private"} {
			if bytes.Contains(got, []byte(private)) {
				t.Errorf("kept %q", private)
			}
		}
		// The index must point at each picture.
		be := binary.BigEndian
		tiff := bytes.Index(got, []byte("MPF\x00")) + 4
		entries := got[tiff+50:]
		size, auxSize, auxAt := int(be.Uint32(entries[4:])), int(be.Uint32(entries[20:])), tiff+int(be.Uint32(entries[24:]))
		if size != auxAt || auxAt+auxSize != len(got) {
			t.Fatalf("index %d %d %d, file %d", size, auxAt, auxSize, len(got))
		}
		for _, part := range [][]byte{got[:size], got[auxAt:]} {
			if _, err := jpeg.Decode(bytes.NewReader(part)); err != nil {
				t.Error(err)
			}
		}
		exif := got[bytes.Index(got, []byte("Exif\x00\x00"))+6:]
		if h, ok := appleHDR(exif); !ok || h != [2]uint32{7844, 0} {
			t.Errorf("HDR values %v %v", h, ok)
		}
		want := int(o)
		if o == 1 {
			want = 0
		}
		if r, err := Detect(got); err != nil || !r.GainMap || r.Orientation != want || len(r.Details) != 0 {
			t.Errorf("%+v %v", r, err)
		}
	}
}

func TestKeepsGainMapHeadroomFromXMP(t *testing.T) {
	xmp := strings.Replace(testGainXMP, "65536", "131072", 1) + `<a HDRGainMap:HDRGainMapHeadroom="4.123456"/>`
	got, err := Clean(gainMapFile(colorJPEG(t), nil, grayJPEG(t, 4, 4), xmp))
	if err != nil || !bytes.Contains(got, []byte("HDRGainMapVersion>131072<")) || !bytes.Contains(got, []byte("HDRGainMapHeadroom>4.1234<")) {
		t.Fatalf("%q %v", got, err)
	}
	if err := VerifyClean(got); err != nil {
		t.Error(err)
	}
}

func TestDropsUnusableGainMaps(t *testing.T) {
	main := colorJPEG(t)
	good := appleEXIF(1, [2]uint32{1, 2}, [2]uint32{0, 1})
	for name, src := range map[string][]byte{
		"cropped picture": gainMapFile(main, good, grayJPEG(t, 16, 64), testGainXMP),
		"other shape":     gainMapFile(main, good, grayJPEG(t, 8, 1), testGainXMP),
		"no HDR values":   gainMapFile(main, nil, grayJPEG(t, 4, 4), testGainXMP),
		"zero divisor":    gainMapFile(main, appleEXIF(1, [2]uint32{1, 0}, [2]uint32{0, 1}), grayJPEG(t, 4, 4), testGainXMP),
		"negative value":  gainMapFile(main, appleEXIF(1, [2]uint32{1 << 31, 1}, [2]uint32{0, 1}), grayJPEG(t, 4, 4), testGainXMP),
		"unknown version": gainMapFile(main, good, grayJPEG(t, 4, 4), strings.Replace(testGainXMP, "65536", "99", 1)),
		"color map":       gainMapFile(main, good, main, testGainXMP),
		"Ultra HDR":       gainMapFile(main, []byte(xmpHeader+`<a hdrgm:Version="1.0"/>`), grayJPEG(t, 4, 4), "none"),
	} {
		if r, err := Detect(src); err != nil || !r.GainMap {
			t.Errorf("%s: not detected, %v", name, err)
		}
		if got, err := Clean(src); err != nil || !bytes.Equal(got, main) {
			t.Errorf("%s: unexpected output, %v", name, err)
		}
	}
	// Without an index, viewers do not look for a second picture.
	src := bytes.Replace(gainMapFile(main, good, grayJPEG(t, 4, 4), testGainXMP), []byte("MPF\x00"), []byte("none"), 1)
	if r, err := Detect(src); err != nil || r.GainMap {
		t.Error("reported a trailer as a gain map", err)
	}
	for i := range good {
		appleHDR(good[:i]) // must not panic
	}
}

func TestGainMapBounds(t *testing.T) {
	main := colorJPEG(t)
	exif := appleEXIF(1, [2]uint32{1, 2}, [2]uint32{0, 1})
	pic := gainPicture(grayJPEG(t, 4, 4), testGainXMP)
	for name, field := range map[string]int{"size": 46, "offset": 50, "count": 14} {
		src := indexedJPEG(binary.BigEndian, main, exif, pic)
		tiff := src[bytes.Index(src, []byte("MPF\x00"))+4:]
		binary.BigEndian.PutUint32(tiff[field:], uint32(len(pic)-1))
		if r, err := Detect(src); err != nil || r.GainMap {
			t.Errorf("%s reported map: %v", name, err)
		}
		if got, err := Clean(src); err != nil || !bytes.Equal(got, main) {
			t.Errorf("%s kept map: %v", name, err)
		}
	}
	src := indexedJPEG(binary.BigEndian, main, exif, []byte("\xff\xd8\xff\x00"), pic)
	if got, err := Clean(src); err != nil || !bytes.Contains(got, []byte(appleGainMap)) {
		t.Error("missed later map", err)
	}
	depth := grayJPEG(t, 8, 8)
	src = indexedJPEG(binary.BigEndian, main, exif, depth, nil, nil, nil, nil, nil, nil, nil, pic)
	entries := src[bytes.Index(src, []byte("MPF\x00"))+4+42:]
	for i := 1; i < 8; i++ {
		copy(entries[16*i:], entries[:16])
	}
	if got, err := Clean(src); err != nil || !bytes.Contains(got, []byte(appleGainMap)) {
		t.Error("duplicates hid later map", err)
	}
}

func TestGainMapSecondSOF(t *testing.T) {
	main, aux := colorJPEG(t), grayJPEG(t, 4, 4)
	i := bytes.Index(aux, []byte("\xff\xc0"))
	sof := aux[i : i+2+int(binary.BigEndian.Uint16(aux[i+2:]))]
	aux = bytes.Join([][]byte{aux[:2], jpegSegment(0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")), aux[2:i], sof, aux[i:]}, nil)
	got, err := Clean(gainMapFile(main, appleEXIF(1, [2]uint32{1, 2}, [2]uint32{0, 1}), aux, testGainXMP))
	if err != nil || !bytes.Equal(got, main) {
		t.Error("did not drop map", err)
	}
	if err := VerifyClean(got); err != nil {
		t.Error(err)
	}
}

func TestGainMapShapeOverflow(t *testing.T) {
	main := jpegScan{width: 49152, height: 57344}
	if main.sameShape(&jpegScan{width: 8192, height: 53248}) {
		t.Error("accepted different aspect ratio")
	}
}

func TestOtherIndexedGainMap(t *testing.T) {
	main, aux := colorJPEG(t), grayJPEG(t, 4, 4)
	exif := appleEXIF(1, [2]uint32{1, 2}, [2]uint32{0, 1})
	for _, marker := range [][]byte{jpegSegment(0xe1, []byte(xmpHeader+`<a hdrgm:Version="1.0"/>`)), jpegSegment(0xe2, []byte(isoGainMap))} {
		other := bytes.Join([][]byte{aux[:2], marker, aux[2:]}, nil)
		if r, err := Detect(indexedJPEG(binary.BigEndian, main, exif, other)); err != nil || !r.GainMap {
			t.Errorf("missed APP%x: %v", marker[1], err)
		}
		got, err := Clean(indexedJPEG(binary.BigEndian, main, exif, other, gainPicture(aux, testGainXMP)))
		if err != nil || !bytes.Contains(got, []byte(appleGainMap)) {
			t.Error("missed later Apple map", err)
		}
	}
}

// The main picture alone can show that a gain map is lost.
func TestOtherGainMapWithBrokenIndex(t *testing.T) {
	src := gainMapFile(colorJPEG(t), []byte(xmpHeader+`<a hdrgm:Version="1.0"/>`), grayJPEG(t, 4, 4), "none")
	tiff := bytes.Index(src, []byte("MPF\x00")) + 4
	for _, field := range []int{0, 10, 14, 34} { // header, tag, size and first offset
		broken := bytes.Clone(src)
		broken[tiff+field] ^= 0x7f
		if r, err := Detect(broken); err != nil || !r.GainMap {
			t.Errorf("field %d: not detected, %v", field, err)
		}
	}
}

func TestXMPNumberDelimiter(t *testing.T) {
	for input, want := range map[string]string{"65536junk": "", "2e9": "", "4.123456junk": "", "4.123456": "4.1234"} {
		if got := xmpNumber([]byte("HDRGainMap:value>"+input+"<"), "value"); got != want {
			t.Errorf("%s: got %q", input, got)
		}
	}
}

func TestPictureIndexSize(t *testing.T) {
	const limit = 1 << 32
	if pictureIndex(2, limit, 100) != nil || pictureIndex(2, 100, limit) != nil {
		t.Error("indexed unrepresentable size")
	}
	if pictureIndex(2, limit-1, limit-1) == nil {
		t.Error("rejected maximum size")
	}
}
