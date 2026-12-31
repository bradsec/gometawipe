package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
)

func cleanWebP(data []byte, report *Report) ([]byte, error) {
	invalid := errors.New("invalid WebP container")
	le := binary.LittleEndian
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, invalid
	}
	size := le.Uint32(data[4:])
	if size < 4 || uint64(size) > uint64(len(data)-8) {
		return nil, invalid
	}
	out := make([]byte, 12, int(size)+8)
	copy(out, data)
	data = data[12 : int(size)+8]
	var width, height uint32
	var extended, animated, timing, alpha, frame bool
	var orient int
	var profile string
	for len(data) > 0 {
		if len(data) < 8 {
			return nil, invalid
		}
		n := le.Uint32(data[4:])
		if uint64(n)+uint64(n&1) > uint64(len(data)-8) {
			return nil, invalid
		}
		end := 8 + int(n)
		kind, payload := string(data[:4]), data[8:end]
		part := data[:end]
		data = data[end+int(n&1):]
		switch kind {
		case "ANIM":
			if !animated || timing || n != 6 {
				return nil, invalid
			}
			timing = true
		case "ANMF":
			part, ok := webpAnimationFrame(payload, width, height)
			if !timing || !ok {
				return nil, invalid
			}
			frame = true
			out = append(out, part...)
			continue
		case "VP8X":
			if extended || frame || n != 10 {
				return nil, invalid
			}
			extended, animated = true, payload[0]&2 != 0
			width = 1 + (le.Uint32(payload[4:]) & 0xffffff)
			height = 1 + (le.Uint32(payload[6:]) >> 8)
			out = append(out, part...)
			// Retain only the transparency and animation flags and clear reserved bytes.
			le.PutUint32(out[20:], uint32(payload[0]&0x12))
			continue
		case "ALPH":
			if !extended || animated || alpha || frame || n < 2 || out[20]&0x10 == 0 {
				return nil, invalid
			}
			alpha = true
		case "VP8 ", "VP8L":
			w, h := webpSize(kind, payload)
			if frame || animated || alpha && kind == "VP8L" || w == 0 || h == 0 || extended && (width != w || height != h) {
				return nil, invalid
			}
			frame = true
		case "C2PA", "XMP ", "EXIF", "ICCP":
			if kind == "EXIF" && orient == 0 {
				orient = orientation(bytes.TrimPrefix(payload, []byte("Exif\x00\x00")))
			}
			if kind == "ICCP" && profile == "" && !frame {
				profile = identifyICC(payload)
				report.profile(profile)
			}
			if report != nil {
				report.observe(kind, payload)
			}
			continue
		default:
			continue
		}
		out = append(out, part...)
		if n&1 != 0 {
			out = append(out, 0)
		}
	}
	if !frame {
		return nil, invalid
	}
	if extended && orient > 1 {
		exif := orientationEXIF(orient)
		out = append(le.AppendUint32(append(out, "EXIF"...), uint32(len(exif))), exif...)
		out[20] |= 0x08
	}
	if icc := genericICC(profile); extended && icc != nil {
		// The profile must directly follow the 18-byte VP8X chunk. Its length is even.
		part := append(le.AppendUint32([]byte("ICCP"), uint32(len(icc))), icc...)
		out = slices.Insert(out, 30, part...)
		out[20] |= 0x20
	}
	le.PutUint32(out[4:], uint32(len(out)-8))
	return out, nil
}

// webpSize returns the dimensions of a compressed image, or zeros if its header is invalid.
func webpSize(kind string, p []byte) (width, height uint32) {
	le := binary.LittleEndian
	if kind == "VP8 " {
		if len(p) < 10 || p[0]&1 != 0 || string(p[3:6]) != "\x9d\x01\x2a" {
			return 0, 0
		}
		return uint32(le.Uint16(p[6:]) & 0x3fff), uint32(le.Uint16(p[8:]) & 0x3fff)
	}
	if len(p) < 5 || p[0] != 0x2f || p[4]&0xe0 != 0 {
		return 0, 0
	}
	bits := le.Uint32(p[1:])
	return 1 + (bits & 0x3fff), 1 + ((bits >> 14) & 0x3fff)
}

// webpAnimationFrame returns the chunk for one frame, without unknown data that
// its container can hold.
func webpAnimationFrame(p []byte, width, height uint32) ([]byte, bool) {
	le := binary.LittleEndian
	if len(p) < 16 {
		return nil, false
	}
	x, y := 2*(le.Uint32(p)&0xffffff), 2*(le.Uint32(p[2:])>>8)
	w, h := 1+(le.Uint32(p[6:])&0xffffff), 1+(le.Uint32(p[8:])>>8)
	if x+w > width || y+h > height {
		return nil, false
	}
	out := append([]byte("ANMF\x00\x00\x00\x00"), p[:16]...)
	out[23] &= 3 // blending and disposal
	var alpha, image bool
	for p = p[16:]; len(p) > 0; {
		if len(p) < 8 {
			return nil, false
		}
		n := uint64(le.Uint32(p[4:]))
		end := 8 + n + n&1
		if end > uint64(len(p)) {
			return nil, false
		}
		kind, payload, part := string(p[:4]), p[8:8+n], p[:8+n]
		p = p[end:]
		switch kind {
		case "ALPH":
			if alpha || image || n < 2 {
				return nil, false
			}
			alpha = true
		case "VP8 ", "VP8L":
			fw, fh := webpSize(kind, payload)
			if image || alpha && kind == "VP8L" || fw != w || fh != h {
				return nil, false
			}
			image = true
		default:
			continue
		}
		out = append(out, part...)
		if n&1 != 0 {
			out = append(out, 0)
		}
	}
	le.PutUint32(out[4:], uint32(len(out)-8))
	return out, image
}
