package gometawipe

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

type testItem struct {
	kind, content string
	data          []byte
	props         []byte
	describes     uint16
	cut           int // splits the data into two extents
}

// heifFile stores the items in one mdat, with 6 unused bytes before them.
func heifFile(brand string, props [][]byte, items []testItem, extra ...[]byte) []byte {
	be := binary.BigEndian
	build := func(base int) []byte {
		iinf := be.AppendUint16(make([]byte, 4), uint16(len(items)))
		iloc := be.AppendUint16([]byte{0, 0, 0, 0, 0x44, 0}, uint16(len(items)))
		ipma := be.AppendUint32(make([]byte, 4), uint32(len(items)))
		iref := make([]byte, 4)
		var media []byte
		for i, item := range items {
			id := uint16(i + 1)
			info := append(be.AppendUint16([]byte{2, 0, 0, 0}, id), 0, 0)
			info = append(append(info, item.kind...), "secret name\x00"...)
			if item.kind == "mime" {
				info = append(append(info, item.content...), 0)
			}
			iinf = append(iinf, box("infe", info)...)
			extents := [][]byte{item.data}
			if item.cut > 0 {
				extents = [][]byte{item.data[:item.cut], item.data[item.cut:]}
			}
			iloc = append(be.AppendUint16(iloc, id), 0, 0, 0, byte(len(extents)))
			for i, p := range extents {
				if i > 0 {
					media = append(media, "gap"...)
				}
				iloc = be.AppendUint32(be.AppendUint32(iloc, uint32(base+len(media))), uint32(len(p)))
				media = append(media, p...)
			}
			ipma = append(append(be.AppendUint16(ipma, id), byte(len(item.props))), item.props...)
			if item.describes != 0 {
				iref = append(iref, box("cdsc", be.AppendUint16(append(be.AppendUint16(nil, id), 0, 1), item.describes))...)
			}
		}
		meta := join(make([]byte, 4), box("hdlr", append([]byte("\x00\x00\x00\x00\x00\x00\x00\x00pict"), append(make([]byte, 12), "secret\x00"...)...)),
			box("pitm", []byte{0, 0, 0, 0, 0, 1}), box("iloc", iloc), box("iinf", iinf), box("iref", iref),
			box("iprp", join(box("ipco", join(props...)), box("ipma", ipma))), box("xml ", []byte("\x00\x00\x00\x00<x>secret</x>")))
		return join(box("ftyp", []byte(brand+"\x00\x00\x00\x00mif1"+brand)), box("meta", meta), box("mdat", append([]byte("secret"), media...)), join(extra...))
	}
	first := build(0)
	return build(bytes.Index(first, []byte("mdat")) + 10)
}

