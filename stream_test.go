package gometawipe

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

const testUUID = "0123456789abcdef"

func unit(header string, messages ...string) []byte {
	b := []byte(header + strings.Join(messages, "") + "\x80")
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)
}

func message(kind byte, body string) string {
	return string([]byte{kind, byte(len(body))}) + body
}

// streamMovie stores sample as the only picture, described by config.
func streamMovie(t *testing.T, kind string, config, sample []byte) []byte {
	t.Helper()
	src := movie("isom", false, false, nil)
	at := bytes.Index(src, []byte("avcC")) - 4
	extra := len(config) - 4
	out := slices.Concat(src[:at], box(kind, config), src[at+12:])
	for _, k := range []string{"moov", "trak", "mdia", "minf", "stbl", "stsd", "avc1"} {
		i := bytes.Index(out, []byte(k)) - 4
		binary.BigEndian.PutUint32(out[i:], binary.BigEndian.Uint32(out[i:])+uint32(extra))
	}
	binary.BigEndian.PutUint32(out[bytes.Index(out, []byte("stsz"))+16:], uint32(len(sample)))
	binary.BigEndian.PutUint32(out[bytes.Index(out, []byte("stco"))+12:], uint32(len(out)+8))
	return append(out, box("mdat", sample)...)
}

func TestStreamLabels(t *testing.T) {
	avc := []byte("\x01\x64\x00\x1f\xff\xe0\x00")
	avc444 := []byte("\x01\xf4\x00\x1f\xff\xe0\x00")
	hevc := append(make([]byte, 21), 3, 1)
	hevc = append(hevc, "\x27\x00\x01"...)
	arrays := []byte("\x4e\x01" + message(5, testUUID+"private config") + "\x80")
	hevc = append(append(hevc, 0, byte(len(arrays))), arrays...)
	av1 := []byte("\x81\x00\x00\x00")
	obu := func(kind byte, body string) string { return string([]byte{kind<<3 | 2, byte(len(body))}) + body }
	picture := unit("\x65", "PICTURE")
	x264 := func(core string) string { return message(5, string(x264)+core+" - private") }
	for _, tt := range []struct {
		name, kind         string
		config, sample     []byte
		gone, kept, detail string
	}{
		{"kling", "avcC", avc, append(unit("\x06", message(5, testUUID+"kling-ai\x00")), picture...), "kling-ai", "PICTURE", "Video AIGC"},
		{"timing stays", "avcC", avc, append(unit("\x06", message(1, "TIMING"), message(5, testUUID+"private"), message(6, "RECOVER")), picture...), "private", "TIMING", "Video stream note"},
		{"captions stay", "avcC", avc, append(unit("\x06", message(4, "GA94 words")), picture...), "", "GA94 words", ""},
		{"registered label", "avcC", avc, append(unit("\x06", message(4, `{"AIGC":{}}`)), picture...), "AIGC", "PICTURE", "Video AIGC"},
		{"insertions", "avcC", avc, append( // The stated length leaves out the two inserted bytes.
			unit("\x06", "\x05\x1c"+testUUID+"pri\x00\x00\x03\x00\x00\x03\x01vate", message(6, "RECOVER")), picture...), "vate", "RECOVER", ""},
		{"cut short", "avcC", avc, append(unit("\x06", "\x05\x7f"+testUUID+"private"), picture...), "private", "PICTURE", "Video stream note"},
		{"encoder", "avcC", avc, append(unit("\x06", x264("164")), picture...), "x264", "PICTURE", "Video Software"},
		{"old encoder", "avcC", avc, append(unit("\x06", x264("20")), picture...), "", "core 20", ""},
		{"old 4:4:4 encoder", "avcC", avc444, append(unit("\x06", x264("148")), picture...), "", "core 148", ""},
		{"damaged", "avcC", avc, []byte("\x00\x00\x00\xffPICTURE"), "", "PICTURE", ""},
		{"hevc", "hvcC", hevc, append(unit("\x4e\x01", message(5, testUUID+"private")), picture...), "private", "PICTURE", "Video stream note"},
		{"av1", "av1C", av1, []byte(obu(5, "\x06private") + obu(5, "\x01HDR") + obu(6, "PICTURE")), "private", "\x01HDR", "Video stream note"},
		{"av1 captions", "av1C", av1, []byte(obu(5, "\x04words") + obu(6, "PICTURE")), "", "words", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := streamMovie(t, tt.kind, tt.config, tt.sample)
			r, err := Detect(src)
			if err != nil {
				t.Fatal(err)
			}
			found := slices.ContainsFunc(r.Details, func(f Field) bool { return f.Name == tt.detail })
			if tt.detail != "" && !found {
				t.Error("not reported", r.Details)
			}
			out, err := Clean(src)
			if err != nil || len(out) != len(src) || VerifyClean(out) != nil {
				t.Fatal(err)
			}
			if tt.gone != "" && bytes.Contains(out, []byte(tt.gone)) || !bytes.Contains(out, []byte(tt.kept)) || !bytes.Contains(out, []byte("PICTURE")) {
				t.Errorf("%q", out[len(out)-len(tt.sample):])
			}
			if VerifyVideo(bytes.NewReader(out), int64(len(out))) != nil || VerifyVideo(bytes.NewReader(src), int64(len(src))) == nil {
				t.Error("verify")
			}
			if r, err := Detect(out); err != nil || len(r.Details) != 0 && tt.gone != "" {
				t.Error(r.Details, err)
			}
			// Sizes and inserted bytes must survive so that decoders find the next message.
			if tt.name == "insertions" && !bytes.Contains(out, []byte("\xff\x00\x00\x03\x00\x00\x03\x01\xff\xff\xff\xff\x06\x07RECOVER")) {
				t.Errorf("%q", out[len(out)-len(tt.sample):])
			}
		})
	}
}
