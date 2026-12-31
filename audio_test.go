package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// mp3Audio returns n MPEG-1 layer III frames of 417 bytes at 128 kbit/s.
func mp3Audio(n int) []byte {
	frame := append([]byte{0xff, 0xfb, 0x90, 0x64}, bytes.Repeat([]byte{0x55}, 413)...)
	return bytes.Repeat(frame, n)
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func id3Tag(version byte, frames ...[]byte) []byte {
	body := append(join(frames...), make([]byte, 20)...)
	return join([]byte{'I', 'D', '3', version, 0, 0}, syncsafe(len(body)), body)
}

func id3Frame(id, data string) []byte {
	return join([]byte(id), binary.BigEndian.AppendUint32(nil, uint32(len(data))), []byte{0, 0}, []byte(data))
}

func id3v1(title string) []byte {
	tag := make([]byte, 128)
	copy(tag, "TAG"+title)
	return tag
}

func apeTag(key, value string) []byte {
	le := binary.LittleEndian
	item := join(le.AppendUint32(nil, uint32(len(value))), make([]byte, 4), []byte(key), []byte{0}, []byte(value))
	edge := func(flags uint32) []byte {
		p := le.AppendUint32([]byte("APETAGEX"), 2000)
		p = le.AppendUint32(p, uint32(len(item)+32))
		p = le.AppendUint32(p, 1)
		return append(le.AppendUint32(p, flags), make([]byte, 8)...)
	}
	return join(edge(0xa0000000), item, edge(0x80000000))
}

func flacBlock(kind byte, data []byte) []byte {
	return append([]byte{kind, 0, byte(len(data) >> 8), byte(len(data))}, data...)
}

func vorbis(vendor string, comments ...string) []byte {
	le := binary.LittleEndian
	p := append(le.AppendUint32(nil, uint32(len(vendor))), vendor...)
	p = le.AppendUint32(p, uint32(len(comments)))
	for _, c := range comments {
		p = append(le.AppendUint32(p, uint32(len(c))), c...)
	}
	return p
}

// flacAudio returns a frame of silence: 192 samples, mono, 16 bits.
func flacAudio() []byte { return flacFrame(0, 0) }

func flacFrame(number byte, sample uint16) []byte {
	head := []byte{0xff, 0xf8, 0x19, 0x08, number}
	var crc8 byte
	for _, b := range head {
		crc8 ^= b
		for range 8 {
			carry := crc8 >> 7
			crc8 = crc8<<1 ^ carry*7
		}
	}
	p := append(head, crc8, 0, byte(sample>>8), byte(sample))
	var crc uint16
	for _, b := range p {
		crc ^= uint16(b) << 8
		for range 8 {
			carry := crc >> 15
			crc = crc<<1 ^ carry*0x8005
		}
	}
	return binary.BigEndian.AppendUint16(p, crc)
}

func riffChunk(kind string, data []byte) []byte {
	p := binary.LittleEndian.AppendUint32([]byte(kind), uint32(len(data)))
	p = append(p, data...)
	return append(p, make([]byte, len(data)&1)...)
}

func wav(chunks ...[]byte) []byte {
	return riffChunk("RIFF", append([]byte("WAVE"), join(chunks...)...))
}

var (
	wavFormat = riffChunk("fmt ", []byte{1, 0, 1, 0, 0x40, 0x1f, 0, 0, 0x80, 0x3e, 0, 0, 2, 0, 16, 0})
	wavData   = riffChunk("data", []byte("SOUND"))
	flacInfo  = make([]byte, 34)
	flacClean = join([]byte("fLaC"), flacBlock(0x80, flacInfo), flacAudio())
)

func checkAudio(t *testing.T, format string, src, want []byte, details ...Field) Report {
	t.Helper()
	r, err := Detect(src)
	if err != nil || r.Format != format {
		t.Fatalf("Detect() format %q, error %v; want %q", r.Format, err, format)
	}
	for _, f := range details {
		if !slices.Contains(r.Details, f) {
			t.Errorf("Detect() details %q lack %q", r.Details, f)
		}
	}
	before := bytes.Clone(src)
	got, err := Clean(src)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Clean() returned %d bytes, %v; want %d bytes", len(got), err, len(want))
	}
	if !bytes.Equal(src, before) {
		t.Error("Clean() changed its input")
	}
	if err := VerifyClean(got); err != nil {
		t.Error("VerifyClean(clean):", err)
	}
	if !bytes.Equal(src, want) && VerifyClean(src) == nil {
		t.Error("VerifyClean(dirty) = nil")
	}
	if r, err := Detect(got); err != nil || len(r.Details) != 0 || r.C2PA || r.XMP || r.GPS {
		t.Errorf("Detect(clean) = %+v, %v", r, err)
	}
	return r
}

