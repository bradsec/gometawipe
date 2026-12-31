package gometawipe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func words(ns ...uint32) []byte {
	var b []byte
	for _, n := range ns {
		b = binary.BigEndian.AppendUint32(b, n)
	}
	return b
}

func movie(brand string, wide, first bool, tags []byte) []byte {
	join := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
	secret := []byte("secret")
	ft := box("ftyp", join([]byte(brand), words(0)))
	if brand == "" {
		ft = box("wide", nil)
	}
	media := box("mdat", []byte("secretVIDsecretAUDsecret"))
	if wide {
		media = join(words(1), []byte("mdat"), words(0, uint32(len(media)+8)), media[8:])
	} else if first {
		clear(media[:4])
	}
	header := func(kind string, n int) []byte {
		if wide {
			n += 12
		}
		p := make([]byte, n)
		if wide {
			p[0] = 1
		}
		copy(p[4:], secret)
		return box(kind, p)
	}
	track := func(kind string, off uint32) []byte {
		codec, n := "avc1", 78
		switch kind {
		case "soun":
			codec, n = "mp4a", 28
		case "meta":
			codec, n = "mebx", 8
		}
		entry := make([]byte, n)
		entry[7] = 1
		if n >= 28 {
			copy(entry[12:], "priv")
		}
		if n == 78 {
			copy(entry[42:], secret)
			entry = join(entry, box("avcC", []byte("KEEP")), box("junk", secret))
		}
		offset := box("stco", words(0, 1, off))
		if wide {
			offset = box("co64", words(0, 1, 0, off))
		}
		stbl := box("stbl", join(box("stsd", join(words(0, 1), box(codec, entry))),
			box("stts", words(0, 1, 1, 10)),
			box("sgpd", join(words(1<<24), []byte("roll"), words(2, 1), []byte{0xff, 0xff})),
			box("sbgp", join(words(0), []byte("roll"), words(1, 1, 1))),
			box("stsc", words(0, 1, 1, 1, 1)),
			box("stsz", words(0, 0, 1, 3)), offset))
		dinf := box("dinf", box("dref", join(words(0, 1), box("url ", words(1)))))
		mdia := box("mdia", join(header("mdhd", 24), box("hdlr", join(words(0, 0), []byte(kind), words(0, 0, 0), secret)), box("minf", join(dinf, stbl))))
		return box("trak", join(header("tkhd", 84), mdia, box("tref", secret)))
	}
	moov := func(off uint32) []byte {
		return box("moov", join(header("mvhd", 100), track("vide", off), track("soun", off+9), track("meta", off+3), box("uuid", secret), tags))
	}
	prefix := join(ft, box("skip", secret), box("udta", box("\xa9nam", secret)))
	off := uint32(len(prefix) + len(media) - 18)
	if first {
		return join(prefix, moov(off+uint32(len(moov(0)))), media)
	}
	return join(prefix, media, moov(off))
}

func TestVideo(t *testing.T) {
	for _, brand := range []string{"qt  ", "isom", ""} {
		for _, wide := range []bool{true, false} {
			for _, first := range []bool{true, false} {
				src := movie(brand, wide, first, nil)
				r, err := Detect(src)
				format := "mov"
				if brand == "isom" {
					format = "mp4"
				}
				if err != nil || r.Format != format || !slices.Contains(r.Details, Field{"Video data tracks", "1"}) {
					t.Fatalf("Detect: %+v %v", r, err)
				}
				out, err := Clean(src)
				if err != nil || len(out) != len(src) || VerifyClean(out) != nil || VerifyClean(src) == nil {
					t.Fatal("clean/verify", err)
				}
				for _, s := range []string{"secret", "priv", "mebx", "junk", "tref"} {
					if bytes.Contains(out, []byte(s)) {
						t.Fatal("retained", s)
					}
				}
				for _, s := range []string{"VID", "AUD", "KEEP"} {
					if bytes.Index(out, []byte(s)) != bytes.Index(src, []byte(s)) {
						t.Fatal("changed", s)
					}
				}
				i := bytes.Index(src, []byte("VID"))
				if !bytes.Equal(out[i-6:i+18], []byte("\x00\x00\x00\x00\x00\x00VID\x00\x00\x00\x00\x00\x00AUD\x00\x00\x00\x00\x00\x00")) {
					t.Fatal("media gaps")
				}
				if r, err := Detect(out); err != nil || len(r.Details) != 0 {
					t.Fatal(r, err)
				}
			}
		}
	}
}

