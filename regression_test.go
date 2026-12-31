package gometawipe

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

// The files here once lost sound or pictures, crashed, or kept metadata.

func refuses(t *testing.T, name string, data []byte) {
	t.Helper()
	if out, err := Clean(data); err == nil {
		t.Errorf("%s: accepted, %d bytes in and %d out", name, len(data), len(out))
	}
}

func TestSoundThatLooksLikeATag(t *testing.T) {
	src := mp3Audio(3)
	copy(src[len(src)-128:], "TAG")
	refuses(t, "MP3 frame that holds TAG", src)
	src = mp3Audio(3)
	out, err := Clean(join(src, id3v1("title")))
	if err != nil || !bytes.Equal(out, src) {
		t.Errorf("a real tag: %v, %d bytes", err, len(out))
	}
}

func TestMatroskaAppended(t *testing.T) {
	file := func(s string) []byte {
		return mkvFile(mkv(mkvTracks, mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x83, []byte{1}), mkv(0x86, []byte("V_VP9")))), mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80}, []byte(s))))
	}
	refuses(t, "second file", join(file("first"), file("second")))
	refuses(t, "second file after a gap", join(file("first"), mkv(mkvVoid, make([]byte, 20)), file("second")))
	refuses(t, "a lot of unknown data", join(file("first"), bytes.Repeat([]byte("x"), maxJunk+1)))
	out, err := Clean(join(file("first"), []byte("secret")))
	if err != nil || bytes.Contains(out, []byte("secret")) {
		t.Errorf("a little unknown data: %v", err)
	}
}

func TestMatroskaVideoLabels(t *testing.T) {
	file := func(flags byte, parts ...[]byte) []byte {
		entry := append([][]byte{mkv(0xd7, []byte{1}), mkv(0x83, []byte{1}), mkv(0x86, []byte("V_AV1"))}, parts...)
		return mkvFile(mkv(mkvTracks, mkv(0xae, entry...)), mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80 | flags}, []byte("\x2a\x08\x19private"))))
	}
	out, err := Clean(file(0))
	if err != nil || bytes.Contains(out, []byte("private")) {
		t.Errorf("AV1 without a configuration: %v", err)
	}
	refuses(t, "laced video", file(2))
}

func TestFLACChannelMaskField(t *testing.T) {
	const name = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK="
	for _, comments := range [][]string{
		{name + "0x3", "COMMENT=" + strings.Repeat("x", 57)}, // the next length is an ASCII digit
		{"COMMENT=" + name + "0x3F", name + "0x3"},
	} {
		src := join([]byte("fLaC"), flacBlock(0, make([]byte, 34)), flacBlock(0x84, vorbis("", comments...)), flacAudio())
		out, err := Clean(src)
		if err != nil || !bytes.Contains(out, vorbisComment(name+"0x3")) {
			t.Errorf("%q: %v", comments, err)
		}
	}
}

func TestShortVideoMessages(t *testing.T) {
	config := []byte("\x01\x64\x00\x1f\xff\xe0\x00")
	for _, body := range []string{"\x05\x01", "\x05", "\x05\xff\xff", "\xff\xff\xff", "\x05\x10a"} {
		sample := append(binary.BigEndian.AppendUint32(nil, uint32(len(body)+1)), "\x06"+body...)
		src := streamMovie(t, "avcC", config, sample)
		if out, err := Clean(src); err == nil && len(out) != len(src) {
			t.Errorf("%x: wrong length", body)
		}
	}
}

func TestVideoLabelLimits(t *testing.T) {
	config := []byte("\x01\x64\x00\x1f\xff\xe0\x00")
	big := unit("\x06", message(5, "0123456789abcdefsecret")+strings.Repeat("\xff", maxLabel))
	refuses(t, "a label too large to inspect", streamMovie(t, "avcC", config, big))
	v := video{}
	for range maxPatches + 1 {
		v.patch(videoPatch{})
	}
	if v.refused == nil || len(v.patches) > maxPatches {
		t.Error("the number of patches has no limit")
	}
}

func TestFLACManyTags(t *testing.T) {
	refuses(t, "endless empty tags", join(bytes.Repeat([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), 5000), []byte("fLaC"), flacBlock(0x80, make([]byte, 34)), flacAudio()))
}

func TestAIFFOffset(t *testing.T) {
	file := func(offset string, sound string) []byte {
		body := join([]byte("AIFFCOMM\x00\x00\x00\x12"), make([]byte, 18), []byte("SSND"), binary.BigEndian.AppendUint32(nil, uint32(8+len(sound))), []byte(offset+"\x00\x00\x00\x00"+sound))
		return join([]byte("FORM"), binary.BigEndian.AppendUint32(nil, uint32(len(body))), body)
	}
	out, err := Clean(file("\x00\x00\x00\x04", "JohnABCD"))
	if err != nil || !bytes.HasSuffix(out, []byte("\x00\x00\x00\x00ABCD")) {
		t.Errorf("skipped bytes: %v %q", err, out)
	}
	refuses(t, "an offset outside the sound", file("\x00\x00\x01\x00", "JohnABCD"))
}

