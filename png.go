package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image/png"
	"io"
)

// StreamPNG filters one static PNG with bounded memory. Discard partial
// output on error. Parsing stops at IEND, leaving any trailer unread.
func StreamPNG(dst io.Writer, src io.Reader) error { return filterPNG(dst, src, nil) }

func filterPNG(dst io.Writer, src io.Reader, r *Report) error {
	var hdr [8]byte
	if _, err := io.ReadFull(src, hdr[:]); err != nil {
		return err
	}
	if string(hdr[:]) != pngHeader {
		return errors.New("expected PNG")
	}
	// Buffer only the structural prefix needed for palette and header validation.
	var prefix, meta bytes.Buffer
	var sum [4]byte
	prefix.Write(hdr[:])
	var ihdr, plte, trns, started, ended, animated, controlled bool
	var iccp, cicp string
	var scratch [32768]byte
	crc := crc32.NewIEEE()
	for {
		if _, err := io.ReadFull(src, hdr[:]); err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint32(hdr[:]))
		kind := string(hdr[4:])
		if n > 0x7fffffff || !ihdr && kind != "IHDR" {
			return errors.New("invalid PNG header")
		}
		if started && kind != "IDAT" {
			ended = true
		}
		var target io.Writer
		switch kind {
		case "IHDR":
			if ihdr || n != 13 {
				return errors.New("invalid IHDR")
			}
			ihdr = true
			target = &prefix
		case "PLTE":
			if started || plte || trns || n == 0 || n > 768 || n%3 != 0 {
				return errors.New("invalid palette")
			}
			plte = true
			target = &prefix
		case "tRNS":
			if started || trns || n > 256 {
				return errors.New("invalid transparency")
			}
			trns = true
			target = &prefix
		case "IDAT":
			if ended {
				return errors.New("non-contiguous IDAT")
			}
			if !started {
				if _, err := png.DecodeConfig(io.MultiReader(bytes.NewReader(prefix.Bytes()), bytes.NewReader(hdr[:]))); err != nil {
					return err
				}
				name := cmp.Or(cicp, iccp) // cICP takes precedence in the PNG specification
				r.profile(name)
				const ihdrEnd, colorFlag = 33, 2
				if icc := genericICC(name); icc != nil && prefix.Bytes()[25]&colorFlag != 0 {
					if _, err := dst.Write(prefix.Next(ihdrEnd)); err != nil {
						return err
					}
					if _, err := dst.Write(pngChunk("iCCP", pngProfile(icc))); err != nil {
						return err
					}
				}
				if _, err := prefix.WriteTo(dst); err != nil {
					return err
				}
				started = true
			}
			target = dst
		case "IEND":
			if !started || n != 0 {
				return errors.New("invalid PNG end")
			}
			target = dst
		case "acTL", "fcTL", "fdAT":
			// Viewers ignore animation data without a header before the picture.
			if kind == "acTL" && (n != 8 || started || animated) || kind == "fcTL" && (n != 26 || !started && controlled) || kind == "fdAT" && (n < 4 || !started) {
				return errors.New("invalid PNG animation")
			}
			animated = animated || kind == "acTL"
			controlled = controlled || kind == "fcTL"
			if !animated {
				break
			}
			target = &prefix
			if started {
				target = dst
			}
		case "iCCP":
			if !started && iccp == "" {
				iccp = profileOther
				if n <= 1<<20 {
					meta.Reset()
					target = &meta
				}
			}
		case "cICP":
			if !started && cicp == "" {
				cicp = profileOther
				if n == 4 {
					meta.Reset()
					target = &meta
				}
			}
		case "caBX", "eXIf", "iTXt", "tEXt", "zTXt":
			if r != nil {
				if n > 16<<20 {
					return errors.New("PNG metadata chunk exceeds inspection limit")
				}
				meta.Reset()
				target = &meta
			}
		default:
			if hdr[4]&32 == 0 {
				return errors.New("unknown critical PNG chunk")
			}
		}
		crc.Reset()
		crc.Write(hdr[4:])
		keep := target != nil && target != &meta
		if keep {
			if _, err := target.Write(hdr[:]); err != nil {
				return err
			}
		}
		for left := n; left > 0; {
			block := scratch[:min(left, int64(len(scratch)))]
			if _, err := io.ReadFull(src, block); err != nil {
				return err
			}
			crc.Write(block)
			if target != nil {
				if _, err := target.Write(block); err != nil {
					return err
				}
			}
			left -= int64(len(block))
		}
		if _, err := io.ReadFull(src, sum[:]); err != nil {
			return err
		}
		if crc.Sum32() != binary.BigEndian.Uint32(sum[:]) {
			return errors.New("invalid PNG checksum")
		}
		if keep {
			if _, err := target.Write(sum[:]); err != nil {
				return err
			}
		} else if target == &meta {
			switch kind {
			case "iCCP":
				_, data, _ := bytes.Cut(meta.Bytes(), []byte{0})
				iccp = identifyICC(inflate(data))
			case "cICP":
				cicp = identifyCICP(meta.Bytes())
			default:
				r.observe(kind, meta.Bytes())
			}
		}
		if kind == "IEND" {
			return nil
		}
	}
}

func pngChunk(kind string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	out = append(append(out, kind...), data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

// inflate reads a compression method byte and up to 1 MiB of zlib data.
func inflate(data []byte) []byte { return pngText("zTXt", data) }
