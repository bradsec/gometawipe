package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/bradsec/gometawipe"
)

const trimmedNote = "Anyone can recover them. Export the file again in an editor to remove them."

func noteTrimmed(w io.Writer, n int) {
	if n == 0 {
		return
	}
	noun := "file"
	if n != 1 {
		noun = "files"
	}
	fmt.Fprintf(w, "Note: %d %s with trimmed parts still inside. %s\n", n, noun, trimmedNote)
}

type source struct {
	data   []byte
	video  io.ReaderAt // also used for WAV, AIFF and FLAC, which are streamed in the same way
	audio  bool
	size   int64
	report gometawipe.Report
}

func (s *source) close() {
	if f, ok := s.video.(*os.File); ok {
		_ = f.Close()
		s.video = nil
	}
}

func openSource(path string) (source, error) {
	var s source
	if path == "-" {
		data, err := readInput(os.Stdin)
		if err != nil {
			return s, err
		}
		s.data, s.video, s.size = data, bytes.NewReader(data), int64(len(data))
	} else {
		f, err := os.Open(path)
		if err != nil {
			return s, err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return s, err
		}
		s.video, s.size = f, info.Size()
	}
	report, err := gometawipe.DetectVideo(s.video, s.size)
	if err == nil {
		s.report = report
		return s, nil
	}
	if errors.Is(err, gometawipe.ErrUnsupportedFormat) {
		if report, err = gometawipe.DetectAudio(s.video, s.size); err == nil {
			s.report, s.audio = report, true
			return s, nil
		}
	}
	defer s.close()
	if !errors.Is(err, gometawipe.ErrUnsupportedFormat) {
		return source{}, err
	}
	if f, ok := s.video.(*os.File); ok {
		s.data, err = readInput(f)
		if err != nil {
			return source{}, err
		}
	}
	return source{data: s.data}, nil
}

func inspectFile(path string) (gometawipe.Report, error) {
	s, err := openSource(path)
	if err != nil {
		return gometawipe.Report{}, err
	}
	if s.video != nil {
		defer s.close()
		return s.report, nil
	}
	return gometawipe.Detect(s.data)
}

// Count only bytes cleared by cleaning. Box type replacements are structural.
type wipeCounter struct {
	dst   io.Writer
	src   io.Reader
	buf   []byte
	wiped int64
}

func (w *wipeCounter) Write(p []byte) (int, error) {
	if cap(w.buf) < len(p) {
		w.buf = make([]byte, len(p))
	}
	before := w.buf[:len(p)]
	if _, err := io.ReadFull(w.src, before); err != nil {
		return 0, err
	}
	if !bytes.Equal(p, before) {
		for i, c := range p {
			// Labels inside a video stream are filled with 0xff, comments of Vorbis
			// sound with spaces, and everything else with 0.
			if (c == 0 || c == 0xff || c == ' ') && before[i] != c && before[i] != 0 {
				w.wiped++
			}
		}
	}
	return w.dst.Write(p)
}

func (s *source) verify() error {
	if s.audio {
		return gometawipe.VerifyAudio(s.video, s.size)
	}
	return gometawipe.VerifyVideo(s.video, s.size)
}

func (s *source) stream(dst *os.File, r *outcome) (err error) {
	pipe := dst == os.Stdout
	if pipe {
		// Do not publish an unverified stream.
		dst, err = os.CreateTemp("", ".gometawipe-*")
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, dst.Close(), os.Remove(dst.Name())) }()
	}
	counter := wipeCounter{dst: dst, src: io.NewSectionReader(s.video, 0, s.size)}
	var writer io.Writer = &counter
	if pipe {
		writer = dst
	}
	filter := gometawipe.StreamVideo
	if s.audio {
		filter, writer = gometawipe.StreamAudio, dst
	}
	if err := filter(writer, s.video, s.size); err != nil {
		return err
	}
	info, err := dst.Stat()
	if err != nil {
		return err
	}
	s.close()
	result := source{video: dst, audio: s.audio, size: info.Size()}
	if err := result.verify(); err != nil {
		return fmt.Errorf("output verification: %w", err)
	}
	r.removed = counter.wiped
	if s.audio {
		r.removed = max(0, s.size-result.size)
	}
	if pipe {
		_, err = io.CopyN(os.Stdout, io.NewSectionReader(dst, 0, result.size), result.size)
		return err
	}
	return nil
}