func TestCleanMP3(t *testing.T) {
	audio := mp3Audio(5)
	utf16 := "\x01\xff\xfeZ\x00o\x00\xeb\x00"
	full := id3Tag(3,
		id3Frame("TPE1", utf16), id3Frame("TIT2", "\x00Song"), id3Frame("TSSE", "\x03Encoder 1"),
		id3Frame("COMM", "\x00eng\x00made with suno; id=1"), id3Frame("TXXX", "\x03prompt\x00{\"a\":1}"),
		id3Frame("APIC", "\x00image/jpeg\x00\x03\x00JPEG"), id3Frame("PRIV", "XMP\x00<x>private</x>"),
		id3Frame("POPM", "me@example.com\x00\x01"))
	r := checkAudio(t, "mp3", join(full, audio), audio,
		Field{"Audio Artist", "Zoë"}, Field{"Audio title", "Song"}, Field{"Audio Software", "Encoder 1"},
		Field{"Audio Comment", "made with suno; id=1"}, Field{"Audio prompt", `{"a":1}`},
		Field{"Audio artwork", "present"}, Field{"Audio Account", "me@example.com"})
	if !r.XMP {
		t.Error("missed XMP")
	}
	lyrics := []byte("LYRICSBEGININD0000200LYR00005words")
	lyrics = append(lyrics, "000034LYRICS200"...)
	footer := id3Tag(4, id3Frame("TIT2", "\x03End"))
	footer[5] |= 0x10
	footer = append(footer, append([]byte("3DI"), footer[3:10]...)...)
	for name, src := range map[string][]byte{
		"clean":                  audio,
		"v1":                     join(audio, id3v1("Name")),
		"enhanced v1":            join(audio, append([]byte("TAG+"), make([]byte, 223)...), id3v1("Name")),
		"APE and v1":             join(audio, apeTag("Artist", "Me"), id3v1("Name")),
		"APE first":              join(full, apeTag("Artist", "Me"), audio),
		"lyrics":                 join(audio, lyrics, id3v1("Name")),
		"old lyrics":             join(audio, []byte("LYRICSBEGINwordsLYRICSEND"), id3v1("Name")),
		"appended v2":            join(audio, footer),
		"two leading tags":       join(full, full, audio),
		"padding":                join(full, make([]byte, 99999), audio, make([]byte, 99999)),
		"unknown trailer":        join(audio, []byte("private notes")),
		"unknown leader":         join(full, []byte("private notes"), audio),
		"tags between songs":     join(mp3Audio(2), id3v1("Name"), full, mp3Audio(3)),
		"text between songs":     join(mp3Audio(2), []byte("private"), mp3Audio(3)),
		"truncated frame":        join(audio, mp3Audio(1)[:300]),
		"truncated frame and v1": join(audio, mp3Audio(1)[:300], id3v1("Name")),
		"truncated then tag":     join(mp3Audio(2), mp3Audio(1)[:300], full, mp3Audio(3)),
	} {
		t.Run(name, func(t *testing.T) { checkAudio(t, "mp3", src, audio) })
	}
}

