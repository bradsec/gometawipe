package gometawipe

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"unicode/utf8"
)

// Limits for untrusted CBOR.
const (
	maxCBORDepth = 32
	maxCBORItems = 1024
)

var errCBOR = errors.New("invalid or unsupported CBOR")

// opaque represents an unsupported simple value, invalid text or ambiguous map.
type opaque struct{}

// decodeCBOR discards tags and represents integer map keys in decimal.
func decodeCBOR(p []byte) (any, error) {
	if len(p) > 1<<20 {
		return nil, errCBOR
	}
	d := cborDecoder{p}
	v, err := d.value(0)
	if err == nil && len(d.rest) != 0 {
		err = errCBOR
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

type cborDecoder struct{ rest []byte }

func (d *cborDecoder) take(n uint64) ([]byte, error) {
	if n > uint64(len(d.rest)) {
		return nil, errCBOR
	}
	p := d.rest[:n]
	d.rest = d.rest[n:]
	return p, nil
}

// head reads the major type, additional information and argument of an item.
func (d *cborDecoder) head() (major, info byte, arg uint64, err error) {
	b, err := d.take(1)
	if err != nil {
		return 0, 0, 0, err
	}
	major, info = b[0]>>5, b[0]&31
	switch {
	case info < 24:
		return major, info, uint64(info), nil
	case info < 28:
		size := 1 << (info - 24)
		b, err = d.take(uint64(size))
		if err != nil {
			return 0, 0, 0, err
		}
		var buf [8]byte
		copy(buf[8-size:], b)
		return major, info, binary.BigEndian.Uint64(buf[:]), nil
	case info == 31 && major != 0 && major != 1 && major != 6:
		return major, info, 0, nil // indefinite length, or break for major type 7
	}
	return 0, 0, 0, errCBOR
}

// atBreak consumes the marker that ends an indefinite-length item.
func (d *cborDecoder) atBreak() bool {
	if len(d.rest) == 0 || d.rest[0] != 0xff {
		return false
	}
	d.rest = d.rest[1:]
	return true
}

func (d *cborDecoder) value(depth int) (any, error) {
	major, info, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	if major >= 4 && major <= 6 {
		if depth++; depth > maxCBORDepth {
			return nil, errCBOR
		}
	}
	indefinite := info == 31
	switch major {
	case 0:
		return arg, nil
	case 1:
		if arg > math.MaxInt64 {
			return -1 - float64(arg), nil
		}
		return -1 - int64(arg), nil
	case 2, 3:
		return d.text(major, arg, indefinite)
	case 4:
		var list []any
		for n := uint64(0); ; n++ {
			if indefinite && d.atBreak() || !indefinite && n == arg {
				return list, nil
			}
			if n == maxCBORItems {
				return nil, errCBOR
			}
			v, err := d.value(depth)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
	case 5:
		return d.fields(depth, arg, indefinite)
	case 6:
		return d.value(depth)
	}
	switch {
	case indefinite, info == 24 && arg < 32:
		return nil, errCBOR
	case info == 20 || info == 21:
		return info == 21, nil
	case info == 25:
		exp := int(arg>>10) & 31
		frac := arg & 1023
		var f float64
		switch exp {
		case 0:
			f = math.Ldexp(float64(frac), -24)
		case 31:
			if frac != 0 {
				return math.NaN(), nil
			}
			f = math.Inf(1)
		default:
			f = math.Ldexp(float64(1024+frac), exp-25)
		}
		if arg&0x8000 != 0 {
			f = -f
		}
		return f, nil
	case info == 26:
		return float64(math.Float32frombits(uint32(arg))), nil
	case info == 27:
		return math.Float64frombits(arg), nil
	case info == 22, info == 23: // null and undefined
		return nil, nil
	}
	return opaque{}, nil
}

func (d *cborDecoder) text(major byte, size uint64, indefinite bool) (any, error) {
	var text []byte
	valid := true
	for {
		if indefinite {
			if d.atBreak() {
				break
			}
			kind, info, n, err := d.head()
			if err != nil {
				return nil, err
			}
			if kind != major || info == 31 {
				return nil, errCBOR
			}
			size = n
		}
		p, err := d.take(size)
		if err != nil {
			return nil, err
		}
		if major == 2 && !indefinite {
			return p, nil
		}
		valid = valid && (major == 2 || utf8.Valid(p))
		if valid {
			text = append(text, p...)
		}
		if !indefinite {
			break
		}
	}
	if major == 2 {
		return text, nil
	}
	if !valid {
		return opaque{}, nil
	}
	return string(text), nil
}

func (d *cborDecoder) fields(depth int, size uint64, indefinite bool) (any, error) {
	fields := map[string]any{}
	usable := true
	for n := uint64(0); ; n++ {
		if indefinite && d.atBreak() || !indefinite && n == size {
			break
		}
		if n == maxCBORItems {
			return nil, errCBOR
		}
		var major byte
		if len(d.rest) != 0 {
			major = d.rest[0] >> 5
		}
		key, err := d.value(depth)
		if err != nil {
			return nil, err
		}
		v, err := d.value(depth)
		if err != nil {
			return nil, err
		}

		// Duplicate keys make a map ambiguous, so none of it is used.
		name, isText := key.(string)
		if major < 2 {
			switch k := key.(type) {
			case uint64:
				name = strconv.FormatUint(k, 10)
			case int64:
				name = strconv.FormatInt(k, 10)
			default:
				usable = false
			}
		} else if !isText || major != 3 {
			usable = false
		}
		if _, found := fields[name]; found {
			usable = false
		}
		fields[name] = v
	}
	if !usable {
		return opaque{}, nil
	}
	return fields, nil
}