func TestVideoTags(t *testing.T) {
	iso := []byte("-27.500+153.000+12.0/")
	keys := box("keys", append(words(0, 1), box("mdta", []byte("com.apple.quicktime.location.ISO6709"))...))
	item := func(k string, v []byte) []byte { return box(k, box("data", append(words(1, 0), v...))) }
	for _, tag := range [][]byte{
		box("meta", append(keys, box("ilst", item(string(words(1)), iso))...)),
		box("udta", box("\xa9xyz", append(words(uint32(len(iso))<<16), iso...))),
		box("udta", box("loci", append(make([]byte, 8), words(153<<16, 0xffe48000, 12<<16)...))),
	} {
		tags := append(tag, box("meta", append(words(0), box("ilst", item("\xa9too", []byte("secret")))...))...)
		src := movie("mp42", false, false, append(tags, box("XMP_", []byte("<x>secret</x>"))...))
		r, err := Detect(src)
		if err != nil || !r.GPS || r.Location == nil || r.Location.Latitude != -27.5 || r.Location.Longitude != 153 || !r.XMP || !slices.Contains(r.Details, Field{"Video Software", "secret"}) {
			t.Fatalf("%+v %v %v", r, r.Location, err)
		}
		out, err := Clean(src)
		if err != nil || bytes.Contains(out, iso) || bytes.Contains(out, []byte("secret")) {
			t.Fatal(err)
		}
		if r, err := Detect(out); err != nil || r.GPS || r.XMP {
			t.Fatal(r, err)
		}
	}
}

func TestVideoReject(t *testing.T) {
	src := movie("mp41", false, false, nil)
	for _, brand := range []string{"heic", "avif", "mif1", "avis", "heix", "msf1"} {
		if _, err := Clean(movie(brand, false, false, nil)); err == nil {
			t.Fatal(brand)
		}
	}
	for _, pair := range [][2]string{{"uuid", "mvex"},
		{"uuid", "cmov"},
		{"uuid", "moov"},
		{"avc1", "encv"},
		{"mp4a", "enca"},
		{"junk", "sinf"},
		{"url \x00\x00\x00\x01", "url \x00\x00\x00\x00"}} {
		bad := bytes.Replace(src, []byte(pair[0]), []byte(pair[1]), 1)
		if _, err := Clean(bad); err == nil {
			t.Fatal(pair)
		}
	}
	if _, err := Clean(bytes.Replace(movie("qt  ", false, false, nil), []byte("vide"), []byte("soun"), 1)); err == nil {
		t.Fatal("accepted a MOV without a video track")
	}
	for _, kind := range []string{"stco", "stsc", "stsz", "stts", "stsd", "trak"} {
		bad := bytes.Clone(src)
		i := bytes.Index(bad, []byte(kind)) + 8
		if kind == "trak" {
			i -= 12
		}
		binary.BigEndian.PutUint32(bad[i:], 0xffffffff)
		if _, err := Clean(bad); err == nil {
			t.Fatal(kind)
		}
	}
	for _, suffix := range [][]byte{box("moof", nil), []byte("junk"), box("moov", nil)} {
		if _, err := Clean(append(bytes.Clone(src), suffix...)); err == nil {
			t.Fatal(suffix)
		}
	}
	for i := range src {
		_, _ = Detect(src[:i])
		if _, err := Clean(src[:i]); err == nil {
			t.Fatal(i)
		}
	}
}