func TestCleanHEIF(t *testing.T) {
	tiff := appleEXIF(6, [2]uint32{1, 2}, [2]uint32{0, 1})
	exif := join([]byte("\x00\x00\x00\x06"), tiff, []byte("secret"))
	gain := `<x:xmpmeta xmlns:x="adobe:ns:meta/" x:xmptk="secret"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:HDRGainMap="http://ns.apple.com/HDRGainMap/1.0/"><HDRGainMap:HDRGainMapVersion>65536</HDRGainMap:HDRGainMapVersion><secret/></rdf:Description></rdf:RDF></x:xmpmeta>`
	note := join([]byte{0, 0, 0, 27, 0x4e, 1, 5, 22}, []byte("0123456789abcdefsecret"), []byte{0x80})
	hvcc := append(make([]byte, 21), 3, 0)
	icc := append(privateICC(profileP3), make([]byte, 200)...)
	props := [][]byte{
		box("hvcC", hvcc), box("ispe", make([]byte, 12)), box("irot", []byte{3}), box("colr", append([]byte("prof"), icc...)),
		box("auxC", []byte("\x00\x00\x00\x00"+appleGainMap+"\x00")), box("udes", []byte("\x00\x00\x00\x00secret")),
	}
	picture := join([]byte{0, 0, 0, 3, 0x26, 1, 7}, note)
	items := []testItem{
		{kind: "hvc1", data: picture, props: []byte{0x81, 2, 0x83, 4, 6}},
		{kind: "hvc1", data: []byte{0, 0, 0, 3, 0x26, 1, 8}, props: []byte{0x81, 2, 5}},
		{kind: "Exif", data: exif, describes: 1},
		{kind: "mime", content: "application/rdf+xml", data: []byte(gain), describes: 2},
		{kind: "mime", content: "application/rdf+xml", data: []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><secret/></x:xmpmeta>`), describes: 1},
		{kind: "mime", content: "text/secret", data: []byte("secret")},
	}
	src := heifFile("heic", props, items, box("uuid", []byte("0123456789abcdefsecret")), []byte("secret trailer"))
	r, err := Detect(src)
	if err != nil || r.Format != "heic" || !r.EXIF || !r.XMP || !r.GainMap || r.Orientation != 0 || r.ColorProfile != profileP3 {
		t.Fatalf("%+v %v", r, err)
	}
	got, err := Clean(src)
	if err != nil || VerifyClean(got) != nil {
		t.Fatal(err, VerifyClean(got))
	}
	if bytes.Contains(got, []byte("secret")) || len(got) >= len(src) || !bytes.HasPrefix(src[len(got):], []byte("\x00\x00\x00\x1euuid")) {
		t.Fatalf("%d of %d bytes: %q", len(got), len(src), got)
	}
	// The pictures stay in the same place. Only the note inside the first one is blank.
	at := bytes.Index(src, picture)
	want := bytes.Clone(picture)
	for i := len(picture) - 23; i < len(picture)-1; i++ {
		want[i] = 0xff
	}
	if !bytes.Equal(got[at:at+len(want)], want) || !bytes.Equal(got[at+len(picture):at+len(picture)+7], items[1].data) {
		t.Fatalf("%x", got[at:at+len(picture)+7])
	}
	if r, err := Detect(got); err != nil || !r.GainMap || r.XMP || r.ColorProfile != profileP3 || len(r.Details) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	i := bytes.Index(got, []byte("Exif\x00\x00MM"))
	if values, ok := appleHDR(got[i+6:]); !ok || values != [2]uint32{makerScale / 2, 0} {
		t.Fatal("lost the HDR values", values, ok)
	}
	if !strings.Contains(string(got), "HDRGainMapVersion>65536<") {
		t.Fatal("lost the gain map version")
	}

	// Without a gain map nothing in the EXIF is needed.
	plain, err := Clean(heifFile("avif", [][]byte{box("ispe", make([]byte, 12))}, []testItem{{kind: "av01", data: []byte("picture")}, {kind: "Exif", data: exif}}))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Detect(plain); err != nil || r.Format != "avif" || r.EXIF || len(r.Details) != 0 || !bytes.Contains(plain, []byte("picture")) {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestHEIFReject(t *testing.T) {
	picture := testItem{kind: "hvc1", data: []byte("picture")}
	good := heifFile("heic", nil, []testItem{picture, {kind: "Exif", data: []byte("0123456789")}})
	if _, err := Clean(good); err != nil {
		t.Fatal(err)
	}
	replace := func(old, new string) []byte { return bytes.Replace(good, []byte(old), []byte(new), 1) }
	overlap := bytes.Clone(good)
	i := bytes.Index(overlap, []byte("iloc")) + 12 // the first item
	copy(overlap[i+14+6:i+14+14], overlap[i+6:i+14])
	outside := bytes.Clone(good)
	copy(outside[i+6:], "\x00\x00\x00\x00")
	for name, src := range map[string][]byte{
		"item type": replace("hvc1", "jpeg"), "no picture": replace("hvc1", "Exif"), "sequence": append(bytes.Clone(good), box("moov", nil)...),
		"metadata over picture": overlap, "picture outside the media": outside, "no properties": replace("iprp", "junk"),
		"protected": replace("xml ", "ipro"), "essential property": heifFile("heic", [][]byte{box("abcd", nil)}, []testItem{{kind: "hvc1", data: []byte("x"), props: []byte{0x81}}}),
	} {
		if _, err := Clean(src); err == nil {
			t.Errorf("%s: Clean() = nil error", name)
		}
	}
	for i := range len(good) {
		if _, err := Clean(good[:i]); err == nil {
			t.Fatalf("Clean() accepted truncation at %d", i)
		}
	}
}

func TestCleanJXL(t *testing.T) {
	head := join([]byte(jxlStart), box("ftyp", []byte("jxl \x00\x00\x00\x00jxl ")))
	picture := box("jxlc", []byte("\xff\x0apicture"))
	src := join(head, box("Exif", append(make([]byte, 4), orientedEXIF(6)...)), box("xml ", []byte("<x>secret</x>")), box("jbrd", []byte("secret")),
		picture, box("brob", []byte("xml secret")))
	got, err := Clean(src)
	if want := join(head, picture); err != nil || !bytes.Equal(got, want) || VerifyClean(got) != nil {
		t.Fatalf("%q %v", got, err)
	}
	if r, err := Detect(src); err != nil || r.Format != "jxl" || !r.EXIF || !r.XMP || r.Orientation != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := Clean(join(head, box("jxll", []byte{5}))); err == nil {
		t.Fatal("accepted a file without a picture")
	}
}

func TestCleanAnimatedPNG(t *testing.T) {
	p := fixture(t, "png")
	pngPart := func(kind string, n int) []byte { return pngChunk(kind, make([]byte, n)) }
	want := join(p[:33], pngPart("acTL", 8), pngPart("fcTL", 26), p[33:len(p)-12], pngPart("fcTL", 26), pngPart("fdAT", 9), p[len(p)-12:])
	src := join(want[:33], pngChunk("tEXt", []byte("Comment\x00secret")), want[33:])
	if got, err := Clean(src); err != nil || !bytes.Equal(got, want) || VerifyClean(got) != nil {
		t.Fatal(len(got), len(want), err)
	}
	stray := join(p[:len(p)-12], pngPart("fdAT", 9), p[len(p)-12:])
	if got, err := Clean(stray); err != nil || !bytes.Equal(got, p) {
		t.Fatal("kept frames that no viewer shows", err)
	}
}

func TestCleanAIFF(t *testing.T) {
	be := binary.BigEndian
	part := func(kind, data string) []byte {
		return append(append(be.AppendUint32([]byte(kind), uint32(len(data))), data...), make([]byte, len(data)&1)...)
	}
	file := func(parts ...[]byte) []byte {
		p := join(parts...)
		return join([]byte("FORM"), be.AppendUint32(nil, uint32(len(p)+4)), []byte("AIFF"), p)
	}
	format, sound := part("COMM", string(make([]byte, 18))), part("SSND", "\x00\x00\x00\x00\x00\x00\x00\x00sound")
	src := file(part("NAME", "Song"), format, part("ANNO", "secret"), sound, part("ID3 ", string(id3Tag(3, id3Frame("TPE1", "\x00Me")))))
	checkAudio(t, "aiff", src, file(format, sound), Field{"Audio title", "Song"}, Field{"Audio Comment", "secret"}, Field{"Audio Artist", "Me"})
	if _, err := Clean(file(format)); err == nil {
		t.Fatal("accepted a file without sound")
	}
}

func TestCleanAAC(t *testing.T) {
	frame := []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x7f, 0xfc, 1, 2, 3, 4}
	sound := bytes.Repeat(frame, 3)
	checkAudio(t, "aac", join(id3Tag(4, id3Frame("TIT2", "\x00Song")), sound, id3v1("Name")), sound, Field{"Audio title", "Song"})
	for _, bad := range [][]byte{join(sound, []byte("private")), sound[:len(sound)-1]} {
		if _, err := Clean(bad); err == nil {
			t.Fatal("accepted damaged AAC")
		}
	}
}

func mkv(id uint32, parts ...[]byte) []byte {
	head := binary.BigEndian.AppendUint32(nil, id)
	p := join(parts...)
	return join(bytes.TrimLeft(head, "\x00"), []byte{0x40 | byte(len(p)>>8), byte(len(p))}, p)
}

func mkvFile(segment ...[]byte) []byte {
	return join(mkv(0x1a45dfa3, mkv(0x4282, []byte("webm"))), mkv(mkvSegment, segment...))
}

func TestCleanMatroska(t *testing.T) {
	text := func(s string) []byte { return []byte(s) }
	seek := func(id string) []byte { return mkv(0x4dbb, mkv(0x53ab, text(id)), mkv(0x53ac, []byte{1})) }
	tag := func(name, value string) []byte { return mkv(0x67c8, mkv(0x45a3, text(name)), mkv(0x4487, text(value))) }
	track := mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x73c5, text("randomid")), mkv(0x83, []byte{1}), mkv(0x536e, text("secret")), mkv(0x86, text("V_VP9")))
	frame := mkv(0xa3, []byte{0x81, 0, 0, 0x80}, text("picture"))
	src := mkvFile(mkv(mkvSeekHead, seek("\x16\x54\xae\x6b"), seek("\x12\x54\xc3\x67")),
		mkv(mkvInfo, mkv(0x2ad7b1, []byte{15, 66, 64}), mkv(0x7ba9, text("secret")), mkv(0x4d80, text("secret app")), mkv(0x4461, make([]byte, 8))),
		mkv(mkvTracks, track), mkv(mkvCluster, mkv(0xe7, []byte{0}), frame, mkv(0x4bcd, text("secret"))),
		mkv(mkvTags, mkv(0x7373, tag("ARTIST", "secret me"), tag("LOCATION", "+12.5-045.25/"), tag("DURATION", "1"))),
		mkv(mkvFiles, mkv(0x61a7, mkv(0x466e, text("secret.ttf")))))
	r, err := Detect(src)
	if err != nil || r.Format != "webm" || r.Location == nil || r.Location.Longitude != -45.25 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, f := range []Field{{"Video title", "secret"}, {"Video Software", "secret app"}, {"Video Artist", "secret me"},
		{"Video CreateDate", "2001-01-01T00:00:00Z"}, {"Video attached file", "secret.ttf"}} {
		if !slices.Contains(r.Details, f) {
			t.Errorf("missing %v in %v", f, r.Details)
		}
	}
	got, err := Clean(src)
	if err != nil || VerifyClean(got) != nil || len(got) != len(src) {
		t.Fatal(err, VerifyClean(got))
	}
	if bytes.Contains(got, text("secret")) || bytes.Contains(got, text("randomid")) || bytes.Index(got, frame) != bytes.Index(src, frame) {
		t.Fatalf("%q", got)
	}
	if r, err := Detect(got); err != nil || len(r.Details) != 0 || r.GPS {
		t.Fatalf("%+v %v", r, err)
	}
	for i := range len(src) {
		if _, err := Clean(src[:i]); err == nil {
			t.Fatalf("Clean() accepted truncation at %d", i)
		}
	}

	// Browsers record without knowing the lengths.
	cluster := join(text("\x1f\x43\xb6\x75\x01\xff\xff\xff\xff\xff\xff\xff"), mkv(0xe7, []byte{0}), frame)
	live := join(mkv(0x1a45dfa3, mkv(0x4282, text("webm"))), text("\x18\x53\x80\x67\x01\xff\xff\xff\xff\xff\xff\xff"),
		mkv(mkvTracks, track), cluster, cluster, mkv(mkvTags, mkv(0x7373, tag("ARTIST", "secret"))))
	if got, err := Clean(live); err != nil || bytes.Contains(got, text("secret")) || bytes.Count(got, frame) != 2 {
		t.Fatalf("%q %v", got, err)
	}
	unknown := mkvFile(mkv(mkvTracks, track), mkv(mkvCluster, mkv(0xa3, []byte{0x82, 0, 0, 0x80}, text("picture"))))
	if _, err := Clean(unknown); err == nil {
		t.Fatal("accepted media without a track")
	}
}

func TestMatroskaVorbis(t *testing.T) {
	header := append([]byte("\x03vorbis"), append(vorbis("secret app", "ARTIST=secret"), 1)...)
	private := join([]byte{2, 2, byte(len(header))}, []byte("id"), header, []byte("setup"))
	track := mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x86, []byte("A_VORBIS")), mkv(0x63a2, private))
	src := mkvFile(mkv(mkvTracks, track), mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80}, []byte("sound"))))
	got, err := Clean(src)
	if err != nil || VerifyClean(got) != nil || bytes.Contains(got, []byte("secret")) || !bytes.Contains(got, []byte("setup")) || len(got) != len(src) {
		t.Fatalf("%q %v", got, err)
	}
}
