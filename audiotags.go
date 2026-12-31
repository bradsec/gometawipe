package gometawipe

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/xml"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// audioLabels names tags from every sound format. Keys are upper case.
var audioLabels = map[string]string{
	// ID3v2, with the shorter names of version 2.2
	"TIT2": "title", "TT2": "title", "TPE1": "Artist", "TP1": "Artist", "TPE2": "Artist", "TP2": "Artist",
	"TALB": "Album", "TAL": "Album", "TCOM": "creator", "TCM": "creator", "TCOP": "Copyright", "TCR": "Copyright",
	"TENC": "Encoded by", "TEN": "Encoded by", "TSSE": "Software", "TSS": "Software", "TOWN": "Owner",
	"TDRC": "CreateDate", "TYER": "CreateDate", "TYE": "CreateDate", "TDEN": "CreateDate", "TDTG": "ModifyDate",
	"APIC": "artwork", "PIC": "artwork",
	// Vorbis comments and APE
	"TITLE": "title", "ARTIST": "Artist", "ALBUMARTIST": "Artist", "ALBUM ARTIST": "Artist", "PERFORMER": "Artist", "COMPOSER": "creator",
	"ALBUM": "Album", "DATE": "CreateDate", "YEAR": "CreateDate", "CREATION_TIME": "CreateDate", "COPYRIGHT": "Copyright",
	"ENCODER": "Software", "ENCODED-BY": "Encoded by", "ENCODED_BY": "Encoded by", "ENCODEDBY": "Encoded by",
	"COMMENT": "Comment", "DESCRIPTION": "Description", "LYRICS": "Lyrics", "UNSYNCEDLYRICS": "Lyrics", "CONTACT": "Contact", "LOCATION": "Place",
	"PROMPT": "prompt", "WORKFLOW": "workflow", "PARAMETERS": "parameters", "AIGC": "AIGC",
	// RIFF INFO
	"INAM": "title", "IART": "Artist", "IPRD": "Album", "ICOP": "Copyright", "ICMT": "Comment", "ICRD": "CreateDate", "ISFT": "Software",
	"IENG": "Engineer", "ITCH": "Engineer", "ISBJ": "Description",
	// iXML
	"PROJECT": "Project", "SCENE": "Scene", "TAPE": "Tape", "NOTE": "Comment", "LOCATION_NAME": "Place", "FILE_UID": "File ID",
	// GUANO, used by wildlife recorders
	"MAKE": "Make", "MODEL": "Model", "SERIAL": "BodySerialNumber", "TIMESTAMP": "CreateDate",
}

// audioDetail records a tag. It does nothing on a nil report.
func (r *Report) audioDetail(name, value string) {
	if r == nil {
		return
	}
	if label := audioLabels[strings.ToUpper(name)]; label != "" {
		name = label
	}
	r.detail("Audio "+name, preview([]byte(strings.Trim(value, "\x00 "))))
}

// audioData records a block that has no readable value.
func (r *Report) audioData(name string, data []byte) {
	if r != nil {
		r.audioDetail(name, "present")
		r.markers(data)
	}
}

