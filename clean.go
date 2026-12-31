// Package gometawipe removes container metadata from JPEG, PNG, WebP, GIF, SVG, HEIC,
// AVIF and JPEG XL images, MOV, MP4, WebM and MKV videos, and MP3, M4A, AAC, FLAC,
// WAV, AIFF and Ogg sound.
package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/jpeg"
	"io"
	"slices"
)

const pngHeader = "\x89PNG\r\n\x1a\n"

// Clean returns a copy with removable metadata cleared.
// JPEG and WebP keep a minimal EXIF block when viewers need it to rotate the image.
// It also keeps the HDR gain map of iPhone photos, without its other metadata.
// Display P3 and Adobe RGB profiles are replaced with generic ones. Others are removed.
// Sound keeps its encoded audio. FLAC also keeps any unusual speaker layout.
// It checks container structure, not the validity of compressed media.
func Clean(data []byte) ([]byte, error) {
	return process(data, nil)
}

// VerifyClean checks whether another metadata pass would change the file.
// It does not attest to the contents of the pixels or validate signatures.
func VerifyClean(data []byte) error {
	if bytes.HasPrefix(data, []byte(pngHeader)) {
		src := bytes.NewReader(data)
		rest := matcher(data)
		if err := StreamPNG(&rest, src); err != nil {
			return err
		}
		if len(rest) != 0 {
			return errMetadata
		}
		return nil
	}
	clean, err := process(data, nil)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, clean) {
		return errMetadata
	}
	return nil
}

// ErrUnsupportedFormat reports data that is not one of the supported
// formats. Damaged files and unsupported variants, such as fragmented MP4, return
// other errors.
var ErrUnsupportedFormat = errors.New("expected JPEG, PNG, WebP, GIF, SVG, HEIC, AVIF, JPEG XL, MOV, MP4, WebM, MKV, MP3, M4A, AAC, FLAC, WAV, AIFF or Ogg")

var errMetadata = errors.New("removable metadata or trailing data remains")

// matcher holds the bytes still expected and fails on the first difference.
type matcher []byte

func (m *matcher) Write(p []byte) (int, error) {
	rest, ok := bytes.CutPrefix(*m, p)
	if !ok {
		return 0, errMetadata
	}
	*m = rest
	return len(p), nil
}

func process(data []byte, report *Report) ([]byte, error) {
	var clean func([]byte, *Report) ([]byte, error)
	var format string
	switch {
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		format, clean = "webp", cleanWebP
	case bytes.HasPrefix(data, []byte(pngHeader)):
		format, clean = "png", cleanPNG
	case bytes.HasPrefix(data, []byte{0xff, 0xd8}):
		format, clean = "jpeg", cleanJPEG
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		format, clean = "gif", cleanGIF
	case bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\ufeff"))), []byte("<")):
		format, clean = "svg", cleanSVG
	case heifFormat(data) != "":
		format, clean = heifFormat(data), cleanHEIF
	case bytes.HasPrefix(data, []byte(jxlStart)):
		format, clean = "jxl", cleanJXL
	case bytes.HasPrefix(data, []byte(matroskaStart)), len(data) >= 8 && videoStart(string(data[4:8])):
		return cleanVideo(data, report)
	default:
		format = audioFormat(data)
		switch format {
		case "mp3":
			clean = cleanMP3
		case "aac":
			clean = cleanAAC
		case "flac", "wav", "aiff":
			clean = cleanAudio
		case "ogg":
			clean = cleanOgg
		default:
			return nil, ErrUnsupportedFormat
		}
	}
	if report != nil {
		report.Format = format
	}
	return clean(data, report)
}