func TestMP3Tags(t *testing.T) {
	big := "\x03" + strings.Repeat("x", 200)
	for name, c := range map[string]struct {
		tag  []byte
		want Field
	}{
		"2.2":            {id3Tag(2, []byte("TP1\x00\x00\x03\x00Me")), Field{"Audio Artist", "Me"}},
		"2.4 synchsafe":  {id3Tag(4, join([]byte("TENC"), syncsafe(201), []byte{0, 0}, []byte(big)), id3Frame("TPE1", "\x03Me")), Field{"Audio Artist", "Me"}},
		"2.4 plain size": {id3Tag(4, id3Frame("TENC", big), id3Frame("TPE1", "\x03Me")), Field{"Audio Artist", "Me"}},
		"several values": {id3Tag(4, id3Frame("TPE1", "\x03Me\x00You\x00")), Field{"Audio Artist", "Me; You"}},
		"link":           {id3Tag(3, id3Frame("WXXX", "\x00site\x00https://example.com")), Field{"Audio Link", "https://example.com"}},
		"other frame":    {id3Tag(3, id3Frame("MCDI", "disc")), Field{"Audio MCDI", "present"}},
		"attachment":     {id3Tag(3, id3Frame("GEOB", "\x00text/plain\x00notes.txt\x00\x00hello")), Field{"Audio attached file", "notes.txt"}},
	} {
		t.Run(name, func(t *testing.T) { checkAudio(t, "mp3", join(c.tag, mp3Audio(2)), mp3Audio(2), c.want) })
	}
	checkAudio(t, "mp3", join(mp3Audio(2), apeTag("Artist", "Me")), mp3Audio(2), Field{"Audio Artist", "Me"})
	checkAudio(t, "mp3", join(mp3Audio(2), id3v1("Name")), mp3Audio(2), Field{"Audio title", "Name"})
}

func TestMP3Rejects(t *testing.T) {
	noise := bytes.Repeat([]byte("noise"), 20000)
	for name, src := range map[string][]byte{
		"tag only":          id3Tag(3),
		"truncated tag":     id3Tag(3, id3Frame("TIT2", "\x00Song"))[:20],
		"one header":        {0xff, 0xfb, 0x90, 0x64},
		"tagged AAC":        join(id3Tag(3), []byte("\xff\xf1\x50\x80\x01\x7f\xfc")),
		"free format":       bytes.ReplaceAll(mp3Audio(5), []byte{0xfb, 0x90}, []byte{0xfb, 0x00}),
		"large gap":         join(mp3Audio(3), noise, mp3Audio(3)),
		"large end":         join(mp3Audio(3), noise),
		"UTF-16 byte order": []byte("\xff\xfeh\x00i\x00"),
	} {
		if out, err := Clean(src); err == nil {
			t.Errorf("%s: Clean() returned %d bytes; want an error", name, len(out))
		}
	}
}

func TestCleanFLAC(t *testing.T) {
	seek := make([]byte, 18)
	comments := vorbis("Lavf61", "ARTIST=Me", "workflow={}", "Description=Home", "METADATA_BLOCK_PICTURE=AAAA")
	src := join(id3Tag(3, id3Frame("TIT2", "\x00Song")), []byte("fLaC"), flacBlock(0, flacInfo), flacBlock(4, comments),
		flacBlock(2, []byte("riffprivate")), flacBlock(3, seek), flacBlock(5, []byte("disc")), flacBlock(6, []byte("JPEG")),
		flacBlock(0x81, make([]byte, 40)), flacAudio(), flacAudio(), make([]byte, 9), apeTag("Artist", "You"), id3v1("Name"))
	// Zeros after the sound can be part of its checksum.
	want := join([]byte("fLaC"), flacBlock(0, flacInfo), flacBlock(0x83, seek), flacAudio(), flacAudio(), make([]byte, 9))
	checkAudio(t, "flac", src, want, Field{"Audio Artist", "Me"}, Field{"Audio Software", "Lavf61"},
		Field{"Audio workflow", "{}"}, Field{"Audio Description", "Home"}, Field{"Audio artwork", "present"}, Field{"Audio title", "Song"})
	checkAudio(t, "flac", flacClean, flacClean)

	// The speaker layout affects playback, so it survives without its neighbours.
	mask := flacBlock(0x84, vorbis("private", "ARTIST=Me", "waveformatextensible_channel_mask=0x0008"))
	kept := flacBlock(0x84, vorbis("", "WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x8"))
	head := join([]byte("fLaC"), flacBlock(0, flacInfo))
	checkAudio(t, "flac", join(head, mask, flacAudio()), join(head, kept, flacAudio()))

	damaged := bytes.Clone(flacClean)
	damaged[len(damaged)-4] ^= 1
	for name, src := range map[string][]byte{
		"damaged": damaged, "unknown trailer": append(bytes.Clone(flacClean), "private"...), "no audio": flacClean[:42],
		"no stream info": join([]byte("fLaC"), flacBlock(0x84, vorbis("")), flacAudio()),
	} {
		if _, err := Clean(src); err == nil {
			t.Errorf("%s: Clean() = nil error", name)
		}
	}
	for i := range flacClean {
		if _, err := Clean(flacClean[:i]); err == nil {
			t.Fatalf("Clean() accepted truncation at %d", i)
		}
	}
}