func TestStreamVideo(t *testing.T) {
	for _, wide := range []bool{false, true} {
		src := movie("M4V ", wide, true, nil)
		want, err := Clean(src)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := StreamVideo(&out, bytes.NewReader(src), int64(len(src))); err != nil || !bytes.Equal(out.Bytes(), want) {
			t.Fatal("stream mismatch", err)
		}
		if err := StreamVideo(&out, bytes.NewReader(src[:len(src)-2]), int64(len(src))); err == nil {
			t.Fatal("accepted short reader")
		}
	}
}

func TestVideoOffsets(t *testing.T) {
	src := movie("isom", false, false, nil)
	i := bytes.Index(src, []byte("stco")) + 12
	j := bytes.LastIndex(src, []byte("stco")) + 12
	copy(src[j:j+4], src[i:i+4])
	out, err := Clean(src)
	if err != nil || !bytes.Contains(out, []byte("VID")) {
		t.Fatal("lost shared sample", err)
	}
	for _, off := range []uint32{1, uint32(len(src)), uint32(bytes.Index(src, []byte("moov")) - 5)} {
		binary.BigEndian.PutUint32(src[i:], off)
		if _, err := Clean(src); err == nil {
			t.Fatal("accepted offset", off)
		}
	}
}

func TestVideoTables(t *testing.T) {
	src := movie("qt  ", true, true, nil)
	for _, test := range []struct {
		kind   string
		offset int
		value  uint32
	}{
		{"sbgp", 12, 0xffffffff},
		{"sgpd", 16, 0xffffffff},
		{"sbgp", 16, 2},
		{"stsc", 12, 2},
		{"stsc", 16, 0},
		{"stsc", 20, 2},
		{"stsz", 12, 0xffffffff},
		{"stts", 12, 2},
		{"co64", 12, 0xffffffff},
		{"mdat", 4, 0xffffffff},
		{"mdhd", 4, 2 << 24},
	} {
		bad := bytes.Clone(src)
		binary.BigEndian.PutUint32(bad[bytes.Index(bad, []byte(test.kind))+test.offset:], test.value)
		if _, err := Clean(bad); err == nil {
			t.Fatal(test)
		}
	}
	if _, err := Clean(movie("M4A ", false, false, nil)); err == nil {
		t.Fatal("accepted audio")
	}
	audio := bytes.Replace(src, []byte("vide"), []byte("text"), 1)
	if _, err := Clean(audio); err == nil {
		t.Fatal("accepted file without video")
	}
	for i := range src {
		_, _ = Clean(src[:i])
		_, _ = Detect(src[:i])
	}
}

func TestVideoStructure(t *testing.T) {
	src := movie("isom", false, false, nil)
	for _, k := range []string{"mvhd", "tkhd", "mdhd", "stsd", "dref", "stco", "stsz", "stsc", "stts"} {
		bad := bytes.Replace(src, []byte(k), []byte("junk"), 1)
		if _, err := Clean(bad); err == nil {
			t.Errorf("accepted missing %s", k)
		}
	}
	for _, pair := range [][2]string{{"uuid", "mvhd"}, {"tref", "mdia"}, {"uuid", "mdia"}, {"junk", "wave"}} {
		if _, err := Clean(bytes.Replace(src, []byte(pair[0]), []byte(pair[1]), 1)); err == nil {
			t.Errorf("accepted invalid %s", pair[1])
		}
	}
}