func TestAIFFPeakTime(t *testing.T) {
	body := join([]byte("AIFFCOMM\x00\x00\x00\x12"), make([]byte, 18), []byte("PEAK\x00\x00\x00\x08\x00\x00\x00\x01\x00\x00\x00\x01SSND\x00\x00\x00\x0a\x00\x00\x00\x00\x00\x00\x00\x00AB"))
	r, err := Detect(join([]byte("FORM"), binary.BigEndian.AppendUint32(nil, uint32(len(body))), body))
	if err != nil || len(r.Details) != 1 || !strings.HasPrefix(r.Details[0].Value, "1970-01-01T00:00:01") {
		t.Errorf("%v %v", err, r.Details)
	}
}

func TestOggIncomplete(t *testing.T) {
	head := oggPageOf(7, 0, 2, 0, []byte{19}, "OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00")
	tags := oggPageOf(7, 1, 0, 0, []byte{16}, "OpusTags"+string(make([]byte, 8)))
	refuses(t, "no sound", join(head, tags))
	refuses(t, "a missing page", join(head, tags, oggPageOf(7, 2, 0, 960, []byte{3}, "abc"), oggPageOf(7, 4, 4, 1920, []byte{3}, "abc")))
	refuses(t, "half a packet", join(head, tags, oggPageOf(7, 2, 0, 960, []byte{255}, strings.Repeat("a", 255))))
}

func TestVerifyAudioMissingSound(t *testing.T) {
	src := wav(wavFormat, riffChunk("data", []byte("ABCD")))
	if VerifyAudio(bytes.NewReader(src[:len(src)-4]), int64(len(src))) == nil {
		t.Error("accepted a WAV without its samples")
	}
}

func TestAnimatedPNGFrameControls(t *testing.T) {
	control := pngChunk("fcTL", make([]byte, 26))
	src := fixture(t, "png")
	at := bytes.Index(src, []byte("IDAT")) - 4
	refuses(t, "two frame controls for the first picture", join(src[:at], pngChunk("acTL", []byte("\x00\x00\x00\x01\x00\x00\x00\x00")), control, control, src[at:]))
}

func TestHEIFSplitPicture(t *testing.T) {
	note := unit("\x4e\x01", message(5, testUUID+"secret note"))
	picture := join(note, unit("\x26\x01", "picture"))
	props := [][]byte{box("hvcC", append(make([]byte, 21), 3, 0)), box("ispe", make([]byte, 12))}
	blanked := join(note[:8], bytes.Repeat([]byte{0xff}, len(note)-9), note[len(note)-1:], picture[len(note):])
	for _, cut := range []int{3, 7, 30, len(note), len(note) + 5} {
		out, err := Clean(heifFile("heic", props, []testItem{{kind: "hvc1", data: picture, props: []byte{1, 2}, cut: cut}}))
		if err != nil {
			t.Fatal(err)
		}
		if want := join(blanked[:cut], make([]byte, 3), blanked[cut:]); !bytes.HasSuffix(out, want) {
			t.Errorf("cut at %d: %q", cut, out[len(out)-len(want):])
		}
	}
}

func TestWatermarkMentions(t *testing.T) {
	jxl := func(s string) []byte {
		return join([]byte(jxlStart), box("ftyp", []byte("jxl \x00\x00\x00\x00jxl ")), box("xml ", []byte(s)), box("jxlc", []byte("\xff\x0apicture")))
	}
	for name, src := range map[string][]byte{
		"JPEG XL":     jxl("<description>Added visible watermark</description>"),
		"WAV":         wav(wavFormat, riffChunk("AIGC", []byte(`{"Label":1,"note":"SynthID watermark"}`)), wavData),
		"video notes": streamMovie(t, "avcC", []byte("\x01\x64\x00\x1f\xff\xe0\x00"), unit("\x06", message(5, "0123456789abcdefhas a watermark"))),
		"MKV title":   mkvFile(mkv(mkvInfo, mkv(0x7ba9, []byte("has a watermark"))), mkv(mkvTracks, mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x83, []byte{1}), mkv(0x86, []byte("V_VP9")))), mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80, 1}))),
	} {
		r, err := Detect(src)
		if err != nil || !r.Watermark {
			t.Errorf("%s: %v, %v", name, err, r.Details)
		}
	}
}

func TestDetailsTruncated(t *testing.T) {
	comments := make([]string, maxDetails+1)
	for i := range comments {
		comments[i] = "FIELD" + strings.Repeat("A", i) + "=x"
	}
	file := func(n int) []byte {
		return join([]byte("fLaC"), flacBlock(0, make([]byte, 34)), flacBlock(0x84, vorbis("", comments[:n]...)), flacAudio())
	}
	for n, want := range map[int]bool{maxDetails: false, maxDetails + 1: true} {
		r, err := Detect(file(n))
		if err != nil || r.DetailsTruncated != want {
			t.Errorf("%d details: %v, %v", n, r.DetailsTruncated, err)
		}
	}
}

