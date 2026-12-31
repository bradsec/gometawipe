package gometawipe

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

func box(kind string, p []byte) []byte {
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(p)+8)), kind...), p...)
}
func super(id, label string, p []byte) []byte {
	desc := box("jumd", []byte(id+"\x00\x11\x00\x10\x80\x00\x00\xaa\x00\x38\x9b\x71\x03"+label+"\x00"))
	return box("jumb", append(desc, p...))
}
func actionStore(p []byte) []byte {
	a := super("cbor", "c2pa.actions.v2", box("cbor", p))
	return super("c2pa", "c2pa", super("c2ma", "urn:test", super("c2as", "c2pa.assertions", a)))
}
func TestManifest(t *testing.T) {
	p := []byte("\xa1gactions\x81\xa3factionlc2pa.createdkdescriptiongSynthIDmsoftwareAgent\xa1dnameetest1")
	store := actionStore(p)
	src := fixture(t, "jpeg")
	fragment := func(seq byte, body []byte) []byte {
		header := append([]byte{'J', 'P', 0, 1, 0, 0, 0, seq}, store[:8]...)
		return jpegSegment(235, append(header, body...))
	}
	split := bytes.Index(store, []byte("SynthID")) + 3
	r, err := Detect(bytes.Join([][]byte{src[:2], fragment(2, store[split:]), fragment(1, store[8:split]), src[2:]}, nil))
	if err != nil || !r.Manifest || !r.C2PA || !r.SynthID || len(r.Actions) != 1 || r.Actions[0].Action != "c2pa.created" || r.Actions[0].SoftwareAgent != "test1" {
		t.Fatal(r, err)
	}
	for _, bad := range [][]byte{p, store[:len(store)-1], actionStore(p[:len(p)-1])} {
		var invalid Report
		invalid.observe("caBX", bad)
		if !invalid.C2PA || len(invalid.Actions) != 0 {
			t.Fatal(invalid)
		}
	}
}

func TestCredentials(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Signer", Organization: []string{"Org"}}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	blob := func(b []byte) string {
		return string(binary.BigEndian.AppendUint16([]byte{0x59}, uint16(len(b)))) + string(b)
	}
	encode := func(v any) []byte {
		b, err := asn1.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	info := encode(struct {
		Version int
		Policy  asn1.ObjectIdentifier
		Imprint struct{}
		Serial  int
		Time    time.Time `asn1:"generalized"`
	}{1, asn1.ObjectIdentifier{1, 2}, struct{}{}, 1, time.Unix(0, 0).UTC()})
	type content struct {
		OID  asn1.ObjectIdentifier
		Data asn1.RawValue
	}
	explicit := func(b []byte) asn1.RawValue { return asn1.RawValue{Class: 2, Tag: 0, IsCompound: true, Bytes: b} }
	signed := encode(struct {
		Version    int
		Algorithms []int `asn1:"set"`
		Content    content
	}{3, nil, content{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}, explicit(encode(info))}})
	token := encode(content{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}, explicit(signed)})
	var store []byte
	for _, tc := range []struct {
		suffix, gen, protected, extra, stamp string
		cert, time                           []byte
	}{
		{"", "oclaim_generatorav", "\xa2\x01\x38\x24\x18\x21", "\xa1", "fsigTst", der, token},
		{".v2", "tclaim_generator_info\x81\xa2dnameaAgversiona1", "\xa1\x01\x38\x24", "\xa2gx5chain\x81", "fsigTst", der, nil},
		{".v2", "tclaim_generator_info\xa1dnameaB", "\xa1\x01\x38\x24", "\xa2\x18\x21", "gsigTst2", nil, token},
	} {
		claim := super("c2cl", "c2pa.claim"+tc.suffix, box("cbor", []byte("\xa4hdc:titleaTidc:formataFjinstanceIDaI"+tc.gen)))
		header := tc.protected
		extra := tc.extra
		if extra == "\xa1" {
			header += blob(tc.cert)
		} else {
			extra += blob(tc.cert)
		}
		sig := "\xd2\x84" + blob([]byte(header)) + extra + tc.stamp + "\xa1itstTokens\x81\xa1cval" + blob(tc.time) + "\xf6\x40"
		store = append(store, super("c2ma", "label", append(claim, super("c2cs", "c2pa.signature", box("cbor", []byte(sig)))...))...)
	}
	var r Report
	r.manifest(super("c2pa", "c2pa", store))
	if len(r.Manifests) != 3 {
		t.Fatal(r)
	}
	for i, m := range r.Manifests {
		if m.Active != (i == 2) || m.Title != "T" || m.Format != "F" || m.InstanceID != "I" || m.Generator != []string{"v", "A 1", "B"}[i] || m.Algorithm != "PS256" || m.SignedAt != []string{"1970-01-01T00:00:00Z", "", "1970-01-01T00:00:00Z"}[i] {
			t.Fatal(m)
		}
		if i == 2 {
			if m.Signer != "" || m.SignerOrg != "" || m.Issuer != "" {
				t.Fatal(m)
			}
		} else if m.Signer != "Signer" || m.SignerOrg != "Org" || m.Issuer != "Signer" {
			t.Fatal(m)
		}
	}
}