func TestVideoLargePatch(t *testing.T) {
	src := movie("qt  ", true, false, nil)
	pad := 32768 - len(src) - 6
	src = append(src, box("udta", make([]byte, pad-8))...)
	src = append(src, box("uuid", bytes.Repeat([]byte("secret"), 12000))...)
	var buf bytes.Buffer
	out, err := Clean(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := StreamVideo(&buf, bytes.NewReader(src), int64(len(src))); err != nil || !bytes.Equal(out, buf.Bytes()) || string(out[32766:32770]) != "free" {
		t.Fatal("patch crossing block boundary", err)
	}
}

func TestVideoFields(t *testing.T) {
	var keys, items []byte
	for i, k := range []string{"make", "model", "software", "creationdate", "title", "author", "comment"} {
		keys = append(keys, box("mdta", []byte("com.apple.quicktime."+k))...)
		items = append(items, box(string(words(uint32(i+1))), box("data", append(words(1, 0), []byte("private")...)))...)
	}
	tag := box("meta", append(box("keys", append(words(0, 7), keys...)), box("ilst", items)...))
	src := movie("isom", false, false, tag)
	r, err := Detect(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Make", "Model", "Software", "CreateDate", "title", "creator", "Comment"} {
		if !slices.Contains(r.Details, Field{"Video " + label, "private"}) {
			t.Error(label)
		}
	}
	out, err := Clean(src)
	if err != nil || bytes.Contains(out, []byte("private")) {
		t.Fatal("retained keyed metadata", err)
	}
}

func TestVideoReportFlood(t *testing.T) {
	src := movie("qt  ", false, false, nil)
	i := bytes.LastIndex(src, []byte("trak")) - 4
	extra := bytes.Repeat(src[i:i+int(u32(src[i:]))], 4)
	for _, k := range []string{"\xa9mak", "\xa9mod", "\xa9swr", "\xa9mak"} {
		extra = append(extra, box(k, []byte("private"))...)
	}
	extra = append(extra, box("\xa9xyz", []byte("+27.0+153.0/"))...)
	src = append(src, extra...)
	pos := bytes.Index(src, []byte("moov")) - 4
	binary.BigEndian.PutUint32(src[pos:], uint32(len(src)-pos))
	r, err := Detect(src)
	if err != nil || !r.GPS || r.Location == nil {
		t.Fatal(err, r)
	}
	for _, want := range []Field{{"Video Make", "private"}, {"Video Model", "private"}, {"Video Software", "private"}, {"Video data tracks", "5"}} {
		if !slices.Contains(r.Details, want) {
			t.Error("missing", want, r.Details)
		}
	}
	for i, f := range r.Details {
		if slices.Contains(r.Details[:i], f) {
			t.Fatal("duplicate", f)
		}
	}
}

func TestVideoFragmented(t *testing.T) {
	src := movie("mp42", false, false, box("mvex", nil))
	clear(src[bytes.Index(src, []byte("stsz"))+12:][:4])
	if _, err := Clean(src); err == nil || !strings.Contains(err.Error(), "fragmented") {
		t.Fatal(err)
	}
}

func TestHiddenVideo(t *testing.T) {
	for _, wide := range []bool{false, true} {
		for _, test := range []struct {
			duration, offset uint32
			hidden           bool
		}{{9000, 0, false}, {8999, 0, true}, {10000, 4800, false}, {10000, 96000, true}} {
			src := movie("qt  ", wide, false, nil)
			skip := 16
			rows := words(0, 2, 3000, 0xffffffff, 65536, test.duration, test.offset, 65536)
			if wide {
				skip = 24
				rows = words(1<<24, 2, 0, 3000, 0xffffffff, 0xffffffff, 65536, 0, test.duration, 0, test.offset, 65536)
			}
			edit := box("edts", box("elst", rows))
			binary.BigEndian.PutUint32(src[bytes.Index(src, []byte("mvhd"))+skip:], 1000)
			md := src[bytes.Index(src, []byte("mdhd"))+skip:]
			if wide {
				copy(md, words(48000, 0, 480000))
			} else {
				copy(md, words(48000, 480000))
			}
			for _, k := range []string{"moov", "trak"} {
				p := src[bytes.Index(src, []byte(k))-4:]
				binary.BigEndian.PutUint32(p, uint32(u32(p))+uint32(len(edit)))
			}
			i := bytes.Index(src, []byte("mdia")) - 4
			src = slices.Insert(src, i, edit...)
			out, err := Clean(src)
			if err != nil {
				t.Fatal(err)
			}
			for _, data := range [][]byte{src, out} {
				r, err := Detect(data)
				b, _ := json.Marshal(r)
				if err != nil || !bytes.Contains(b, []byte(fmt.Sprintf(`"hidden_video":%t`, test.hidden))) {
					t.Fatalf("wide %v %+v %v %s", wide, test, err, b)
				}
			}
		}
	}
}

func TestVideoReader(t *testing.T) {
	src := movie("qt  ", false, true, nil)
	out, err := Clean(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{src, out} {
		reader := bytes.NewReader(data)
		r, err := DetectVideo(reader, reader.Size())
		want, _ := Detect(data)
		if err != nil || !reflect.DeepEqual(r, want) {
			t.Fatal(err, r, want)
		}
		if err := VerifyVideo(reader, reader.Size()); (err == nil) != bytes.Equal(data, out) {
			t.Fatal(err)
		}
	}
	out[bytes.Index(src, []byte("VID"))-1] = 1
	if err := VerifyVideo(bytes.NewReader(out), int64(len(out))); !errors.Is(err, errMetadata) {
		t.Fatal(err)
	}
	for _, s := range []string{"", "<svg/>", "<svgfree></svg>", "arbitrary data"} {
		if _, err := DetectVideo(strings.NewReader(s), int64(len(s))); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatal(s, err)
		}
	}
}

func TestVideoSparse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires implicit sparse file support")
	}
	f, err := os.CreateTemp(t.TempDir(), "movie")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const gap = int64(1) << 32
	src := movie("qt  ", true, false, nil)
	m := bytes.Index(src, []byte("mdat"))
	payload := m + 12
	binary.BigEndian.PutUint64(src[m+4:], uint64(gap)+40)
	for p := src[payload:]; ; {
		i := bytes.Index(p, []byte("co64"))
		if i < 0 {
			break
		}
		p = p[i+12:]
		binary.BigEndian.PutUint64(p, uint64(gap)+binary.BigEndian.Uint64(p))
		p = p[8:]
	}
	if _, err := f.Write(src[:payload]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(src[payload:], gap+int64(payload)); err != nil {
		t.Skip("large sparse files unavailable", err)
	}
	r, err := DetectVideo(f, gap+int64(len(src)))
	if err != nil || r.Format != "mov" {
		t.Fatal(err, r)
	}
}

