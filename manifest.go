package gometawipe

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Action is an unverified statement from a C2PA action assertion.
type Action struct {
	Action            string `json:"action"`
	Description       string `json:"description,omitempty"`
	DigitalSourceType string `json:"digital_source_type,omitempty"`
	SoftwareAgent     string `json:"software_agent,omitempty"`
}

// Manifest contains unverified C2PA claims. Neither the signature nor certificate trust is checked.
type Manifest struct {
	Label      string      `json:"label"`
	Active     bool        `json:"active,omitempty"`
	Title      string      `json:"title,omitempty"`
	Format     string      `json:"format,omitempty"`
	InstanceID string      `json:"instance_id,omitempty"`
	Generator  string      `json:"generator,omitempty"`
	Signer     string      `json:"signer,omitempty"`
	SignerOrg  string      `json:"signer_org,omitempty"`
	Issuer     string      `json:"issuer,omitempty"`
	Algorithm  string      `json:"algorithm,omitempty"`
	SignedAt   string      `json:"signed_at,omitempty"`
	Assertions []Assertion `json:"assertions,omitempty"`
}

// Assertion holds unverified manifest content, with binary data summarised.
type Assertion struct {
	Label string `json:"label"`
	Data  any    `json:"data,omitempty"`
}

func (r *Report) readAPP11() {
	// Sort by instance number, then sequence number, both big endian.
	slices.SortFunc(r.app11, func(a, b []byte) int { return bytes.Compare(a[:6], b[:6]) })
	for len(r.app11) > 0 {
		end := 1
		for end < len(r.app11) && bytes.Equal(r.app11[0][:2], r.app11[end][:2]) {
			end++
		}
		if data := assemble(r.app11[:end]); data != nil {
			r.markers(data)
			r.manifest(data)
		}
		r.app11 = r.app11[end:]
	}
	r.app11 = nil
}

// Each APP11 fragment repeats the box header after its sequence number.
func assemble(parts [][]byte) []byte {
	n := 14
	if binary.BigEndian.Uint32(parts[0][6:]) == 1 {
		n = 22
	}
	var data []byte
	for i, p := range parts {
		if len(p) < n || binary.BigEndian.Uint32(p[2:]) != uint32(i+1) || !bytes.Equal(p[6:n], parts[0][6:n]) {
			return nil
		}
		if i == 0 {
			data = append(data, p[6:n]...)
		}
		data = append(data, p[n:]...)
	}
	return data
}

func nextBox(p []byte) (kind string, body, rest []byte) {
	if len(p) < 8 {
		return
	}
	size := uint64(binary.BigEndian.Uint32(p))
	header := 8
	switch size {
	case 0:
		size = uint64(len(p))
	case 1:
		if len(p) < 16 {
			return
		}
		size = binary.BigEndian.Uint64(p[8:])
		header = 16
	}
	if size < uint64(header) || size > uint64(len(p)) {
		return
	}
	return string(p[4:8]), p[header:size], p[size:]
}

func (r *Report) manifest(p []byte) {
	kind, body, rest := nextBox(p)
	if kind == "jumb" && len(rest) == 0 {
		r.superbox(body, "", len(r.Manifests))
	}
}

