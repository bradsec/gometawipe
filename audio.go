package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
)

// maxJunk limits unrecognised bytes that cleaning may drop around the sound.
// More than this can mean that the sound itself was misread.
const maxJunk = 64 << 10

var errJunk = errors.New("too much unrecognised data around the sound")

// audioFormat names the format of a sound file, or returns "".
func audioFormat(data []byte) string {
	tagged := false
	for n := id3Size(data); n > 0; n = id3Size(data) {
		data, tagged = data[min(n, len(data)):], true
	}
	switch {
	case bytes.HasPrefix(data, []byte("fLaC")):
		return "flac"
	case adtsFrame(data) > 0:
		return "aac"
	case tagged || mp3Frame(data) > 0:
		return "mp3"
	case bytes.HasPrefix(data, []byte("OggS")):
		return "ogg"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		return "wav"
	case len(data) >= 12 && string(data[:4]) == "FORM" && (string(data[8:12]) == "AIFF" || string(data[8:12]) == "AIFC"):
		return "aiff"
	}
	return ""
}

// id3Size returns the full length that an ID3v2 tag at the start of p claims,
// which can exceed len(p), or 0.
func id3Size(p []byte) int {
	if len(p) < 10 || string(p[:3]) != "ID3" || p[3] == 0xff || p[4] == 0xff || (p[6]|p[7]|p[8]|p[9])&0x80 != 0 {
		return 0
	}
	n := 10 + syncsafeInt(p[6:])
	if p[3] == 4 && p[5]&0x10 != 0 {
		n += 10
	}
	return n
}

func syncsafeInt(p []byte) int {
	return int(p[0])<<21 | int(p[1])<<14 | int(p[2])<<7 | int(p[3])
}

// tagAt returns the length of a complete tag at the start of p, or 0.
func tagAt(p []byte, r *Report) int {
	n := 0
	switch {
	case bytes.HasPrefix(p, []byte("ID3")):
		if n = id3Size(p); n > 0 && n <= len(p) {
			r.id3(p[:n])
		}
	case bytes.HasPrefix(p, []byte("APETAGEX")) && len(p) >= 32:
		size := binary.LittleEndian.Uint32(p[12:])
		if uint64(size) > uint64(len(p)-32) {
			return 0
		}
		n = 32 + int(size)
		r.ape(p[32:n])
	case bytes.HasPrefix(p, []byte("TAG")) && len(p) >= 128:
		n = 128
		r.id3v1(p[:n])
	}
	if n > len(p) {
		return 0
	}
	return n
}

// trimTags removes the tags that end a file. They must go before the sound is
// read, because the last frame can be cut short and appear to include them.
func trimTags(p []byte, r *Report) []byte {
	for {
		n := len(p)
		tail := func(size int) []byte { return p[max(0, n-size):] }
		switch {
		case n >= 128 && bytes.HasPrefix(tail(128), []byte("TAG")):
			r.id3v1(tail(128))
			p = p[:n-128]
			if n >= 355 && string(p[n-355:n-351]) == "TAG+" {
				p = p[:n-355]
			}
		case n >= 32 && bytes.HasPrefix(tail(32), []byte("APETAGEX")):
			footer := tail(32)
			size := uint64(binary.LittleEndian.Uint32(footer[12:]))
			head := uint64(footer[23]>>7) * 32 // the last flag says whether a header exists
			if size < 32 || size+head > uint64(n) {
				return p
			}
			r.ape(p[n-int(size) : n-32])
			p = p[:n-int(size+head)]
		case n >= 15 && string(tail(9)) == "LYRICS200":
			size, err := strconv.ParseUint(string(p[n-15:n-9]), 10, 32)
			if err != nil || int(size) > n-15 || !bytes.HasPrefix(p[n-15-int(size):], []byte("LYRICSBEGIN")) {
				return p
			}
			r.audioDetail("Lyrics", "Lyrics3 tag")
			p = p[:n-15-int(size)]
		case n >= 9 && string(tail(9)) == "LYRICSEND":
			i := bytes.LastIndex(tail(5200), []byte("LYRICSBEGIN"))
			if i < 0 {
				return p
			}
			r.audioDetail("Lyrics", "Lyrics3 tag")
			p = p[:n-len(tail(5200))+i]
		case n >= 20 && string(tail(10)[:3]) == "3DI":
			footer := tail(10)
			start := n - 20 - syncsafeInt(footer[6:])
			if (footer[6]|footer[7]|footer[8]|footer[9])&0x80 != 0 || start < 0 || id3Size(p[start:]) != n-start {
				return p
			}
			r.id3(p[start:])
			p = p[:start]
		default:
			return p
		}
	}
}

