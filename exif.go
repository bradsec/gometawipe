package gometawipe

import (
	"encoding/binary"
	"strconv"
	"strings"
)

var exifNames = map[uint16]string{
	0x010e: "Description", 0x010f: "Make", 0x0110: "Model", 0x0131: "Software", 0x0132: "DateTime", 0x013b: "Artist", 0x013c: "HostComputer", 0x8298: "Copyright", 0x9003: "DateTimeOriginal", 0x9004: "DateTimeDigitized", 0xa430: "CameraOwnerName", 0xa431: "BodySerialNumber", 0xa434: "LensModel", 0xa435: "LensSerialNumber",
}

// orientation returns the EXIF orientation from 1 to 8, or 0 if absent or invalid.
func orientation(data []byte) int {
	var r Report
	r.exif(data)
	return r.Orientation
}

// orientationEXIF builds a TIFF block with a single orientation entry.
func orientationEXIF(o int) []byte {
	return []byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string(rune(o)) + "\x00\x00\x00\x00\x00\x00")
}

// Follow only one Exif subdirectory, never arbitrary chains of offsets.
func (r *Report) exif(data []byte) {
	r.EXIF = true
	if len(data) < 8 {
		return
	}
	var order binary.ByteOrder
	switch string(data[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return
	}
	directory := func(offset uint32) []byte {
		if offset < 8 || uint64(offset) > uint64(len(data)-2) {
			return nil
		}
		p := data[offset:]
		size := 12 * int(order.Uint16(p))
		if size > len(p)-2 {
			return nil
		}
		return p[2 : 2+size]
	}
	var sub, gps uint32
	for i := range 2 {
		offset := order.Uint32(data[4:])
		if i == 1 {
			offset = sub
		}
		for p := directory(offset); len(p) > 0; p = p[12:] {
			tag := order.Uint16(p)
			if name := exifNames[tag]; name != "" && order.Uint16(p[2:]) == 2 && len(r.Details) < maxDetails {
				n := order.Uint32(p[4:])
				value := p[8:12]
				if n > 4 {
					pos := order.Uint32(value)
					if pos < 8 || uint64(pos)+uint64(n) > uint64(len(data)) {
						continue
					}
					value = data[pos:]
				}
				if n > 1 && value[n-1] == 0 {
					r.detail("EXIF "+name, preview(value[:n-1]))
				}
			}
			if i == 1 {
				continue
			}
			if order.Uint32(p[4:]) != 1 {
				continue
			}
			switch tag {
			case 0x8769:
				if order.Uint16(p[2:]) == 4 {
					sub = order.Uint32(p[8:])
				}
			case 0x0112:
				if v := order.Uint16(p[8:]); order.Uint16(p[2:]) == 3 && v >= 1 && v <= 8 && r.Orientation == 0 {
					r.Orientation = int(v)
				}
			case 0x8825:
				if order.Uint16(p[2:]) == 4 && len(directory(order.Uint32(p[8:]))) > 0 {
					r.GPS = true
					gps = order.Uint32(p[8:])
				}
			}
		}
	}
	if gps != 0 && r.Location == nil {
		r.Location = gpsLocation(data, directory(gps), order)
	}
}

// Location holds unverified coordinates in decimal degrees and optional
// altitude in metres. Report omits it from JSON to protect privacy.
type Location struct {
	Latitude, Longitude float64
	Altitude            *float64
}

func gpsLocation(data, dir []byte, order binary.ByteOrder) *Location {
	var entries [7][]byte
	for ; len(dir) > 0; dir = dir[12:] {
		tag := order.Uint16(dir)
		if tag >= 1 && tag <= 6 {
			if entries[tag] != nil {
				return nil
			}
			entries[tag] = dir[:12]
		}
	}
	rationals := func(e []byte, count int) []float64 {
		if e == nil || order.Uint16(e[2:]) != 5 || order.Uint32(e[4:]) != uint32(count) {
			return nil
		}
		pos := order.Uint32(e[8:])
		if pos < 8 || uint64(pos)+8*uint64(count) > uint64(len(data)) {
			return nil
		}
		v := make([]float64, count)
		for i := range v {
			p := data[pos:][8*i:]
			den := order.Uint32(p[4:])
			if den == 0 {
				return nil
			}
			v[i] = float64(order.Uint32(p)) / float64(den)
		}
		return v
	}
	degrees := func(tag int, limit float64, refs string) (float64, bool) {
		ref, v := entries[tag-1], rationals(entries[tag], 3)
		if ref == nil || order.Uint16(ref[2:]) != 2 || order.Uint32(ref[4:]) != 2 || ref[9] != 0 || v == nil || v[1] >= 60 || v[2] >= 60 {
			return 0, false
		}
		deg := v[0] + v[1]/60 + v[2]/3600
		if ref[8] == refs[1] {
			return -deg, deg <= limit
		}
		return deg, deg <= limit && ref[8] == refs[0]
	}
	lat, ok := degrees(2, 90, "NS")
	lon, ok2 := degrees(4, 180, "EW")
	if !ok || !ok2 {
		return nil
	}
	l := &Location{Latitude: lat, Longitude: lon}
	// Cameras often write an unusable altitude, which must not hide the coordinates.
	if v := rationals(entries[6], 1); v != nil {
		if ref := entries[5]; ref != nil && order.Uint16(ref[2:]) == 1 && ref[8] == 1 {
			v[0] = -v[0]
		}
		l.Altitude = &v[0]
	}
	return l
}

// xmpDegrees reads the XMP forms "33,51.408S" and "33,51,24S".
func xmpDegrees(s string, limit float64, refs string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	side := strings.IndexByte(refs, s[len(s)-1])
	parts := strings.SplitN(s[:len(s)-1], ",", 4)
	if side < 0 || len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	deg, unit := 0.0, 1.0
	for i, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || !(v >= 0) || i > 0 && v >= 60 {
			return 0, false
		}
		deg += v / unit
		unit *= 60
	}
	if side == 1 {
		return -deg, deg <= limit
	}
	return deg, deg <= limit
}
