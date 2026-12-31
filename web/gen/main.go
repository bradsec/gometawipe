package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

// A public domain photo with the metadata its phone wrote. Only the picture was
// cropped and made smaller. Source: "Piedras Blancas Elephant Seal Rookery",
// https://commons.wikimedia.org/wiki/File:Piedras_Blancas_Elephant_Seal_Rookery_(29063156566).jpg
//
//go:embed seals.jpg
var seals []byte

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gen output-directory")
	}
	dir := os.Args[1]
	check(os.MkdirAll(dir, 0755))
	check(os.WriteFile(filepath.Join(dir, "photo.jpg"), seals, 0644))
	var buf bytes.Buffer
	check(png.Encode(&buf, draw(1000, 1000, abstract)))
	// Insert chunks after IHDR.
	data := bytes.Clone(buf.Bytes()[:33])
	data = append(data, chunk("tEXt", []byte("parameters\x00Flowing ribbons of coral, violet and gold, a luminous pearl, midnight sky"))...)
	data = append(data, chunk("caBX", store("ai-image.png", "image/png", "Sample Image Generator"))...)
	check(os.WriteFile(filepath.Join(dir, "ai-image.png"), append(data, buf.Bytes()[33:]...), 0644))
	check(os.WriteFile(filepath.Join(dir, "ai-music.wav"), music(), 0644))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func draw(w, h int, pixel func(float64, float64) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, pixel(float64(x)/float64(w), float64(y)/float64(h)))
		}
	}
	return img
}

func mix(a, b uint32, t float64) color.RGBA {
	t = min(1, max(0, t))
	channel := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + .5) }
	return color.RGBA{channel(uint8(a>>16), uint8(b>>16)), channel(uint8(a>>8), uint8(b>>8)), channel(uint8(a), uint8(b)), 255}
}

func abstract(x, y float64) color.RGBA {
	r := math.Hypot(x-.5, y-.5)
	if r < .17 {
		return mix(0xfffee4, 0xf68ca8, math.Hypot(x-.44, y-.43)*4)
	}
	angle := math.Atan2(y-.5, x-.5)
	wave := .5 + .5*math.Cos(5*angle+22*r+1.4*math.Sin(3*angle+12*r))
	t := wave * math.Exp(-4*(r-.33)*(r-.33))
	if t < .48 {
		return mix(0x161536, 0x7651be, t/.48)
	}
	if t < .84 {
		return mix(0x7651be, 0xfa697a, (t-.48)/.36)
	}
	return mix(0xfa697a, 0xffdb89, (t-.84)/.16)
}

func chunk(kind string, p []byte) []byte {
	b := append(binary.BigEndian.AppendUint32(nil, uint32(len(p))), kind...)
	b = append(b, p...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// music returns a short tune with the kinds of tags that music generators write.
func music() []byte {
	const rate = 22050
	notes := []float64{261.63, 329.63, 392, 523.25, 392, 329.63, 261.63}
	const step = rate * 2 / 5
	samples := make([]byte, 0, 2*step*len(notes))
	for _, hz := range notes {
		for i := range step {
			t := float64(i) / rate
			fade := min(1, t*100) * math.Exp(-6*t) * min(1, float64(step-i)/200)
			v := fade * (math.Sin(2*math.Pi*hz*t) + .3*math.Sin(4*math.Pi*hz*t))
			samples = binary.LittleEndian.AppendUint16(samples, uint16(int16(9000*v)))
		}
	}
	riff := func(kind string, parts ...[]byte) []byte {
		p := bytes.Join(parts, nil)
		b := append(binary.LittleEndian.AppendUint32([]byte(kind), uint32(len(p))), p...)
		return append(b, make([]byte, len(p)&1)...)
	}
	format := binary.LittleEndian.AppendUint32([]byte{1, 0, 1, 0}, rate)
	format = append(binary.LittleEndian.AppendUint32(format, 2*rate), 2, 0, 16, 0)
	prompt := "TXXX\x00\x00\x00\x39\x00\x00\x00prompt\x00Gentle music box melody, slow and warm, no vocals"
	tag := append([]byte("ID3\x03\x00\x00\x00\x00\x00"), byte(len(prompt)))
	return riff("RIFF", []byte("WAVE"), riff("fmt ", format), riff("data", samples),
		riff("LIST", []byte("INFO"), riff("INAM", []byte("Sample Tune")), riff("IART", []byte("Sample Artist")),
			riff("ISFT", []byte("Sample Music Generator")), riff("ICMT", []byte("Made-up details for this example"))),
		riff("id3 ", tag, []byte(prompt)),
		riff("C2PA", store("ai-music.wav", "audio/wav", "Sample Music Generator")))
}

// store returns unsigned credentials. Each argument must be under 24 bytes.
func store(title, format, generator string) []byte {
	text := func(s string) string { return string([]byte{0x60 + byte(len(s))}) + s }
	box := func(kind string, p []byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(p)+8)), kind...), p...)
	}
	super := func(id, label string, p []byte) []byte {
		desc := box("jumd", []byte(id+"\x00\x11\x00\x10\x80\x00\x00\xaa\x00\x38\x9b\x71\x03"+label+"\x00"))
		return box("jumb", append(desc, p...))
	}
	const source = "http://cv.iptc.org/newscodes/digitalsourcetype/trainedAlgorithmicMedia"
	actions := "\xa1gactions\x81\xa3factionlc2pa.createdmsoftwareAgent\xa1dname" + text(generator) + "qdigitalSourceType\x78" + string(rune(len(source))) + source
	assertion := super("cbor", "c2pa.actions.v2", box("cbor", []byte(actions)))
	claim := "\xa4hdc:title" + text(title) + "idc:format" + text(format) + "jinstanceIDjurn:sampleoclaim_generator" + text(generator)
	body := append(super("c2as", "c2pa.assertions", assertion), super("c2cl", "c2pa.claim", box("cbor", []byte(claim)))...)
	return super("c2pa", "c2pa", super("c2ma", "urn:sample", body))
}