func TestLongFieldName(t *testing.T) {
	r, err := Detect(join([]byte("fLaC"), flacBlock(0, make([]byte, 34)), flacBlock(0x84, vorbis("", strings.Repeat("é", 200)+"=x")), flacAudio()))
	if err != nil || len(r.Details) != 1 || len(r.Details[0].Name) > maxName || !strings.HasSuffix(r.Details[0].Name, "é...") {
		t.Errorf("%v %v", err, r.Details)
	}
}

func TestM4AMixedVideoTrack(t *testing.T) {
	entry := func(codec string) []byte { return box(codec, make([]byte, 28)) }
	for want, entries := range map[string][][]byte{"jpeg": {entry("jpeg"), entry("jpeg")}, "avc1": {entry("jpeg"), entry("avc1")}} {
		track := videoTrack{tables: map[string]videoBox{"stsd": {data: join(append([][]byte{words(0, uint32(len(entries)))}, entries...)...)}}}
		if got := track.artwork(); got != (want == "jpeg") {
			t.Errorf("%s: artwork = %v", want, got)
		}
	}
}

func TestMatroskaSoundTags(t *testing.T) {
	const mask = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x3"
	file := func(codec string, private []byte) []byte {
		return mkvFile(mkv(mkvTracks, mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x83, []byte{2}), mkv(0x86, []byte(codec)), mkv(0x63a2, private))), mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80}, []byte("sound"))))
	}
	info := flacBlock(0, make([]byte, 34))
	src := file("A_FLAC", join([]byte("fLaC"), info, flacBlock(4, vorbis("secret", "ARTIST=secret", mask)), flacBlock(2, []byte("testsecret")), flacBlock(0x86, []byte("secret picture"))))
	out, err := Clean(src)
	if err != nil || len(out) != len(src) || bytes.Contains(out, []byte("secret")) || !bytes.Contains(out, []byte(mask)) || !bytes.Contains(out, info) || VerifyClean(out) != nil {
		t.Errorf("FLAC: %v, %v %q", err, VerifyClean(out), out)
	}
	if r, err := Detect(src); err != nil || !strings.Contains(r.Details[0].Value+r.Details[1].Value, "secret") {
		t.Errorf("FLAC report: %v %v", err, r.Details)
	}
	short := vorbis("secret", "ARTIST=secret")
	short[10]++ // one more comment than there is
	refuses(t, "FLAC tags that do not parse", file("A_FLAC", join([]byte("fLaC"), info, flacBlock(0x84, short))))
	refuses(t, "a second stream information block", file("A_FLAC", join([]byte("fLaC"), info, flacBlock(0x80, []byte("secret")))))
	refuses(t, "a seek table that is not one", file("A_FLAC", join([]byte("fLaC"), info, flacBlock(0x83, []byte("secret")))))
	refuses(t, "Theora headers that do not parse", file("V_THEORA", []byte("\x02\x01\x20isecret")))
	refuses(t, "Vorbis headers that do not parse", file("A_VORBIS", []byte("\x02\x01\x20isecret")))
	out, err = Clean(file("A_FLAC", join([]byte("fLaC"), info, flacBlock(0x84, join(vorbis("v"), []byte("secret"))), []byte("secret"))))
	if err != nil || bytes.Contains(out, []byte("secret")) {
		t.Errorf("FLAC: data after the tags is kept: %v", err)
	}
	refuses(t, "FLAC settings cut short", file("A_FLAC", []byte("fLaC\x00\x00\x00\x22abc")))
	tags := "\x81theora" + string(vorbis("secret", "ARTIST=secret"))
	out, err = Clean(file("V_THEORA", join([]byte{2, 1, byte(len(tags))}, []byte("i"+tags+"setup"))))
	if err != nil || bytes.Contains(out, []byte("secret")) || !bytes.Contains(out, []byte("setup")) {
		t.Errorf("Theora: %v", err)
	}
}

func TestMatroskaManyElements(t *testing.T) {
	junk := bytes.Repeat([]byte("\xec\x81x\xe7\x80"), maxPatches+1) // empty space with a byte in it, then a time
	cluster := append([]byte("\x1f\x43\xb6\x75\x01\xff\xff\xff\xff\xff\xff\xff"), junk...)
	refuses(t, "endless elements", join(mkv(0x1a45dfa3, mkv(0x4282, []byte("webm"))), []byte("\x18\x53\x80\x67\x01\xff\xff\xff\xff\xff\xff\xff"),
		mkv(mkvTracks, mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x83, []byte{1}), mkv(0x86, []byte("V_VP9")))), cluster))
}