func cleanPNG(data []byte, report *Report) ([]byte, error) {
	var out bytes.Buffer
	dst := io.Discard
	if report == nil {
		out.Grow(len(data))
		dst = &out
	}
	if err := filterPNG(dst, bytes.NewReader(data), report); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func cleanJPEG(data []byte, report *Report) ([]byte, error) {
	s, err := scanJPEG(data, make([]byte, 0, len(data)), report)
	if err != nil {
		return nil, err
	}
	gain, found := s.findGainMap(data)
	if report != nil {
		report.GainMap = found
	}
	var orientation []byte
	if s.orientation > 1 {
		orientation = segment(0xe1, "Exif\x00\x00"+string(orientationEXIF(s.orientation)))
	}
	var icc []byte
	if generic := genericICC(s.icc.name()); generic != nil && s.components == 3 {
		icc = jpegProfile(generic)
	}
	if gain != nil {
		exif := orientation
		if s.hasHDR {
			exif = segment(0xe1, "Exif\x00\x00"+string(hdrEXIF(s.orientation, s.hdr)))
		}
		aux := gain.jpeg()
		size := int64(len(s.out)) + int64(len(exif)+len(icc)+mpfSize)
		if index := pictureIndex(s.head+len(exif), size, int64(len(aux))); index != nil {
			head := slices.Concat(exif, index, icc)
			return append(slices.Insert(s.out, s.head, head...), aux...), nil
		}
	}
	return slices.Insert(s.out, s.head, slices.Concat(orientation, icc)...), nil
}

// jpegScan is one JPEG picture without its metadata, and the parts of the
// metadata that affect how it looks.
type jpegScan struct {
	out  []byte // the picture
	head int    // where kept metadata belongs in out
	rest []byte // everything after the picture

	width, height, components int
	orientation               int // from 1 to 8, or 0
	icc                       jpegICC

	hdr          [2]uint32 // see appleHDR
	hasHDR       bool
	gainXMP      []byte // set if this picture is an Apple gain map
	otherGainMap bool   // describes a gain map in another format
	mpf          []byte
	mpfAt        int // position of the TIFF header in the source
}

// observe records the APP1 and APP2 data that affects how the picture looks.
func (s *jpegScan) observe(marker byte, payload []byte, at int) {
	if exif, ok := bytes.CutPrefix(payload, []byte("Exif\x00\x00")); ok && marker == 0xe1 {
		if s.orientation == 0 {
			s.orientation = orientation(exif)
			if s.orientation > 1 {
				s.head = len(s.out)
			}
		}
		if !s.hasHDR {
			s.hdr, s.hasHDR = appleHDR(exif)
		}
		return
	}
	switch marker {
	case 0xe1:
		if bytes.Contains(payload, []byte(appleGainMap)) {
			s.gainXMP = payload
		}
		s.otherGainMap = s.otherGainMap || bytes.Contains(payload, []byte("hdrgm:Version"))
	case 0xe2:
		s.icc.add(payload)
		if tiff, ok := bytes.CutPrefix(payload, []byte("MPF\x00")); ok && s.mpf == nil {
			s.mpf, s.mpfAt = tiff, at+4
		}
		s.otherGainMap = s.otherGainMap || bytes.HasPrefix(payload, []byte(isoGainMap))
	}
}

// scanJPEG reads one picture and appends it to out.
func scanJPEG(data, out []byte, report *Report) (*jpegScan, error) {
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	size := len(data)
	s := &jpegScan{out: append(out, data[:2]...), head: 2}
	data = data[2:]
	inScan, seenScan := false, false
	for len(data) >= 2 {
		if inScan {
			i := bytes.IndexByte(data, 0xff)
			if i < 0 {
				break
			}
			s.out = append(s.out, data[:i]...)
			data = data[i:]
		}
		for len(data) > 1 && data[0] == 0xff && data[1] == 0xff {
			data = data[1:]
		}
		if len(data) < 2 || data[0] != 0xff {
			break
		}
		marker := data[1]
		// Stuffed FF bytes and restart markers belong to the compressed scan.
		if inScan && (marker == 0 || marker >= 0xd0 && marker <= 0xd7) {
			s.out = append(s.out, data[:2]...)
			data = data[2:]
			continue
		}
		if marker == 0xd9 && seenScan {
			s.out, s.rest = append(s.out, 0xff, 0xd9), data[2:]
			return s, nil
		}
		if len(data) < 4 {
			break
		}
		n := 2 + int(binary.BigEndian.Uint16(data[2:]))
		if n < 4 || n > len(data) {
			break
		}
		part := data[:n]
		data = data[n:]
		inScan = marker == 0xda
		switch marker {
		case 0xda:
			if !seenScan {
				report.profile(s.icc.name())
			}
			seenScan = true
		case 0xc0, 0xc1, 0xc2:
			if s.components != 0 {
				return nil, errors.New("multiple JPEG frames")
			}
			if n >= 10 {
				s.height, s.width = int(binary.BigEndian.Uint16(part[5:])), int(binary.BigEndian.Uint16(part[7:]))
				s.components = int(part[9])
			}
		case 0xc4, 0xdb, 0xdd:
		case 0xeb, 0xe1, 0xe2, 0xed, 0xfe:
			if !seenScan {
				s.observe(marker, part[4:], size-len(data)-n+4)
			}
			if report != nil {
				kind := "COM"
				switch marker {
				case 0xeb:
					kind = "APP11"
				case 0xe1:
					kind = "APP1"
				case 0xe2:
					kind = "APP2"
				case 0xed:
					kind = "APP13"
				}
				report.observe(kind, part[4:])
			}
			continue
		case 0xee:
			// Preserve only the Adobe color transform, required by CMYK decoders.
			if n >= 16 && string(part[4:9]) == "Adobe" && part[15] <= 2 {
				s.out = append(s.out, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, part[15])
			}
			continue
		default:
			if marker >= 0xe0 && marker <= 0xef || marker == 0xfe {
				continue
			}
			return nil, errors.New("unsupported JPEG marker")
		}
		s.out = append(s.out, part...)
	}
	return nil, errors.New("invalid or incomplete JPEG")
}
