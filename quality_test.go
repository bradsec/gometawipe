package gometawipe

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

func FuzzClean(f *testing.F) {
	f.Add(movie("qt  ", true, false, nil))
	var p, j bytes.Buffer
	im := image.NewGray(image.Rect(0, 0, 4, 4))
	if err := png.Encode(&p, im); err != nil {
		f.Fatal(err)
	}
	if err := jpeg.Encode(&j, im, nil); err != nil {
		f.Fatal(err)
	}
	f.Add(p.Bytes())
	f.Add(withPNGChunk(p.Bytes(), "caBX", actionStore([]byte("\xa1gactions\x81\xa1factionlc2pa.created"))))
	f.Add(j.Bytes())
	f.Add([]byte("<svg><metadata>private</metadata></svg>"))
	f.Add([]byte(`<svg><style>a{fill:url(data:image/gif;base64,R0lGODlhAQABAAAAACwAAAAAAQABAAACAkQBADs=)}</style></svg>`))
	f.Add([]byte(`<svg xmlns:i="http://www.inkscape.org/namespaces/inkscape" i:a="1"b='2'><i:c/><g i:d="3"/></svg>`))
	f.Add(bytes.Join([][]byte{j.Bytes()[:2], jpegSegment(0xe1, append([]byte("Exif\x00\x00"), orientedEXIF(6)...)), j.Bytes()[2:]}, nil))
	f.Add(bytes.Join([][]byte{j.Bytes()[:2], jpegProfile(privateICC(profileP3)), j.Bytes()[2:]}, nil))
	f.Add(withPNGChunk(p.Bytes(), "iCCP", pngProfile(privateICC(profileAdobe))))
	f.Add(gainMapFile(j.Bytes(), appleEXIF(6, [2]uint32{1, 2}, [2]uint32{0, 1}), j.Bytes(), testGainXMP))
	f.Add([]byte("GIF89a"))
	f.Add(heifFile("heic", [][]byte{box("hvcC", make([]byte, 23)), box("auxC", []byte("\x00\x00\x00\x00"+appleGainMap))}, []testItem{
		{kind: "hvc1", data: []byte("\x00\x00\x00\x03\x26\x01\x07"), props: []byte{0x81, 2}}, {kind: "Exif", data: make([]byte, 40), describes: 1},
		{kind: "mime", content: "application/rdf+xml", data: []byte("<x/>"), describes: 1}}))
	f.Add(join([]byte(jxlStart), box("ftyp", []byte("jxl \x00\x00\x00\x00jxl ")), box("jxlc", []byte("x")), box("xml ", nil)))
	f.Add(mkvFile(mkv(mkvInfo, mkv(0x4d80, []byte("app"))), mkv(mkvTracks, mkv(0xae, mkv(0xd7, []byte{1}), mkv(0x73c5, []byte{9}))),
		mkv(mkvCluster, mkv(0xa3, []byte{0x81, 0, 0, 0x80, 1})), mkv(mkvTags, []byte{0xec, 0x80})))
	f.Add([]byte("RIFF\x04\x00\x00\x00WEBP"))
	f.Add(webpFile(webpChunk("VP8X", []byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0}), webpChunk("ANIM", make([]byte, 6)),
		webpChunk("ANMF", append(make([]byte, 16), webpChunk("VP8L", []byte("\x2f\x00\x00\x00\x00\x07\x10\xfd\x8f\xfe\x07\x22\xa2\xff\x01"))...))))
	f.Add(join(id3Tag(3, id3Frame("TIT2", "\x00Song")), mp3Audio(3), []byte("junk"), mp3Audio(1)[:50], apeTag("Artist", "Me"), id3v1("Name")))
	f.Add(join(id3Tag(4, id3Frame("TIT2", "\x01\xff\xfeA\x00")), flacClean, id3v1("Name")))
	f.Add(join([]byte("fLaC"), flacBlock(0, flacInfo), flacBlock(0x84, vorbis("v", "WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x3")), flacAudio()))
	f.Add(wav(riffChunk("LIST", append([]byte("INFO"), riffChunk("IART", []byte("Me"))...)), wavFormat, wavData, riffChunk("iXML", []byte("<a><SCENE>x</SCENE></a>"))))
	f.Add(join(oggPageOf(7, 0, 2, 0, []byte{19}, "OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00"), oggPageOf(7, 1, 0, 0, []byte{16}, "OpusTags"+string(make([]byte, 8))), oggPageOf(7, 2, 4, 960, []byte{5}, "SOUND")))
	f.Add(audioMovie("M4A ", "jpeg"))
	f.Fuzz(func(t *testing.T, src []byte) {
		if len(src) > 1<<20 {
			return
		}
		_, _ = Detect(src)
		out, err := Clean(src)
		if err == nil {
			if err := VerifyClean(out); err != nil {
				t.Fatalf("unstable output: %v", err)
			}
		}
	})
}

func BenchmarkPNG(b *testing.B) {
	var src bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&src, image.NewGray(image.Rect(0, 0, 2048, 2048))); err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"clean", "stream", "verify"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(src.Len()))
			for b.Loop() {
				var err error
				switch name {
				case "stream":
					err = StreamPNG(io.Discard, bytes.NewReader(src.Bytes()))
				case "clean":
					_, err = Clean(src.Bytes())
				case "verify":
					err = VerifyClean(src.Bytes())
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
