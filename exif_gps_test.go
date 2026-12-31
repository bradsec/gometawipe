package gometawipe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestGPSLocation(t *testing.T) {
	p := make([]byte, 160)
	copy(p, "II*\x00\x08\x00\x00\x00\x01\x00\x25\x88\x04\x00\x01\x00\x00\x00\x1a")
	p[26] = 6
	put := binary.LittleEndian.PutUint32
	for i, v := range []byte{'N', 104, 'E', 128, 0, 152} {
		e := p[28+i*12:]
		e[0], e[2], e[4], e[8] = byte(i+1), []byte{2, 5, 2, 5, 1, 5}[i], []byte{2, 3, 2, 3, 1, 1}[i], v
	}
	for i, v := range []uint32{12, 30, 0, 155, 15, 0, 7} {
		put(p[104+i*8:], v)
		put(p[108+i*8:], 1)
	}
	for _, sign := range []float64{1, -1} {
		if sign < 0 {
			p[36], p[60], p[84] = 'S', 'W', 1
		}
		var r Report
		r.exif(p)
		l := r.Location
		if !r.GPS || l == nil || l.Latitude != sign*12.5 || l.Longitude != sign*155.25 || l.Altitude == nil || *l.Altitude != sign*7 {
			t.Fatal(l)
		}
		b, err := json.Marshal(r)
		if err != nil || bytes.Contains(b, []byte("12.5")) || bytes.Contains(b, []byte("155.25")) {
			t.Fatal(string(b), err)
		}
	}
	for off, v := range map[int]byte{36: 'X', 104: 90, 128: 181, 112: 60, 108: 0, 48: 255} {
		q := bytes.Clone(p)
		q[off] = v
		var r Report
		r.exif(q)
		if !r.GPS || r.Location != nil {
			t.Fatal(off, r.Location)
		}
	}
}

func TestGPSUnusableAltitude(t *testing.T) {
	p := make([]byte, 160)
	copy(p, "II*\x00\x08\x00\x00\x00\x01\x00\x25\x88\x04\x00\x01\x00\x00\x00\x1a")
	p[26] = 5
	for i, e := range []string{"\x01\x00\x02\x00\x02\x00\x00\x00S\x00\x00\x00", "\x02\x00\x05\x00\x03\x00\x00\x00\x68\x00\x00\x00", "\x03\x00\x02\x00\x02\x00\x00\x00E\x00\x00\x00", "\x04\x00\x05\x00\x03\x00\x00\x00\x68\x00\x00\x00", "\x06\x00\x05\x00\x01\x00\x00\x00\x98\x00\x00\x00"} {
		copy(p[28+12*i:], e)
	}
	for i := range 3 { // 10 degrees, 0 minutes, 0 seconds. The altitude at 152 is 0/0.
		p[104+8*i], p[108+8*i] = []byte{10, 0, 0}[i], 1
	}
	var r Report
	r.exif(p)
	if l := r.Location; l == nil || l.Latitude != -10 || l.Longitude != 10 || l.Altitude != nil {
		t.Fatal(l)
	}
}

func TestXMPLocation(t *testing.T) {
	const open = `<x:xmpmeta xmlns:x="adobe:ns:meta/" xmlns:e="http://ns.adobe.com/exif/1.0/"><Description `
	for body, want := range map[string]*Location{
		`e:GPSLatitude="33,51.408S" e:GPSLongitude="151,12.918E"/>`:                                                       {Latitude: -(33 + 51.408/60), Longitude: 151 + 12.918/60},
		`><e:GPSLatitude>10,30,0N</e:GPSLatitude> <e:GPSLongitude>20,0W</e:GPSLongitude></Description>`:                   {Latitude: 10.5, Longitude: -20},
		`e:GPSLatitude="91,0N" e:GPSLongitude="20,0W"/>`:                                                                  nil,
		`e:GPSLatitude="NaN,0N" e:GPSLongitude="20,0W"/>`:                                                                 nil,
		`e:GPSLatitude="N" e:GPSLongitude=""/>`:                                                                           nil,
		`e:GPSLatitude="10,0N"/>`:                                                                                         nil,
		`e:GPSLatitude="10,0N"/><Description e:GPSLongitude="20,0E"/>`:                                                    nil,
		`><Description e:GPSLatitude="10,0N"/><e:GPSLongitude>20,0E</e:GPSLongitude></Description>`:                       nil,
		`e:GPSLatitude="10,30N"><Description e:GPSLatitude="5,0N"/><e:GPSLongitude>20,15W</e:GPSLongitude></Description>`: {10.5, -20.25, nil},
	} {
		var r Report
		for range maxDetails {
			r.detail("filler", "x")
		}
		r.xmp([]byte(open + body + `</x:xmpmeta>`))
		if !r.GPS || (r.Location == nil) != (want == nil) || want != nil && *r.Location != *want {
			t.Errorf("%s: %v, %v", body, r.GPS, r.Location)
		}
	}
}

func TestXMPLocationNamespace(t *testing.T) {
	var r Report
	r.xmp([]byte(`<Description GPSLatitude="10,0N" GPSLongitude="20,0E"/>`))
	if r.GPS || r.Location != nil {
		t.Fatal(r.Location)
	}
}

func TestSVGInheritedNamespace(t *testing.T) {
	r, err := Detect([]byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:exif="http://ns.adobe.com/exif/1.0/"><metadata><Description exif:GPSLatitude="10,30N" exif:GPSLongitude="20,15E"/></metadata></svg>`))
	if err != nil || r.Location == nil || r.Location.Latitude != 10.5 || r.Location.Longitude != 20.25 {
		t.Fatal(r.Location, err)
	}
}