// Follow only store -> manifest -> known child boxes, never arbitrary embedded data.
func (r *Report) superbox(p []byte, parent string, index int) {
	kind, d, children := nextBox(p)
	if kind != "jumd" || len(d) < 18 || d[16]&2 == 0 {
		return
	}
	label, _, ok := bytes.Cut(d[17:], []byte{0})
	if !ok {
		return
	}
	id := string(d[:4])
	var m *Manifest
	if index >= 0 && index < len(r.Manifests) {
		m = &r.Manifests[index]
	}
	if parent == "c2as" && id == "\x40\xcb\x0c2" {
		for len(children) > 0 {
			typ, data, rest := nextBox(children)
			if typ == "bidb" {
				r.addAssertion(m, string(label), byteSummary(data))
				return
			}
			children = rest
		}
		return
	}
	if string(d[4:16]) != "\x00\x11\x00\x10\x80\x00\x00\xaa\x00\x38\x9b\x71" {
		return
	}
	switch parent {
	case "":
		if id != "c2pa" || string(label) != "c2pa" {
			return
		}
		r.Manifest = true
		r.C2PA = true
	case "c2pa":
		if id != "c2ma" && id != "c2um" {
			return
		}
		// The store passes its starting index. Even an omitted successor
		// means the preceding manifest is no longer active.
		if len(r.Manifests) > index {
			r.Manifests[len(r.Manifests)-1].Active = false
		}
		index = -1
		if len(r.Manifests) < 64 && r.reserve(len(label)+256) {
			index = len(r.Manifests)
			r.Manifests = append(r.Manifests, Manifest{Label: string(label), Active: true})
		}
	case "c2ma", "c2um":
		if id == "c2as" && string(label) == "c2pa.assertions" {
			break
		}
		if m == nil || r.manifestBytes >= maxManifestBytes {
			return
		}
		typ, data, _ := nextBox(children)
		if typ != "cbor" {
			return
		}
		claim := id == "c2cl" && (string(label) == "c2pa.claim" || string(label) == "c2pa.claim.v2")
		signature := id == "c2cs" && string(label) == "c2pa.signature"
		if claim || signature {
			v, err := decodeCBOR(data)
			if err == nil && r.reserve(len(data)) {
				if claim {
					r.claim(m, v)
				} else {
					m.signature(v)
				}
			}
		}
		return
	case "c2as":
		typ, data, _ := nextBox(children)
		if typ != id || len(data) > 1<<20 {
			return
		}
		base, _, _ := strings.Cut(string(label), "__")
		action := id == "cbor" && (base == "c2pa.actions" || base == "c2pa.actions.v2")
		if !action && (m == nil || len(m.Assertions) >= 256 || r.manifestBytes >= maxManifestBytes) {
			return
		}
		var v any
		switch id {
		case "cbor":
			var err error
			v, err = decodeCBOR(data)
			if err != nil {
				return
			}
			if action {
				r.actions(v)
			}
		case "json":
			if jsonDepth(data) > maxCBORDepth || json.Unmarshal(data, &v) != nil {
				return
			}
		default:
			return
		}
		r.addAssertion(m, string(label), v)
		return
	}
	for len(children) > 0 {
		typ, data, rest := nextBox(children)
		if typ == "jumb" {
			r.superbox(data, id, index)
		}
		children = rest
	}
}

// maxActions limits the actions kept across all manifests.
const maxActions = 1024

// Charge serialized assertions and the original claim and signature payloads across all stores.
const maxManifestBytes = 4 << 20

func (r *Report) reserve(n int) bool {
	if n > maxManifestBytes-r.manifestBytes {
		r.manifestBytes = maxManifestBytes
		return false
	}
	r.manifestBytes += n
	return true
}

func (r *Report) addAssertion(m *Manifest, label string, v any) {
	if m == nil || len(m.Assertions) >= 256 || r.manifestBytes >= maxManifestBytes {
		return
	}
	if len(label) > maxManifestBytes-r.manifestBytes {
		r.manifestBytes = maxManifestBytes
		return
	}
	a := Assertion{label, r.jsonValue(v)}
	b, err := json.Marshal(a)
	if err == nil && r.reserve(len(b)) {
		m.Assertions = append(m.Assertions, a)
	}
}

// jsonDepth returns how deeply arrays and objects nest. Decoding recurses, and
// the stack is small in a browser.
func jsonDepth(p []byte) int {
	var depth, deepest int
	var quoted bool
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '[' || c == '{':
			depth++
			deepest = max(deepest, depth)
		case c == ']' || c == '}':
			depth--
		}
	}
	return deepest
}

func byteSummary(p []byte) string { return fmt.Sprintf("<%d bytes>", len(p)) }

// Account for container overhead even when the JSON representation is tiny.
func (r *Report) jsonValue(v any) any {
	if !r.reserve(24) {
		return nil
	}
	switch x := v.(type) {
	case []byte:
		if len(x) > 64 {
			return byteSummary(x)
		}
		return hex.EncodeToString(x)
	case string:
		return r.withoutCoordinates(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Sprint(x)
		}
	case []any:
		if x == nil {
			return []any{}
		}
		for i, e := range x {
			x[i] = r.jsonValue(e)
		}
	case map[string]any:
		r.assertedLocation(x)
		for k, e := range x {
			if found, gps := isCoordinate(k); found {
				r.GPS = r.GPS || gps
				x[k] = coordinateLeftOut
				continue
			}
			x[k] = r.jsonValue(e)
		}
	case opaque:
		return nil
	}
	return v
}