// trailer checks the padding and unknown data that cleaning drops after the sound.
func trailer(p []byte) error {
	if len(p)-bytes.Count(p, []byte{0}) > maxJunk {
		return errJunk
	}
	return nil
}

// mp3Frame returns the length of the layer III frame whose header starts p, or 0.
// Frames without a stated bitrate have no known length and are not supported.
func mp3Frame(p []byte) int {
	if len(p) < 4 || p[0] != 0xff || p[1]&0xe6 != 0xe2 || p[3]&3 == 2 {
		return 0
	}
	version, rate, bits := p[1]>>3&3, p[2]>>2&3, p[2]>>4
	if version == 1 || rate == 3 || bits == 0 || bits == 15 {
		return 0
	}
	hz := [3]int{44100, 48000, 32000}[rate]
	kbps, factor := [14]int{8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}, 72000
	switch version {
	case 3:
		kbps, factor = [14]int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}, 144000
	case 2:
		hz /= 2
	case 0:
		hz /= 4
	}
	return factor*kbps[bits-1]/hz + int(p[2]>>1&1)
}

// adtsFrame returns the length that an AAC frame header states, or 0.
func adtsFrame(p []byte) int {
	if len(p) < 7 || p[0] != 0xff || p[1]&0xf6 != 0xf0 || p[2]>>2&15 > 12 {
		return 0
	}
	n := int(p[3]&3)<<11 | int(p[4])<<3 | int(p[5]>>5)
	if n < 9-2*int(p[1]&1) {
		return 0
	}
	return n
}

func cleanAAC(data []byte, report *Report) ([]byte, error) {
	data = trimTags(data, report)
	out := make([]byte, 0, len(data))
	for count := 0; len(data) > 0; {
		if n := tagAt(data, report); n > 0 {
			data = data[n:]
			continue
		}
		n := adtsFrame(data)
		if n == 0 {
			if count < 2 || len(bytes.Trim(data, "\x00")) > 0 {
				return nil, errors.New("the AAC sound is damaged or followed by unrecognised data")
			}
			break
		}
		if n > len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		count++
		out, data = append(out, data[:n]...), data[n:]
	}
	if len(out) == 0 {
		return nil, ErrUnsupportedFormat
	}
	return out, nil
}

func cleanMP3(data []byte, report *Report) ([]byte, error) {
	if report != nil {
		_, err := mp3Frames(nil, data, report)
		return nil, err
	}
	out, err := mp3Frames(make([]byte, 0, len(data)), data, nil)
	// Removing data can bring bytes together that look like another tag.
	for range 4 {
		if err != nil {
			return nil, err
		}
		n := len(out)
		if out, err = mp3Frames(out[:0], out, nil); len(out) == n {
			return out, err
		}
	}
	return nil, errors.New("ambiguous MP3 tags")
}

