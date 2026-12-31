package gometawipe

import (
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Field is a single-line preview of an unverified metadata value.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Report records unverified metadata evidence. A missing marker says nothing
// about watermarks in pixels or credentials stored elsewhere.
type Report struct {
	Format      string `json:"format"`
	EXIF        bool   `json:"exif"`
	GPS         bool   `json:"gps"`
	Orientation int    `json:"orientation,omitempty"`
	XMP         bool   `json:"xmp"`
	// ColorProfile is "sRGB", "Display P3", "Adobe RGB", "unrecognised" or empty.
	ColorProfile string `json:"color_profile,omitempty"`
	// GainMap reports data that brightens the picture on HDR screens.
	GainMap bool `json:"hdr_gain_map"`
	// HiddenVideo reports more than one second of media outside the edits.
	HiddenVideo         bool       `json:"hidden_video"`
	Manifest            bool       `json:"c2pa_manifest"`
	Manifests           []Manifest `json:"manifests,omitempty"`
	Location            *Location  `json:"-"`
	Actions             []Action   `json:"actions,omitempty"`
	C2PA                bool       `json:"c2pa_marker"`
	ProvenanceReference bool       `json:"provenance_reference"`
	SoftBinding         bool       `json:"soft_binding_marker"`
	Watermark           bool       `json:"watermark_marker"`
	SynthID             bool       `json:"synthid_mention"`
	Visible             bool       `json:"visible_watermark_mention"`
	PixelVerdict        string     `json:"pixel_watermark_verdict"`

	Details []Field `json:"details,omitempty"`
	// DetailsTruncated reports that the file held more details than are listed.
	DetailsTruncated bool `json:"details_truncated,omitempty"`

	app11         [][]byte
	manifestBytes int
	inflated      int // budget used by compressed PNG text
}

// Detect examines metadata without uploading the file or trusting its claims.
func Detect(data []byte) (Report, error) {
	r := Report{PixelVerdict: "unknown"}
	if _, err := process(data, &r); err != nil {
		return Report{}, err
	}
	r.readAPP11()
	return r, nil
}

// profile records a colour space. It does nothing on a nil report.
func (r *Report) profile(name string) {
	if r != nil && name != "" {
		r.ColorProfile = name
		r.detail("ICC profile", name)
	}
}

func (r *Report) observe(kind string, payload []byte) {
	switch kind {
	case "APP1":
		if bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			r.exif(payload[6:])
		}
		if bytes.HasPrefix(payload, []byte(xmpHeader)) {
			r.xmp(payload[len(xmpHeader):])
		} else if bytes.HasPrefix(payload, []byte("http://ns.adobe.com/xmp/extension/\x00")) {
			r.XMP = true
		}
	case "COM":
		r.detail("JPEG Comment", string(payload))
	case "APP13":
		if bytes.Contains(payload, []byte("8BIM\x04\x04")) {
			r.detail("IPTC", "present")
		}
	case "EXIF", "eXIf":
		r.exif(bytes.TrimPrefix(payload, []byte("Exif\x00\x00")))
	case "SVG metadata":
		r.detail(kind, "present")
		r.xmlFields("SVG ", payload)
	case "XMP ", "XMP":
		r.xmp(payload)
	case "tEXt", "iTXt", "zTXt":
		key, data, ok := bytes.Cut(payload, []byte{0})
		if ok {
			text := r.pngText(kind, data)
			if kind != "tEXt" {
				r.markers(text)
			}
			if string(key) == "XML:com.adobe.xmp" {
				r.xmp(text)
			} else if len(key) > 0 && len(key) <= 79 && len(r.Details) < maxDetails {
				value := preview(text)
				if kind != "iTXt" {
					value = latin1(text[:min(len(text), maxValue+4)])
				}
				r.detail("PNG "+latin1(key), value)
			}
		}
	case "APP11":
		if len(payload) >= 16 && string(payload[:2]) == "JP" && string(payload[12:16]) == "jumb" {
			r.app11 = append(r.app11, payload[2:])
		}
		if bytes.Contains(payload, []byte("jumdc2pa")) {
			r.C2PA = true
		}
	case "caBX", "C2PA":
		r.C2PA = true
		r.manifest(payload)
	}
	r.markers(payload)
}

func (r *Report) markers(payload []byte) {
	has := func(s string) bool { return bytes.Contains(payload, []byte(s)) }
	if has("c2pa:manifest") {
		r.C2PA = true
	}
	if has("dcterms:provenance") || has("xmpMM:Manifest") && has("c2pa") {
		r.ProvenanceReference = true
	}
	if has("c2pa.soft-binding") {
		r.SoftBinding = true
	}
	if has("SynthID") || has("synthid") || has("SynthId") {
		r.SynthID = true
	}
	if has("Added visible watermark") {
		r.Visible = true
	}
	if has("c2pa.watermarked") || has("watermark") || has("Watermark") {
		r.Watermark = true
	}
}