func TestAssertionLimits(t *testing.T) {
	a := super("cbor", "test", box("cbor", []byte("\x85\x42ab\x58\x41"+strings.Repeat("x", 65)+"\xf9\x7e\x00\xf9\x7c\x00\xf9\xfc\x00")))
	j := super("json", "json", box("json", []byte(`{"ok":true}`)))
	icon := super("\x40\xcb\x0c2", "icon", box("bidb", []byte("abc")))
	m := super("c2ma", "first", super("c2as", "c2pa.assertions", bytes.Join([][]byte{a, icon, bytes.Repeat(j, 257)}, nil)))
	var r Report
	r.manifest(super("c2pa", "c2pa", append(m, bytes.Repeat(super("c2ma", "last", nil), 65)...)))
	if len(r.Manifests) != 64 || r.Manifests[63].Active || len(r.Manifests[0].Assertions) != 256 {
		t.Fatal(len(r.Manifests))
	}
	b, err := json.Marshal(r)
	if err != nil || !bytes.Contains(b, []byte(`["6162","\u003c65 bytes\u003e","NaN","+Inf","-Inf"]`)) || !bytes.Contains(b, []byte(`"ok":true`)) || r.Manifests[0].Assertions[1].Data != "<3 bytes>" {
		t.Fatal(err, string(b[:min(300, len(b))]))
	}
	large := super("c2pa", "c2pa", super("c2ma", "big", super("c2as", "c2pa.assertions", super("json", "j", box("json", []byte(`"`+strings.Repeat("a", 900000)+`"`))))))
	r = Report{}
	for range 32 {
		r.manifest(large)
	}
	if len(r.Manifests) == 0 || len(r.Manifests) == 32 {
		t.Fatal(len(r.Manifests))
	}
}

func TestHostileManifestSize(t *testing.T) {
	nested := func(n int) []byte {
		s := strings.Repeat(`{"[":[`, n/2) + strings.Repeat("]}", n/2)
		a := super("json", "nested", box("json", []byte(s)))
		return super("c2pa", "c2pa", super("c2ma", "urn:test", super("c2as", "c2pa.assertions", a)))
	}
	for depth, want := range map[int]int{32: 1, 34: 0, 9000: 0} {
		var r Report
		r.manifest(nested(depth))
		if len(r.Manifests) != 1 || len(r.Manifests[0].Assertions) != want {
			t.Errorf("depth %d: %d manifests, want %d assertions", depth, len(r.Manifests), want)
		}
	}

	item := "\xa1factionax" // {"action": "x"}
	p := append([]byte("\xa1gactions\x99\x02\x58"), strings.Repeat(item, 600)...)
	var r Report
	for range 3 {
		r.manifest(actionStore(p))
	}
	if len(r.Actions) != maxActions {
		t.Fatal(len(r.Actions))
	}
}