// mp3Frames appends the frames in data to dst, which may share its memory.
func mp3Frames(dst, data []byte, r *Report) ([]byte, error) {
	all := data
	data = trimTags(data, r)
	count := 0
	for pos := 0; pos < len(data); {
		p := data[pos:]
		if n := tagAt(p, r); n > 0 {
			pos += n
			continue
		}
		if id3Size(p) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		n := mp3Frame(p)
		whole := n > 0 && n <= len(p)
		next := pos + n
		if n > len(p) && next <= len(all) && len(trimTags(all[next:], nil)) == 0 {
			return nil, errors.New("the last MP3 frame looks like a tag")
		}
		if !whole || n < len(p) && mp3Frame(p[n:]) == 0 && tagAt(p[n:], nil) == 0 {
			var err error
			if next, err = mp3Resync(data, pos+1); err != nil {
				if count == 0 {
					err = ErrUnsupportedFormat
				}
				return nil, err
			}
			// A new frame or tag inside this one shows that it was cut short.
			whole = whole && pos+n <= next
		}
		if whole {
			count++
			if r == nil {
				dst = append(dst, p[:n]...)
			}
		}
		pos = next
	}
	if count < 2 {
		return nil, ErrUnsupportedFormat
	}
	return dst, nil
}

// mp3Resync finds the next tag or run of frames after unrecognised data.
func mp3Resync(data []byte, pos int) (int, error) {
	for junk := 0; pos < len(data); pos++ {
		p := data[pos:]
		if tagAt(p, nil) > 0 {
			return pos, nil
		}
		for i := range 3 {
			n := mp3Frame(p)
			if n == 0 || n > len(p) {
				break
			}
			if p = p[n:]; i == 2 || len(p) == 0 {
				return pos, nil
			}
		}
		if data[pos] != 0 {
			if junk++; junk > maxJunk {
				return 0, errJunk
			}
		}
	}
	return pos, nil
}

type oggPage struct {
	raw, lacing, body []byte
}

func readOggPage(p []byte) (oggPage, error) {
	if len(p) < 27 {
		return oggPage{}, io.ErrUnexpectedEOF
	}
	if string(p[:4]) != "OggS" || p[4] != 0 {
		return oggPage{}, errors.New("invalid Ogg page")
	}
	head := 27 + int(p[26])
	if len(p) < head {
		return oggPage{}, io.ErrUnexpectedEOF
	}
	n := head
	for _, size := range p[27:head] {
		n += int(size)
	}
	if len(p) < n {
		return oggPage{}, io.ErrUnexpectedEOF
	}
	page := oggPage{p[:n], p[27:head], p[head:n]}
	if oggCRC(page.raw) != binary.LittleEndian.Uint32(p[22:]) {
		return oggPage{}, errors.New("damaged Ogg page")
	}
	return page, nil
}

var oggTable = func() (table [256]uint32) {
	for i := range table {
		crc := uint32(i) << 24
		for range 8 {
			crc = crc<<1 ^ (crc>>31)*0x04c11db7
		}
		table[i] = crc
	}
	return table
}()

// oggCRC treats the checksum field as zero, as the format requires.
func oggCRC(page []byte) (crc uint32) {
	for i, b := range page {
		if i >= 22 && i < 26 {
			b = 0
		}
		crc = crc<<8 ^ oggTable[byte(crc>>24)^b]
	}
	return crc
}