func TestCleanWAV(t *testing.T) {
	want := wav(wavFormat, wavData)
	bext := make([]byte, 602)
	copy(bext, "Interview")
	copy(bext[256:], "Recorder 7")
	copy(bext[320:], "2026-12-3110:20:30")
	info := riffChunk("LIST", append([]byte("INFO"), join(riffChunk("IART", []byte("Me\x00")), riffChunk("ICMT", []byte("made with suno")))...))
	ixml := riffChunk("iXML", []byte("<BWFXML><SCENE>Kitchen</SCENE><LOCATION><LOCATION_NAME>Home</LOCATION_NAME><LOCATION_GPS>-27.5, 153.25</LOCATION_GPS></LOCATION></BWFXML>"))
	src := join(wav(riffChunk("JUNK", make([]byte, 28)), riffChunk("bext", bext), wavFormat, info, wavData, ixml,
		riffChunk("id3 ", id3Tag(3, id3Frame("TIT2", "\x00Song"))), riffChunk("_PMX", []byte("<x>private</x>")), riffChunk("cue ", make([]byte, 4))), []byte("\x00trailer"))
	r := checkAudio(t, "wav", src, want, Field{"Audio Artist", "Me"}, Field{"Audio Comment", "made with suno"}, Field{"Audio Description", "Interview"},
		Field{"Audio Recorder", "Recorder 7"}, Field{"Audio CreateDate", "2026-12-31 10:20:30"}, Field{"Audio Place", "Home"},
		Field{"Audio Scene", "Kitchen"}, Field{"Audio title", "Song"})
	if !r.XMP || r.Location == nil || r.Location.Latitude != -27.5 || r.Location.Longitude != 153.25 {
		t.Errorf("XMP %v, location %v", r.XMP, r.Location)
	}
	bat := checkAudio(t, "wav", wav(wavFormat, wavData, riffChunk("guan", []byte("GUANO|Version: 1.0\nLoc Position: 1.5 -2.5\nMake: Bat Co\n"))), want, Field{"Audio Make", "Bat Co"})
	if bat.Location == nil || bat.Location.Longitude != -2.5 {
		t.Error("GUANO location", bat.Location)
	}

	huge := bytes.Clone(want)
	copy(huge[40:], "\xff\xff\xff\xff")
	unfinished := bytes.Clone(want)
	clear(unfinished[40:44])
	for name, src := range map[string][]byte{
		"no format": wav(wavData), "no data": wav(wavFormat), "two data": wav(wavFormat, wavData, wavData), "short data": huge, "unfinished": unfinished,
		"wave list":     wav(wavFormat, riffChunk("LIST", []byte("wavl")), wavData),
		"large trailer": append(bytes.Clone(want), bytes.Repeat([]byte{0xf0}, 99999)...),
	} {
		if _, err := Clean(src); err == nil {
			t.Errorf("%s: Clean() = nil error", name)
		}
	}
	for i := range len(want) - 1 { // the last byte is padding
		if _, err := Clean(want[:i]); err == nil {
			t.Fatalf("Clean() accepted truncation at %d", i)
		}
	}
}

func oggPageOf(serial, number uint32, flags byte, position uint64, lacing []byte, body string) []byte {
	le := binary.LittleEndian
	p := le.AppendUint64([]byte{'O', 'g', 'g', 'S', 0, flags}, position)
	p = le.AppendUint32(le.AppendUint32(p, serial), number)
	p = join(p, make([]byte, 4), []byte{byte(len(lacing))}, lacing, []byte(body))
	var crc uint32
	for _, b := range p {
		crc ^= uint32(b) << 24
		for range 8 {
			carry := crc >> 31
			crc = crc<<1 ^ carry*0x04c11db7
		}
	}
	le.PutUint32(p[22:], crc)
	return p
}

