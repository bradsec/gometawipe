package gometawipe

import (
	"errors"
	"io"
)

const jxlStart = "\x00\x00\x00\x0cJXL \r\n\x87\n"

// cleanJXL keeps the coded picture. The picture itself holds the rotation.
func cleanJXL(data []byte, report *Report) ([]byte, error) {
	out := append(make([]byte, 0, len(data)), jxlStart...)
	first, picture := true, false
	for data = data[len(jxlStart):]; len(data) > 0; first = false {
		kind, body, rest := nextBox(data)
		if kind == "" {
			if picture && trailer(data) == nil {
				break
			}
			return nil, io.ErrUnexpectedEOF
		}
		if first != (kind == "ftyp") || first && len(body) < 8 {
			return nil, errors.New("invalid JPEG XL container")
		}
		whole := data[:len(data)-len(rest)]
		data = rest
		switch kind {
		case "ftyp":
			body = []byte("jxl \x00\x00\x00\x00jxl ")
			out = append(append(out, "\x00\x00\x00\x14ftyp"...), body...)
		case "jxlc", "jxlp":
			picture = true
			out = append(out, whole...)
		case "jxll", "jxli":
			out = append(out, whole...)
		default:
			report.jxl(kind, whole, body)
		}
	}
	if !picture {
		return nil, errors.New("no picture in JPEG XL")
	}
	return out, nil
}

func (r *Report) jxl(kind string, whole, body []byte) {
	if r == nil {
		return
	}
	switch kind {
	case "Exif":
		if len(body) > 4 {
			r.exif(body[4:])
			r.Orientation = 0
		}
	case "xml ":
		r.xmp(body)
	case "jumb":
		r.observe("C2PA", whole)
	case "brob":
		if len(body) >= 4 {
			r.EXIF = r.EXIF || string(body[:4]) == "Exif"
			r.XMP = r.XMP || string(body[:4]) == "xml "
			r.C2PA = r.C2PA || string(body[:4]) == "jumb"
		}
		r.detail("Image compressed metadata", "present")
	case "jbrd":
		// It rebuilds the original JPEG file, including its metadata.
		r.detail("Image original JPEG data", "present")
	default:
		r.detail("Image private data", "present")
	}
}
