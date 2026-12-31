package gometawipe

import (
	"bytes"
	"errors"
	"image/gif"
)

func cleanGIF(data []byte, report *Report) ([]byte, error) {
	reader := bytes.NewReader(data)
	cfg, err := gif.DecodeConfig(reader)
	if err != nil {
		return nil, err
	}
	invalid := errors.New("invalid GIF")
	if cfg.Width == 0 || cfg.Height == 0 {
		return nil, invalid
	}
	start := len(data) - reader.Len()
	out := bytes.Clone(data[:start])
	seenFrame := false
	for start < len(data) {
		block := data[start:]
		var pos int
		switch block[0] {
		case ';':
			if !seenFrame {
				return nil, invalid
			}
			return append(out, ';'), nil
		case ',':
			if len(block) < 11 {
				return nil, invalid
			}
			pos = 11 // descriptor and LZW minimum code size
			if block[9]&0x80 != 0 {
				pos += 3 << (1 + (block[9] & 7))
			}
			if pos >= len(block) || block[pos] == 0 || block[pos-1] < 2 || block[pos-1] > 8 {
				return nil, invalid
			}
			seenFrame = true
		case '!':
			if len(block) < 3 {
				return nil, invalid
			}
			pos = 2
		default:
			return nil, invalid
		}
		var payload []byte
		for {
			if pos >= len(block) {
				return nil, invalid
			}
			size := int(block[pos])
			pos++
			if size == 0 {
				break
			}
			if size > len(block)-pos {
				return nil, invalid
			}
			if report != nil && block[0] == '!' {
				payload = append(payload, block[pos:pos+size]...)
			}
			pos += size
		}
		block = block[:pos]
		start += pos
		if block[0] == ',' {
			out = append(out, block...)
			continue
		}
		switch block[1] {
		case 0xf9:
			if len(block) != 8 || block[2] != 4 {
				return nil, invalid
			}
			out = append(out, block...)
		case 0xfe:
			if report != nil {
				report.detail("GIF comment", string(payload))
				report.observe("metadata", payload)
			}
		case 0xff:
			if block[2] != 11 || len(block) < 15 {
				return nil, invalid
			}
			id := string(block[3:14])
			if id == "NETSCAPE2.0" || id == "ANIMEXTS1.0" {
				if len(block) != 19 || block[14] != 3 || block[15] != 1 {
					return nil, invalid
				}
				out = append(out, block...)
				continue
			}
			if report == nil {
				continue
			}
			switch id {
			case "XMP DataXMP":
				// GIF XMP packets can use XML bytes as sub-block lengths.
				report.observe("XMP ", block[14:])
				report.observe("metadata", payload[11:])
			case "C2PA_GIF\x01\x00\x00":
				report.observe("caBX", payload[11:])
			default:
				report.observe("metadata", payload)
			}
		default:
			return nil, errors.New("unsupported GIF extension")
		}
	}
	return nil, errors.New("incomplete GIF")
}