func (r *Report) coordinates(s string) {
	fields := strings.FieldsFunc(s, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' })
	if len(fields) < 2 {
		return
	}
	lat, latErr := strconv.ParseFloat(fields[0], 64)
	lon, lonErr := strconv.ParseFloat(fields[1], 64)
	if latErr == nil && lonErr == nil {
		r.GPS = true
		r.videoLocation(lat, lon, nil)
	}
}

// id3 reads a complete ID3v2 tag.
func (r *Report) id3(tag []byte) {
	if r == nil {
		return
	}
	version, flags, body := tag[3], tag[5], tag[10:]
	if version < 2 || version > 4 {
		return
	}
	if flags&0x80 != 0 && version < 4 {
		body = bytes.ReplaceAll(body, []byte{0xff, 0}, []byte{0xff})
	}
	if flags&0x40 != 0 && version > 2 && len(body) >= 4 {
		n := uint64(binary.BigEndian.Uint32(body)) + 4
		if version == 4 {
			n = uint64(syncsafeInt(body))
		}
		body = body[min(n, uint64(len(body))):]
	}
	head := 10
	if version == 2 {
		head = 6
	}
	for id := frameID(body, version); id != "" && len(body) >= head; id = frameID(body, version) {
		var size uint64
		if version == 2 {
			size = uint64(body[3])<<16 | uint64(body[4])<<8 | uint64(body[5])
		} else {
			size = uint64(binary.BigEndian.Uint32(body[4:]))
		}
		var format byte
		if version == 4 {
			// Some versions of iTunes wrote plain sizes in version 2.4 tags.
			safe := uint64(syncsafeInt(body[4:]))
			if (body[4]|body[5]|body[6]|body[7])&0x80 == 0 && (size == safe || !frameEnds(body[10:], size, version) || frameEnds(body[10:], safe, version)) {
				size = safe
			}
			format = body[9]
		}
		data := body[head:]
		if size > uint64(len(data)) {
			return
		}
		data, body = data[:size], data[size:]
		if version == 4 {
			if format&0x40 != 0 { // group
				data = data[min(1, len(data)):]
			}
			if format&1 != 0 { // length before encoding
				data = data[min(4, len(data)):]
			}
			if format&2 != 0 || flags&0x80 != 0 {
				data = bytes.ReplaceAll(data, []byte{0xff, 0}, []byte{0xff})
			}
			if format&0x0c != 0 { // compressed or encrypted
				id, data = "encoded "+id, nil
			}
		}
		r.id3Frame(id, data)
	}
}

func frameID(p []byte, version byte) string {
	n := 4
	if version == 2 {
		n = 3
	}
	if len(p) < n {
		return ""
	}
	for _, c := range p[:n] {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return string(p[:n])
}

// frameEnds checks for another frame, padding or the end of the tag at n.
func frameEnds(p []byte, n uint64, version byte) bool {
	return n == uint64(len(p)) || n < uint64(len(p)) && (p[n] == 0 || frameID(p[n:], version) != "")
}

func (r *Report) id3Frame(id string, data []byte) {
	if id == "APIC" || id == "PIC" {
		r.audioDetail("artwork", "present")
		return
	}
	r.markers(data)
	var encoding byte
	rest := data
	text := func() string {
		var s string
		s, rest = id3String(encoding, rest)
		return s
	}
	encoded := func(skip int) bool {
		if len(data) < 1+skip {
			return false
		}
		encoding, rest = data[0], data[1+skip:]
		return true
	}
	switch id {
	case "TXXX", "TXX":
		if encoded(0) {
			name := text()
			r.audioDetail(cmp.Or(strings.TrimSpace(name), "Text"), id3Text(encoding, rest))
		}
	case "COMM", "COM", "USLT", "ULT":
		if encoded(3) { // language
			name := text()
			switch {
			case id[0] == 'U':
				name = "Lyrics"
			case !strings.HasPrefix(name, "iTun"):
				name = "Comment"
			}
			r.audioDetail(name, id3Text(encoding, rest))
		}
	case "WXXX", "WXX":
		if encoded(0) {
			text()
			r.audioDetail("Link", id3Text(0, rest))
		}
	case "GEOB", "GEO":
		if !encoded(0) {
			return
		}
		mime, after := id3String(0, rest)
		rest = after
		name := text()
		text() // description
		if mime = strings.ToLower(mime); mime == "application/c2pa" || mime == "application/x-c2pa-manifest-store" {
			r.observe("C2PA", rest)
			return
		}
		r.audioDetail("attached file", cmp.Or(strings.TrimSpace(name), mime, "present"))
	case "PRIV":
		owner, value := id3String(0, data)
		if owner == "XMP" {
			r.observe("XMP", value)
			return
		}
		r.audioDetail("Private data", owner)
	case "UFID", "UFI":
		owner, value := id3String(0, data)
		r.audioDetail("File ID", owner+" "+latin1(value[:min(64, len(value))]))
	case "POPM", "POP":
		owner, _ := id3String(0, data)
		r.audioDetail("Account", owner)
	default:
		switch {
		case id[0] == 'T' && encoded(0):
			r.audioDetail(id, id3Text(encoding, rest))
		case id[0] == 'W':
			r.audioDetail("Link", id3Text(0, data))
		default:
			r.audioDetail(id, "present")
		}
	}
}

// id3String splits off a string that ends with a zero character.
func id3String(encoding byte, p []byte) (string, []byte) {
	step := 1
	if encoding == 1 || encoding == 2 {
		step = 2
	}
	for i := 0; i+step <= len(p); i += step {
		if p[i] == 0 && p[i+step-1] == 0 {
			return id3Text(encoding, p[:i]), p[i+step:]
		}
	}
	return id3Text(encoding, p), nil
}

// id3Text decodes the start of a field. Zero characters separate its values.
func id3Text(encoding byte, p []byte) string {
	p = p[:min(len(p), 4*maxValue)]
	var s string
	switch encoding {
	case 0:
		s = latin1(p)
	case 1, 2:
		var order binary.ByteOrder = binary.LittleEndian
		if encoding == 2 || bytes.HasPrefix(p, []byte{0xfe, 0xff}) {
			order = binary.BigEndian
		}
		units := make([]uint16, 0, len(p)/2)
		for ; len(p) >= 2; p = p[2:] {
			if u := order.Uint16(p); u != 0xfeff { // each value can repeat the mark
				units = append(units, u)
			}
		}
		s = string(utf16.Decode(units))
	case 3:
		s = preview(p)
	default:
		return ""
	}
	return strings.ReplaceAll(strings.TrimRight(s, "\x00"), "\x00", "; ")
}

func (r *Report) id3v1(tag []byte) {
	if r == nil {
		return
	}
	r.markers(tag)
	for _, f := range []struct {
		name       string
		start, end int
	}{{"title", 3, 33}, {"Artist", 33, 63}, {"Album", 63, 93}, {"CreateDate", 93, 97}, {"Comment", 97, 125}} {
		value, _, _ := bytes.Cut(tag[f.start:f.end], []byte{0})
		r.audioDetail(f.name, latin1(value))
	}
}

// ape reads the items between an APE header and footer.
func (r *Report) ape(p []byte) {
	if r == nil {
		return
	}
	le := binary.LittleEndian
	for len(p) > 8 && !bytes.HasPrefix(p, []byte("APETAGEX")) {
		size, kind := uint64(le.Uint32(p)), p[4]>>1&3
		key, rest, ok := bytes.Cut(p[8:], []byte{0})
		if !ok || len(key) > 255 || size > uint64(len(rest)) {
			return
		}
		value := rest[:size]
		p = rest[size:]
		switch {
		case bytes.HasPrefix(bytes.ToUpper(key), []byte("COVER ART")):
			r.audioDetail("artwork", "present")
		case kind == 1:
			r.audioData(latin1(key), value)
		default:
			r.markers(value)
			r.audioDetail(latin1(key), strings.ReplaceAll(preview(value), "\x00", "; "))
		}
	}
}

// vorbis reads the comments in FLAC, Opus and Vorbis files.
func (r *Report) vorbis(p []byte) {
	if r == nil {
		return
	}
	vendor, p, ok := vorbisField(p)
	if !ok || len(p) < 4 {
		return
	}
	r.audioDetail("Software", preview(vendor))
	p = p[4:] // the number of comments
	for {
		var comment []byte
		if comment, p, ok = vorbisField(p); !ok {
			return
		}
		name, value, ok := bytes.Cut(comment, []byte("="))
		if !ok {
			continue
		}
		key := strings.ToUpper(preview(name))
		switch key {
		case "METADATA_BLOCK_PICTURE", "COVERART":
			r.audioDetail("artwork", "present")
			continue
		case "WAVEFORMATEXTENSIBLE_CHANNEL_MASK":
			continue
		}
		r.markers(value)
		r.audioDetail(preview(name), preview(value))
	}
}

// vorbisField splits off text that starts with its length.
func vorbisField(p []byte) (field, rest []byte, ok bool) {
	if len(p) < 4 {
		return nil, nil, false
	}
	n := uint64(binary.LittleEndian.Uint32(p))
	if n > uint64(len(p)-4) {
		return nil, nil, false
	}
	return p[4 : 4+n], p[4+n:], true
}

// riff reads a WAV chunk that cleaning removes.
func (r *Report) riff(kind string, p []byte) {
	if r == nil {
		return
	}
	le := binary.LittleEndian
	switch kind {
	case "JUNK", "junk", "PAD ", "FLLR":
		r.markers(p)
	case "C2PA":
		r.observe(kind, p)
	case "_PMX":
		r.observe("XMP", p)
	case "id3 ", "ID3 ":
		if n := id3Size(p); n > 0 && n <= len(p) {
			r.id3(p[:n])
		}
	case "LIST":
		if !bytes.HasPrefix(p, []byte("INFO")) {
			r.audioData("markers", p)
			return
		}
		for p = p[4:]; len(p) >= 8; {
			n := uint64(le.Uint32(p[4:]))
			if n > uint64(len(p)-8) {
				return
			}
			value := p[8 : 8+n]
			r.markers(value)
			r.audioDetail(string(p[:4]), preview(value))
			p = p[min(uint64(len(p)), 8+n+(n&1)):]
		}
	case "bext":
		r.markers(p)
		field := func(start, end int) string {
			if len(p) < end {
				return ""
			}
			value, _, _ := bytes.Cut(p[start:end], []byte{0})
			return latin1(value)
		}
		r.audioDetail("Description", field(0, 256))
		r.audioDetail("Recorder", field(256, 288))
		r.audioDetail("Recorder reference", field(288, 320))
		r.audioDetail("CreateDate", field(320, 330)+" "+field(330, 338))
	case "PEAK": // libsndfile writes the time here
		if len(p) >= 8 && le.Uint32(p[4:]) != 0 {
			r.audioDetail("CreateDate", time.Unix(int64(le.Uint32(p[4:])), 0).UTC().Format(time.RFC3339))
		}
	case "AIGC":
		r.markers(p)
		r.audioDetail(kind, preview(p))
	case "iXML":
		r.markers(p)
		r.ixml(p)
	case "guan":
		for line := range bytes.Lines(p) {
			name, value, ok := strings.Cut(preview(line), ":")
			if !ok {
				continue
			}
			name, value = strings.TrimSpace(name), strings.TrimSpace(value)
			if name == "Loc Position" {
				r.coordinates(value)
			} else if !strings.HasPrefix(name, "GUANO|") {
				r.audioDetail(name, value)
			}
		}
	default:
		r.audioData(strings.TrimSpace(latin1([]byte(kind))), p)
	}
}

func (r *Report) ixml(p []byte) {
	if len(p) > maxInflate {
		r.audioDetail("iXML", "present")
		return
	}
	decoder := xml.NewDecoder(bytes.NewReader(p))
	var element string
	for {
		token, err := decoder.Token()
		if err != nil {
			return
		}
		switch t := token.(type) {
		case xml.StartElement:
			element = t.Name.Local
		case xml.EndElement:
			element = ""
		case xml.CharData:
			if element == "LOCATION_GPS" {
				r.coordinates(string(t))
			} else if audioLabels[element] != "" {
				r.audioDetail(element, string(t))
			}
		}
	}
}