func TestAssertedLocation(t *testing.T) {
	const exif = `{"@context":{"exif":"http://ns.adobe.com/exif/1.0/"},"exif:GPSLatitude":"10,30.0N","exif:GPSLongitude":"20,15.0W","place":[{"latitude":10.5}]}`
	a := super("json", "stds.exif", box("json", []byte(exif)))
	var r Report
	r.manifest(super("c2pa", "c2pa", super("c2ma", "urn:test", super("c2as", "c2pa.assertions", a))))
	if !r.GPS || r.Location == nil || r.Location.Latitude != 10.5 || r.Location.Longitude != -20.25 {
		t.Fatal(r.GPS, r.Location)
	}
	out, err := json.Marshal(r)
	if err != nil || !strings.Contains(string(out), "stds.exif") || strings.Contains(string(out), "10,30") || strings.Contains(string(out), "20,15") || strings.Contains(string(out), "10.5") {
		t.Fatal(string(out), err)
	}
}

func TestAssertedCoordinateNames(t *testing.T) {
	for _, tc := range []struct {
		body string
		gps  bool
	}{
		{`{"lat":12.3456,"lng":65.4321}`, true},
		{`{"place":{"Lat":"12.3456","long":"65.4321"}}`, true},
		{`{"GPS Position":"12.3456 N, 65.4321 E"}`, true},
		{`{"geo:lat":12.3456,"geo:lon":65.4321}`, true},
		{`{"exif:GPS_Dest_Latitude":12.3456}`, true},
		{`{"GPSLatitude:decimal":12.3456}`, true},
		{`{"geo:lat:decimal":12.3456}`, true},
		{`{"note":"taken at 12.3456, -65.4321 by me"}`, true},
		{`["geo:12.3456,65.4321"]`, true},
		{`{"type":"Point","coordinates":[65.4321,12.3456]}`, false},
	} {
		var r Report
		r.manifest(super("c2pa", "c2pa", super("c2ma", "urn:test", super("c2as", "c2pa.assertions", super("json", "test.place", box("json", []byte(tc.body)))))))
		out, err := json.Marshal(r)
		if err != nil || r.GPS != tc.gps || !strings.Contains(string(out), "test.place") || strings.Contains(string(out), "3456") || strings.Contains(string(out), "4321") {
			t.Errorf("%s: GPS %v, %s, %v", tc.body, r.GPS, out, err)
		}
	}
	var r Report
	r.manifest(super("c2pa", "c2pa", super("c2ma", "urn:test", super("c2as", "c2pa.assertions", super("json", "test.other", box("json", []byte(`{"platform":"kept","translation":"also","size":"1.5, 2.5","belong":"yes"}`)))))))
	out, err := json.Marshal(r)
	if err != nil || r.GPS || strings.Contains(string(out), "left out") {
		t.Errorf("unrelated fields changed: %s, %v", out, err)
	}
}

func TestClaimAndActionCoordinates(t *testing.T) {
	const place = "12.3456, 65.4321"
	var r Report
	r.actions(map[string]any{"actions": []any{map[string]any{"action": "c2pa.edited", "description": "at " + place, "softwareAgent": map[string]any{"name": place}}}})
	m := Manifest{}
	r.claim(&m, map[string]any{"dc:title": "Home " + place, "claim_generator_info": map[string]any{"name": "Tool", "version": place}})
	r.Manifests = append(r.Manifests, m)
	out, err := json.Marshal(r)
	if err != nil || !r.GPS || !strings.Contains(string(out), "c2pa.edited") || strings.Contains(string(out), "3456") || strings.Contains(string(out), "4321") {
		t.Fatal(string(out), r.GPS, err)
	}
}