func cleanOgg(data []byte, report *Report) ([]byte, error) {
	data = trimTags(data, report)
	le := binary.LittleEndian
	var headers [][]byte
	var packet []byte
	var serial uint32
	need, read := 1, 0
	out := make([]byte, 0, len(data))
	var pages, last uint32
	var ended, sound, partial bool
	for len(data) > 0 {
		if pages > 0 && !bytes.HasPrefix(data, []byte("OggS")) {
			if err := trailer(data); err != nil {
				return nil, err
			}
			break
		}
		page, err := readOggPage(data)
		if err != nil {
			return nil, err
		}
		data = data[len(page.raw):]
		flags, id := page.raw[5], le.Uint32(page.raw[14:])
		if read == 0 {
			serial = id
		}
		if read > 0 && (flags&2 != 0 || id != serial) || ended {
			return nil, errors.New("several streams in one Ogg file are unsupported")
		}
		// Renumbering the pages would hide a gap in the sound.
		if number := le.Uint32(page.raw[18:]); read > 0 && number != last+1 {
			return nil, errors.New("pages are missing from the Ogg file")
		}
		last = le.Uint32(page.raw[18:])
		ended = flags&4 != 0
		read++
		if len(headers) == need {
			// Sound pages keep their packets and times. Only the page number changes.
			if n := len(page.lacing); n > 0 {
				sound, partial = true, page.lacing[n-1] == 255
			}
			at := len(out)
			out = append(out, page.raw...)
			le.PutUint32(out[at+18:], pages)
			le.PutUint32(out[at+22:], oggCRC(out[at:]))
			pages++
			continue
		}
		if (flags&1 != 0) != (packet != nil) {
			return nil, errors.New("invalid Ogg header packets")
		}
		body := page.body
		for _, size := range page.lacing {
			if len(headers) == need {
				return nil, errors.New("the Ogg sound shares a page with its header")
			}
			packet = append(packet, body[:size]...)
			body = body[size:]
			if packet == nil {
				packet = []byte{}
			}
			if size == 255 {
				continue
			}
			headers = append(headers, packet)
			packet = nil
			if len(headers) == 1 {
				switch {
				case bytes.HasPrefix(headers[0], []byte("OpusHead")):
					need = 2
				case bytes.HasPrefix(headers[0], []byte("\x01vorbis")):
					need = 3
				default:
					return nil, errors.New("only Opus and Vorbis sound is supported in Ogg files")
				}
			}
		}
		if len(headers) < need {
			continue
		}
		// Opus comments have no end marker. Vorbis comments end with a set bit.
		magic, end := "OpusTags", []byte(nil)
		if need == 3 {
			magic, end = "\x03vorbis", []byte{1}
		}
		comments, ok := bytes.CutPrefix(headers[1], []byte(magic))
		if !ok || need == 3 && !bytes.HasPrefix(headers[2], []byte("\x05vorbis")) {
			return nil, errors.New("invalid Ogg header packets")
		}
		report.vorbis(comments)
		headers[1] = append(append([]byte(magic), vorbisComment()...), end...)
		out, pages = appendOgg(out, serial, 0, 2, headers[:1])
		out, pages = appendOgg(out, serial, pages, 0, headers[1:])
	}
	if !sound || partial {
		return nil, io.ErrUnexpectedEOF
	}
	return out, nil
}

// appendOgg writes header packets as pages and returns the next page number.
func appendOgg(out []byte, serial, number uint32, flags byte, packets [][]byte) ([]byte, uint32) {
	var lacing []byte
	for _, p := range packets {
		lacing = append(lacing, bytes.Repeat([]byte{255}, len(p)/255)...)
		lacing = append(lacing, byte(len(p)%255))
	}
	body := bytes.Join(packets, nil)
	le := binary.LittleEndian
	for len(lacing) > 0 {
		segments := lacing[:min(255, len(lacing))]
		lacing = lacing[len(segments):]
		n, position := 0, ^uint64(0) // no packet ends here
		for _, size := range segments {
			n += int(size)
			if size < 255 {
				position = 0
			}
		}
		at := len(out)
		out = append(out, 'O', 'g', 'g', 'S', 0, flags)
		out = le.AppendUint64(out, position)
		out = le.AppendUint32(out, serial)
		out = le.AppendUint32(out, number)
		out = append(out, 0, 0, 0, 0, byte(len(segments)))
		out = append(append(out, segments...), body[:n]...)
		le.PutUint32(out[at+22:], oggCRC(out[at:]))
		body = body[n:]
		number++
		flags = 0
		if segments[len(segments)-1] == 255 {
			flags = 1
		}
	}
	return out, number
}