func TestVideoColorProfile(t *testing.T) {
	src := movie("qt  ", false, false, nil)
	// The movie header follows the media, so growing it moves no samples.
	with := func(kind string, payload []byte) []byte {
		out := bytes.Clone(src)
		colr := box("colr", append([]byte(kind), payload...))
		for _, name := range []string{"moov", "trak", "mdia", "minf", "stbl", "stsd", "avc1"} {
			size := out[bytes.Index(out, []byte(name))-4:]
			binary.BigEndian.PutUint32(size, binary.BigEndian.Uint32(size)+uint32(len(colr)))
		}
		return slices.Insert(out, bytes.Index(out, []byte("junk"))-4, colr...)
	}
	for _, kind := range []string{"prof", "rICC", "none"} {
		icc := privateICC(profileP3)
		dirty := with(kind, icc)
		want := profileP3
		if kind == "none" {
			want = ""
		}
		if r, err := Detect(dirty); err != nil || r.ColorProfile != want {
			t.Errorf("%s: detected %q, %v", kind, r.ColorProfile, err)
		}
		out, err := Clean(dirty)
		if err != nil || len(out) != len(dirty) || VerifyClean(out) != nil {
			t.Fatal(kind, err)
		}
		if bytes.Contains(out, []byte("colr")) || bytes.Contains(out, icc[:64]) {
			t.Error("retained", kind)
		}
		if r, err := Detect(out); err != nil || r.ColorProfile != "" {
			t.Errorf("%s: remaining %q, %v", kind, r.ColorProfile, err)
		}
		// The profile alone must fail verification.
		i := bytes.Index(dirty, []byte("colr"))
		copy(out[i:], dirty[i:i+4+4+len(icc)])
		if VerifyClean(out) == nil {
			t.Error("verified with profile", kind)
		}
	}
	for _, kind := range []string{"nclx", "nclc"} {
		out, err := Clean(with(kind, []byte("\x00\x01\x00\x01\x00\x01\x80")))
		if err != nil || !bytes.Contains(out, []byte("colr"+kind+"\x00\x01\x00\x01\x00\x01\x80")) {
			t.Error("changed", kind, err)
		}
	}
}
