package gometawipe

import (
	"bytes"
	"io"
)

// audioPart is a run of the cleaned file: new bytes, then a range of the source.
type audioPart struct {
	head       []byte
	start, end int64
}

// DetectAudio inspects a WAV, AIFF or FLAC without loading its sound.
// It returns ErrUnsupportedFormat for any other format.
func DetectAudio(src io.ReaderAt, size int64) (Report, error) {
	r := Report{PixelVerdict: "unknown"}
	if _, _, err := planAudio(src, size, &r); err != nil {
		return Report{}, err
	}
	return r, nil
}

// VerifyAudio checks whether another cleaning pass would change the WAV, AIFF or FLAC.
func VerifyAudio(src io.ReaderAt, size int64) error {
	parts, total, err := planAudio(src, size, nil)
	if err != nil {
		return err
	}
	if total != size {
		return errMetadata
	}
	var pos int64
	for _, p := range parts {
		have, err := readRange(src, pos, int64(len(p.head)))
		if err != nil {
			return err
		}
		pos += int64(len(p.head))
		if !bytes.Equal(have, p.head) || p.end > p.start && p.start != pos {
			return errMetadata
		}
		pos += p.end - p.start
		if p.end > p.start {
			if _, err := readRange(src, pos-1, 1); err != nil { // the sound is really there
				return err
			}
		}
	}
	return nil
}

// StreamAudio writes a cleaned WAV, AIFF or FLAC to dst. It checks the file before writing.
// The sound arrives through io.Copy from an *io.SectionReader of src, so a dst
// with a ReadFrom method can refer to the source instead of copying it.
// src must stay unchanged throughout.
func StreamAudio(dst io.Writer, src io.ReaderAt, size int64) error {
	parts, _, err := planAudio(src, size, nil)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if _, err := dst.Write(p.head); err != nil {
			return err
		}
		if n := p.end - p.start; n > 0 {
			copied, err := io.Copy(dst, io.NewSectionReader(src, p.start, n))
			if err != nil {
				return err
			}
			if copied != n {
				return io.ErrUnexpectedEOF
			}
		}
	}
	return nil
}

// cleanAudio serves callers that already hold a WAV, AIFF or FLAC in memory.
func cleanAudio(data []byte, report *Report) ([]byte, error) {
	src := bytes.NewReader(data)
	parts, total, err := planAudio(src, src.Size(), report)
	if err != nil || report != nil {
		return nil, err
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(append(out, p.head...), data[p.start:p.end]...)
	}
	return out, nil
}

func planAudio(src io.ReaderAt, size int64, report *Report) ([]audioPart, int64, error) {
	if size < 12 {
		return nil, 0, ErrUnsupportedFormat
	}
	first, err := readRange(src, 0, 12)
	if err != nil {
		return nil, 0, err
	}
	if string(first[:4]) == "RIFF" && string(first[8:]) == "WAVE" {
		if report != nil {
			report.Format = "wav"
		}
		return planWAV(src, size, report)
	}
	if string(first[:4]) == "FORM" && (string(first[8:]) == "AIFF" || string(first[8:]) == "AIFC") {
		if report != nil {
			report.Format = "aiff"
		}
		return planAIFF(src, size, report)
	}
	return planFLAC(src, size, report)
}

func readRange(src io.ReaderAt, pos, n int64) ([]byte, error) {
	p := make([]byte, n)
	_, err := io.ReadFull(io.NewSectionReader(src, pos, n), p)
	return p, err
}