func TestCleanOgg(t *testing.T) {
	head := "OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00"
	first := oggPageOf(7, 0, 2, 0, []byte{19}, head)
	sound := func(number uint32) []byte {
		return join(oggPageOf(7, number, 0, 960, []byte{5}, "SOUND"), oggPageOf(7, number+1, 4, 1920, []byte{3}, "END"))
	}
	want := join(first, oggPageOf(7, 1, 0, 0, []byte{16}, "OpusTags"+string(make([]byte, 8))), sound(2))

	// A long workflow spreads the comments over two pages.
	tags := "OpusTags" + string(vorbis("Lavf61", "ARTIST=Me", "prompt={}", "workflow="+strings.Repeat("x", 70000)))
	full := bytes.Repeat([]byte{255}, 255)
	left := len(tags) - 255*255
	rest := append(bytes.Repeat([]byte{255}, left/255), byte(left%255))
	src := join(first, oggPageOf(7, 1, 0, ^uint64(0), full, tags[:255*255]), oggPageOf(7, 2, 1, 0, rest, tags[255*255:]), sound(3))
	checkAudio(t, "ogg", src, want, Field{"Audio Software", "Lavf61"}, Field{"Audio Artist", "Me"}, Field{"Audio prompt", "{}"})
	checkAudio(t, "ogg", join(src, id3v1("Name")), want, Field{"Audio title", "Name"})
	checkAudio(t, "ogg", join(src, []byte("private")), want)

	id := "\x01vorbis" + strings.Repeat("i", 23)
	setup := "\x05vorbis" + strings.Repeat("s", 248) // a multiple of 255
	vorbisFile := func(comments string) []byte {
		n := byte(len(comments))
		return join(oggPageOf(7, 0, 2, 0, []byte{30}, id), oggPageOf(7, 1, 0, 0, []byte{n, 255, 0}, comments+setup), sound(2))
	}
	checkAudio(t, "ogg", vorbisFile("\x03vorbis"+string(vorbis("Xiph", "TITLE=Song"))+"\x01"), vorbisFile("\x03vorbis"+string(make([]byte, 8))+"\x01"), Field{"Audio title", "Song"})

	damaged := bytes.Clone(want)
	damaged[len(damaged)-1] ^= 1
	for name, src := range map[string][]byte{
		"damaged": damaged, "chained": join(want, want), "mixed": join(first, oggPageOf(8, 0, 2, 0, []byte{19}, head)),
		"other codec": oggPageOf(7, 0, 2, 0, []byte{8}, "Speex   "), "headers only": first,
		"shared page": join(first, oggPageOf(7, 1, 0, 0, []byte{16, 5}, "OpusTags"+string(make([]byte, 8))+"SOUND")),
	} {
		if _, err := Clean(src); err == nil {
			t.Errorf("%s: Clean() = nil error", name)
		}
	}
	for i := range want {
		if out, err := Clean(want[:i]); err == nil && bytes.Contains(out, []byte("END")) {
			t.Fatalf("Clean() accepted a partial page at %d", i)
		}
	}
}

// China requires generators to label files, and libraries add their own records.
func TestGeneratorLabels(t *testing.T) {
	label := `{"Label":"1","ContentProducer":"X"}`
	want := Field{"Audio AIGC", label}
	checkAudio(t, "mp3", join(id3Tag(4, id3Frame("TXXX", "\x03AIGC\x00"+label)), mp3Audio(2)), mp3Audio(2), want)
	list := riffChunk("LIST", append([]byte("INFO"), riffChunk("AIGC", []byte(label))...))
	checkAudio(t, "wav", wav(wavFormat, wavData, riffChunk("AIGC", []byte(label)), list), wav(wavFormat, wavData), want)
	// YuE2 saves WAV files with libsndfile, which records the time.
	peak := riffChunk("PEAK", []byte("\x01\x00\x00\x00\x80\x51\x01\x00"))
	checkAudio(t, "wav", wav(wavFormat, peak, wavData), wav(wavFormat, wavData), Field{"Audio CreateDate", "1970-01-02T00:00:00Z"})

	freeform := box("----", join(box("mean", append(words(0), "com.apple.iTunes"...)), box("name", append(words(0), "AIGC"...)), box("data", append(words(1, 0), label...))))
	r, err := Detect(movie("mp42", false, false, box("udta", box("meta", append(words(0), box("ilst", freeform)...)))))
	if err != nil || !slices.Contains(r.Details, Field{"Video AIGC", label}) {
		t.Errorf("Detect() = %q, %v", r.Details, err)
	}
}