const coordinateLeftOut = "<coordinate left out>"

// coordinatePair matches decimal degrees in free text and geo: links.
var coordinatePair = regexp.MustCompile(`(?i)-?\b\d{1,3}\.\d{3,}\s*°?\s*[NS]?\s*[,;/ ]\s*-?\d{1,3}\.\d{3,}|\bgeo:-?\d`)

func (r *Report) withoutCoordinates(s string) string {
	if !coordinatePair.MatchString(s) {
		return s
	}
	r.GPS = true
	return coordinateLeftOut
}

// Report's JSON form leaves out coordinates found in credentials.
// Free text can still describe a place in ways this does not recognise.
// gps is false for names that pixel positions share.
func isCoordinate(key string) (found, gps bool) {
	key = strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(key))
	if strings.Contains(key, "latitude") || strings.Contains(key, "longitude") {
		return true, true
	}
	for part := range strings.SplitSeq(key, ":") {
		switch part {
		case "lat", "lon", "lng", "latlng", "latlon", "latlong", "lonlat", "lnglat", "geohash", "geopoint", "geouri", "pluscode", "gps", "gpsposition", "gpscoordinates", "gpslocation":
			return true, true
		case "long", "coordinates", "coords":
			found = true
		}
	}
	return found, false
}

func (r *Report) assertedLocation(fields map[string]any) {
	lat, ok := xmpDegrees(textField(fields, "exif:GPSLatitude"), 90, "NS")
	lon, ok2 := xmpDegrees(textField(fields, "exif:GPSLongitude"), 180, "EW")
	if ok && ok2 && r.Location == nil {
		r.Location = &Location{Latitude: lat, Longitude: lon}
	}
}

func textField(fields map[string]any, key string) string {
	s, _ := fields[key].(string)
	return s
}

func (r *Report) claim(m *Manifest, v any) {
	fields, _ := v.(map[string]any)
	if fields == nil {
		return
	}
	defer func() {
		for _, s := range []*string{&m.Title, &m.Format, &m.InstanceID, &m.Generator} {
			*s = r.withoutCoordinates(*s)
		}
	}()
	m.Title = textField(fields, "dc:title")
	m.Format = textField(fields, "dc:format")
	m.InstanceID = textField(fields, "instanceID")
	m.Generator = textField(fields, "claim_generator")
	if m.Generator != "" {
		return
	}
	info := fields["claim_generator_info"]
	list, ok := info.([]any)
	if !ok {
		list = []any{info}
	}
	for _, item := range list {
		g, _ := item.(map[string]any)
		if name := textField(g, "name"); name != "" {
			m.Generator = strings.TrimSpace(name + " " + textField(g, "version"))
			return
		}
	}
}

func (r *Report) actions(v any) {
	assertion, _ := v.(map[string]any)
	items, _ := assertion["actions"].([]any)
	var actions []Action
	for _, item := range items {
		if item == nil {
			continue
		}
		fields, ok := item.(map[string]any)
		if !ok {
			return
		}
		var a Action
		for name, dst := range map[string]*string{"action": &a.Action, "description": &a.Description, "digitalSourceType": &a.DigitalSourceType} {
			// Absent and null values stay empty. Any other type invalidates the assertion.
			if v := fields[name]; v != nil {
				if *dst, ok = v.(string); !ok {
					return
				}
			}
		}
		switch agent := fields["softwareAgent"].(type) {
		case string:
			a.SoftwareAgent = agent
		case map[string]any:
			a.SoftwareAgent, _ = agent["name"].(string)
		}
		for _, s := range []*string{&a.Action, &a.Description, &a.DigitalSourceType, &a.SoftwareAgent} {
			*s = r.withoutCoordinates(*s)
		}
		if a.Action != "" {
			actions = append(actions, a)
		}
	}
	r.Actions = append(r.Actions, actions[:min(len(actions), maxActions-len(r.Actions))]...)
}