// pngText limits the total decompression for one image. Many small chunks could
// otherwise each expand to the limit for a single chunk.
func (r *Report) pngText(kind string, data []byte) []byte {
	if kind == "tEXt" || kind == "iTXt" && (len(data) == 0 || data[0] != 1) {
		return pngText(kind, data)
	}
	const total, overhead = 16 << 20, 64 << 10 // every chunk also allocates a decompressor
	if r.inflated >= total {
		return nil
	}
	text := pngText(kind, data)
	r.inflated += overhead + len(text)
	if text == nil {
		r.inflated += maxInflate // invalid or oversized data can still expand up to the limit
	}
	return text
}

func pngText(kind string, data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	switch kind {
	case "tEXt":
		return data
	case "zTXt":
		if data[0] != 0 {
			return nil
		}
		data = data[1:]
	case "iTXt":
		if len(data) < 2 || data[0] > 1 || data[1] != 0 {
			return nil
		}
		compressed := data[0] == 1
		data = data[2:]
		var ok bool
		for range 2 {
			_, data, ok = bytes.Cut(data, []byte{0})
			if !ok {
				return nil
			}
		}
		if !compressed {
			return data
		}
	}
	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	defer func() { _ = reader.Close() }()
	text, err := io.ReadAll(io.LimitReader(reader, maxInflate+1))
	if err != nil || len(text) > maxInflate {
		return nil
	}
	return text
}

const (
	maxDetails = 32
	maxValue   = 512
	maxName    = 128 // files can choose their own field names
	maxInflate = 1 << 20
)

func preview(data []byte) string {
	n := min(len(data), maxValue+4)
	for n > maxValue && n < len(data) && !utf8.RuneStart(data[n]) {
		n--
	}
	return string(data[:n])
}

func latin1(data []byte) string {
	var b strings.Builder
	for _, c := range data {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// dropFormat removes invisible controls such as bidirectional overrides, but
// keeps the joiners used in emoji and some scripts.
func dropFormat(c rune) rune {
	if unicode.Is(unicode.Cf, c) && c != '\u200c' && c != '\u200d' {
		return -1
	}
	return c
}

func shorten(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	n := limit - 3
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

func (r *Report) detail(name, value string) {
	r.markers([]byte(value))
	if len(r.Details) >= maxDetails {
		r.DetailsTruncated = true
		return
	}
	name, value = strings.Map(dropFormat, name), strings.Map(dropFormat, value)
	for _, s := range []string{name, value} {
		for _, c := range s {
			if c == '\u200c' || c == '\u200d' {
				continue
			}
			if c == utf8.RuneError || !unicode.IsPrint(c) && !unicode.IsSpace(c) {
				return
			}
		}
	}
	name = strings.Join(strings.Fields(name), " ")
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return
	}
	f := Field{shorten(name, maxName), shorten(value, maxValue)}
	if slices.Contains([]string{"mov", "mp4", "m4a", "mp3", "flac", "wav", "ogg", "aac", "aiff", "webm", "mkv"}, r.Format) && slices.Contains(r.Details, f) {
		return
	}
	r.Details = append(r.Details, f)
}

func fieldLabel(local string) string {
	switch local {
	case "creator", "title", "description", "rights", "CreatorTool", "CreateDate", "ModifyDate", "Make", "Model", "DateTimeOriginal", "Software", "Artist", "DigitalSourceType":
		return local
	}
	return ""
}

func (r *Report) xmp(data []byte) {
	r.XMP = true
	r.markers(data)
	r.xmlFields("XMP ", data)
}

func (r *Report) xmlFields(prefix string, data []byte) {
	if len(data) > 1<<20 {
		return
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var label string
	var depth, start int
	type position struct {
		lat, lon       float64
		hasLat, hasLon bool
	}
	// Each nested Description is its own record, so values never pair across them.
	records := []position{{}}
	gps := func(name xml.Name, value string) {
		// The decoder returns the prefix when an enclosing SVG element declares it.
		if name.Space != "http://ns.adobe.com/exif/1.0/" && name.Space != "exif" {
			return
		}
		p := &records[len(records)-1]
		switch name.Local {
		case "GPSLatitude":
			p.lat, p.hasLat = xmpDegrees(value, 90, "NS")
		case "GPSLongitude":
			p.lon, p.hasLon = xmpDegrees(value, 180, "EW")
		default:
			return
		}
		r.GPS = true
		if p.hasLat && p.hasLon && r.Location == nil {
			r.Location = &Location{Latitude: p.lat, Longitude: p.lon}
		}
	}
	var element xml.Name
	// Continue when the list of details is full, because a location matters more.
	for {
		token, err := decoder.Token()
		if err != nil {
			return
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 64 {
				return
			}
			element = t.Name
			if t.Name.Local == "Description" {
				records = append(records, position{})
			}
			for _, a := range t.Attr {
				gps(a.Name, a.Value)
				if name := fieldLabel(a.Name.Local); name != "" {
					r.detail(prefix+name, a.Value)
				}
			}
			if name := fieldLabel(t.Name.Local); name != "" {
				label, start = name, depth
			}
		case xml.CharData:
			gps(element, string(t))
			if label != "" {
				r.detail(prefix+label, string(t))
			}
		case xml.EndElement:
			element = xml.Name{}
			if t.Name.Local == "Description" {
				records = records[:len(records)-1]
			}
			if depth == start {
				label = ""
			}
			depth--
		}
	}
}