// Suno and other generators store Content Credentials in these places.
func TestAudioCredentials(t *testing.T) {
	store := actionStore([]byte("\xa1gactions\x81\xa1factionlc2pa.created"))
	geob := func(mime string) []byte {
		return id3Tag(3, id3Frame("GEOB", "\x00"+mime+"\x00\x00c2pa manifest store\x00"+string(store)))
	}
	uuid := box("uuid", join([]byte(c2paUUID), make([]byte, 4), []byte("manifest\x00"), make([]byte, 8), store))
	for name, src := range map[string][]byte{
		"mp3":     join(geob("application/c2pa"), mp3Audio(2)),
		"old mp3": join(geob("application/x-c2pa-manifest-store"), mp3Audio(2)),
		"flac":    join(geob("application/c2pa"), flacClean),
		"wav":     wav(wavFormat, wavData, riffChunk("C2PA", store)),
		"m4a":     append(movie("mp42", false, false, nil), uuid...),
	} {
		r, err := Detect(src)
		if err != nil || !r.Manifest || len(r.Actions) != 1 {
			t.Errorf("%s: Detect() = %+v, %v; want one action", name, r, err)
		}
		out, err := Clean(src)
		if err != nil || bytes.Contains(out, []byte("c2pa")) {
			t.Errorf("%s: credentials remain, %v", name, err)
		}
	}
}

// audioMovie keeps only the sound track of the movie fixture unless told otherwise.
func audioMovie(brand, picture string) []byte {
	covr := box("covr", box("data", append(words(13, 0), "JPEG"...)))
	owner := box("apID", box("data", append(words(1, 0), "me@example.com"...)))
	tags := box("udta", box("meta", append(words(0), box("ilst", join(covr, owner))...)))
	src := movie(brand, false, false, tags)
	if picture == "" {
		i := bytes.Index(src, []byte("vide"))
		copy(src[i:], "text")
	}
	return bytes.Replace(src, []byte("avc1"), []byte(cmp.Or(picture, "text")), 1)
}

func TestCleanM4A(t *testing.T) {
	for _, c := range []struct{ brand, picture string }{{"M4A ", ""}, {"M4B ", "jpeg"}, {"mp42", ""}} {
		src := audioMovie(c.brand, c.picture)
		r, err := Detect(src)
		if err != nil || r.Format != "m4a" {
			t.Fatalf("%v: Detect() = %q, %v; want m4a", c, r.Format, err)
		}
		for _, f := range []Field{{"Audio artwork", "present"}, {"Audio Account", "me@example.com"}, {"Audio data tracks", "2"}} {
			if !slices.Contains(r.Details, f) {
				t.Errorf("%v: details %q lack %q", c, r.Details, f)
			}
		}
		out, err := Clean(src)
		if err != nil || len(out) != len(src) || VerifyClean(out) != nil {
			t.Fatalf("%v: Clean() %v", c, err)
		}
		for _, s := range []string{"JPEG", "example", "VID", "secret"} {
			if bytes.Contains(out, []byte(s)) {
				t.Errorf("%v: %s remains", c, s)
			}
		}
		if i := bytes.Index(src, []byte("AUD")); string(out[i:i+3]) != "AUD" {
			t.Errorf("%v: the sound changed", c)
		}
	}
	// Never discard a moving picture because of the file's label.
	if _, err := Clean(audioMovie("M4A ", "avc1")); err == nil {
		t.Error("Clean() accepted an audio file with a video track")
	}
	if _, err := Clean(audioMovie("qt  ", "")); err == nil {
		t.Error("Clean() accepted a MOV without a video track")
	}
}

