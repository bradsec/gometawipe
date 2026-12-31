package gometawipe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
)

// planFLAC returns the parts of the cleaned file and its length.
func planFLAC(src io.ReaderAt, size int64, report *Report) ([]audioPart, int64, error) {
	fail := func(err error) ([]audioPart, int64, error) { return nil, 0, err }
	var pos int64
	var tags []int64 // where each leading ID3 tag ends
	for {
		h, err := readRange(src, pos, min(10, size-pos))
		if err != nil {
			return fail(err)
		}
		n := int64(id3Size(h))
		if n == 0 {
			if !bytes.HasPrefix(h, []byte("fLaC")) {
				return fail(ErrUnsupportedFormat)
			}
			break
		}
		if n > size-pos {
			return fail(ErrUnsupportedFormat)
		}
		if len(tags) == 1000 {
			return fail(errJunk)
		}
		pos += n
		tags = append(tags, pos)
	}
	if report != nil {
		report.Format = "flac"
		var start int64
		for _, end := range tags {
			if end-start > maxMovie {
				report.audioData("application data", nil)
			} else {
				tag, err := readRange(src, start, end-start)
				if err != nil {
					return fail(err)
				}
				report.id3(tag)
			}
			start = end
		}
	}
	head, pos, err := flacBlocks(src, pos+4, size, report)
	if err != nil {
		return fail(err)
	}
	end, err := flacEnd(src, pos, size, report)
	if err != nil {
		return fail(err)
	}
	if err := flacFrames(src, pos, end); err != nil {
		return fail(err)
	}
	return []audioPart{{head, pos, end}}, int64(len(head)) + end - pos, nil
}

// flacBlocks returns the metadata to keep, and where the sound starts.
func flacBlocks(src io.ReaderAt, pos, size int64, report *Report) ([]byte, int64, error) {
	invalid := errors.New("invalid FLAC metadata")
	out := []byte("fLaC")
	last, blocks := 0, 0
	for final := false; !final; blocks++ {
		if size-pos < 4 {
			return nil, 0, io.ErrUnexpectedEOF
		}
		if blocks > 250000 || len(out) > maxMovie {
			return nil, 0, errors.New("too much FLAC metadata")
		}
		h, err := readRange(src, pos, 4)
		if err != nil {
			return nil, 0, err
		}
		kind := h[0] & 0x7f
		final = h[0]&0x80 != 0
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		pos += 4
		if n > size-pos {
			return nil, 0, io.ErrUnexpectedEOF
		}
		if (blocks == 0) != (kind == 0) || kind == 0 && n != 34 || kind == 127 || kind == 3 && n%18 != 0 {
			return nil, 0, invalid
		}
		var block []byte
		if kind != 1 && kind != 5 && kind != 6 {
			if block, err = readRange(src, pos, n); err != nil {
				return nil, 0, err
			}
		}
		pos += n
		switch kind {
		case 0, 3:
		case 1:
			continue
		case 4:
			report.vorbis(block)
			mask := flacMask(block)
			if mask == nil {
				continue
			}
			block = vorbisComment("WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x" + string(bytes.ToUpper(mask)))
		case 5:
			report.audioDetail("cue sheet", "present")
			continue
		case 6:
			report.audioDetail("artwork", "present")
			continue
		default:
			report.audioData("application data", block)
			continue
		}
		last = len(out)
		out = append(out, kind, byte(len(block)>>16), byte(len(block)>>8), byte(len(block)))
		out = append(out, block...)
	}
	out[last] |= 0x80
	return out, pos, nil
}

// The channel mask comment says which speakers an unusual file uses.
var channelMask = regexp.MustCompile(`(?i)^WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x0*([0-9a-f]{1,8})$`)

func flacMask(p []byte) []byte {
	_, p, ok := vorbisField(p)
	for p = p[min(4, len(p)):]; ok; {
		var comment []byte
		if comment, p, ok = vorbisField(p); ok {
			if mask := channelMask.FindSubmatch(comment); mask != nil {
				return mask[1]
			}
		}
	}
	return nil
}

func vorbisComment(comments ...string) []byte {
	le := binary.LittleEndian
	p := le.AppendUint32(make([]byte, 4), uint32(len(comments))) // no vendor name
	for _, c := range comments {
		p = append(le.AppendUint32(p, uint32(len(c))), c...)
	}
	return p
}

// flacEnd returns where the tags that end the file start. It reads only as much
// of the end as those tags need.
func flacEnd(src io.ReaderAt, pos, size int64, report *Report) (int64, error) {
	for window := int64(1 << 20); ; window *= 8 {
		n := min(window, maxMovie, size-pos)
		tail, err := readRange(src, size-n, n)
		if err != nil {
			return 0, err
		}
		rest := trimTags(tail, nil)
		// A tag can start before the window, or fill it.
		if n < size-pos && (len(rest) < 8<<10 || endsInTag(rest)) {
			if n == maxMovie {
				return 0, errJunk
			}
			continue
		}
		if report != nil {
			trimTags(tail, report)
		}
		return size - n + int64(len(rest)), nil
	}
}

func endsInTag(p []byte) bool {
	n := len(p)
	return string(p[n-32:n-24]) == "APETAGEX" || string(p[n-9:]) == "LYRICS200" || string(p[n-9:]) == "LYRICSEND" || string(p[n-10:n-7]) == "3DI"
}

// flacTable advances a CRC-16 by one to eight bytes at a time.
var flacTable = func() (table [8][256]uint16) {
	for i := range table[0] {
		crc := uint16(i) << 8
		for range 8 {
			crc = crc<<1 ^ (crc>>15)*0x8005
		}
		table[0][i] = crc
	}
	for k := 1; k < 8; k++ {
		for i, crc := range table[k-1] {
			table[k][i] = crc<<8 ^ table[0][crc>>8]
		}
	}
	return
}()

// flacFrames checks the sound. Each frame ends with its CRC-16, so the value
// over all of them is zero. Zeros at the end can belong to the last checksum,
// so padding there stays.
func flacFrames(src io.ReaderAt, pos, end int64) error {
	if end-pos < 2 {
		return io.ErrUnexpectedEOF
	}
	buf := make([]byte, 256<<10)
	var crc uint16
	for first := true; pos < end; first = false {
		p := buf[:min(int64(len(buf)), end-pos)]
		if _, err := io.ReadFull(io.NewSectionReader(src, pos, int64(len(p))), p); err != nil {
			return err
		}
		if first && (p[0] != 0xff || p[1]&0xfe != 0xf8) {
			return errors.New("invalid FLAC frame")
		}
		pos += int64(len(p))
		t := &flacTable
		for ; len(p) >= 8; p = p[8:] {
			crc = t[7][p[0]^byte(crc>>8)] ^ t[6][p[1]^byte(crc)] ^ t[5][p[2]] ^ t[4][p[3]] ^ t[3][p[4]] ^ t[2][p[5]] ^ t[1][p[6]] ^ t[0][p[7]]
		}
		for _, b := range p {
			crc = crc<<8 ^ t[0][byte(crc>>8)^b]
		}
	}
	if crc != 0 {
		return errors.New("the FLAC sound is incomplete, damaged or followed by unrecognised data")
	}
	return nil
}