func TestAudioReportFlood(t *testing.T) {
	var frames [][]byte
	for range 100 {
		frames = append(frames, id3Frame("TIT2", "\x00Same"))
	}
	r, err := Detect(join(id3Tag(3, frames...), mp3Audio(2)))
	if err != nil || len(r.Details) != 1 {
		t.Errorf("Detect() = %q, %v; want one detail", r.Details, err)
	}
	if _, err := Detect([]byte("notes")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Error(err)
	}
}

func TestStreamWAV(t *testing.T) {
	want := wav(wavFormat, wavData)
	info := riffChunk("LIST", append([]byte("INFO"), riffChunk("IART", []byte("Me"))...))
	for name, src := range map[string][]byte{
		"tags":    wav(info, wavFormat, wavData, riffChunk("id3 ", []byte("x"))),
		"clean":   want,
		"no pad":  want[:len(want)-1],
		"trailer": join(want, make([]byte, 70000), []byte("junk")),
		"size":    join([]byte("RIFF\xff\xff\xff\xff"), want[8:]),
	} {
		r := bytes.NewReader(src)
		var out bytes.Buffer
		if err := StreamAudio(&out, r, r.Size()); err != nil || !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("%s: %q, %v", name, out.Bytes(), err)
		}
		if err := VerifyAudio(r, r.Size()); (err == nil) != (name == "clean") {
			t.Error(name, err)
		}
		got, err := DetectAudio(r, r.Size())
		whole, _ := Detect(src)
		if err != nil || !reflect.DeepEqual(got, whole) {
			t.Error(name, got, whole, err)
		}
	}
	for _, s := range []string{"", "RIFF", "RIFF\x04\x00\x00\x00WEBP", "arbitrary data"} {
		if _, err := DetectAudio(strings.NewReader(s), int64(len(s))); !errors.Is(err, ErrUnsupportedFormat) {
			t.Error(s, err)
		}
	}
}

// A checksum can end in zeros, which look like padding.
func TestFLACChecksumZeros(t *testing.T) {
	zeros := map[int]bool{}
	for sample := range 1 << 16 {
		frame := flacFrame(0, uint16(sample))
		n := len(frame) - len(bytes.TrimRight(frame, "\x00"))
		if n == 0 || zeros[n] {
			continue
		}
		zeros[n] = true
		src := join([]byte("fLaC"), flacBlock(0x80, flacInfo), frame)
		if got, err := Clean(src); err != nil || !bytes.Equal(got, src) {
			t.Errorf("%d zeros: lost %d bytes, %v", n, len(src)-len(got), err)
		}
	}
	if !zeros[1] || !zeros[2] {
		t.Fatal("no such frames", zeros)
	}
}

func TestStreamFLAC(t *testing.T) {
	sound := bytes.Repeat(flacAudio(), 200000) // longer than the first look at the end
	want := join([]byte("fLaC"), flacBlock(0x80, flacInfo), sound)
	big := apeTag("Notes", strings.Repeat("x", 3<<20))
	for name, src := range map[string][]byte{
		"clean":     want,
		"small tag": join(id3Tag(3, id3Frame("TIT2", "\x00Song")), want, id3v1("Name")),
		"big tag":   join(want, big, id3v1("Name")),
		"many tags": join(want, bytes.Repeat(id3v1("Name"), 9000)),
	} {
		r := bytes.NewReader(src)
		var out bytes.Buffer
		if err := StreamAudio(&out, r, r.Size()); err != nil || !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("%s: %d bytes, %v", name, out.Len(), err)
		}
		if err := VerifyAudio(r, r.Size()); (err == nil) != (name == "clean") {
			t.Error(name, err)
		}
		got, err := DetectAudio(r, r.Size())
		if whole, _ := Detect(src); err != nil || got.Format != "flac" || !reflect.DeepEqual(got, whole) || (len(got.Details) == 0) != (name == "clean") {
			t.Error(name, got, err)
		}
	}
	mp3 := join(id3Tag(3, id3Frame("TIT2", "\x00Song")), mp3Audio(3))
	if _, err := DetectAudio(bytes.NewReader(mp3), int64(len(mp3))); !errors.Is(err, ErrUnsupportedFormat) {
		t.Error("MP3:", err)
	}
}
