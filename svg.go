package gometawipe

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

// Editor namespaces hold working state such as file paths and layer names.
// Browsers do not render them.
var svgEditors = map[string]bool{
	"http://www.inkscape.org/namespaces/inkscape":        true,
	"http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd": true,
	"http://inkscape.sourceforge.net/DTD/sodipodi-0.dtd": true,
	"http://ns.adobe.com/AdobeIllustrator/10.0/":         true,
	"http://www.bohemiancoding.com/sketch/ns":            true,
	"http://www.serif.com/":                              true,
}

const (
	xmpNamespace  = "adobe:ns:meta/"
	c2paNamespace = "http://c2pa.org/manifest"
)

// svgPrivate reports whether a namespace holds nothing that a browser draws.
func svgPrivate(space string) bool {
	return svgEditors[space] || space == c2paNamespace || space == xmpNamespace
}

var embeddedImage = regexp.MustCompile(`(?i)(data:image/(?:png|jpe?g|webp|gif);base64,)([a-z0-9+/=\s]+)`)

// cleanEmbedded cleans the images inside raw, whose decoded form is text. It
// leaves an image that it cannot read, and says whether any remain. The second
// result is nil without a change.
func cleanEmbedded(raw []byte, text string, report *Report) (remain bool, out []byte) {
	images := len(imageLink.FindAllStringIndex(text, -1))
	if images == 0 {
		return false, nil
	}
	keep := 0
	for _, m := range embeddedImage.FindAllSubmatchIndex(raw, -1) {
		// An escape means the image continues in a form not read here.
		if m[5] < len(raw) && strings.IndexByte("%&\\", raw[m[5]]) >= 0 {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(raw[m[4]:m[5]]), nil)))
		if err != nil {
			continue
		}
		clean, err := Clean(data)
		if err != nil {
			continue
		}
		images--
		if bytes.Equal(clean, data) {
			continue
		}
		if report != nil {
			report.embedded(data)
		}
		out = append(out, raw[keep:m[4]]...)
		out = base64.StdEncoding.AppendEncode(out, clean)
		keep = m[5]
	}
	if out != nil {
		out = append(out, raw[keep:]...)
	}
	return images > 0, out
}

var imageLink = regexp.MustCompile(`(?i)data:image/`)

// embedded adds what an image inside an SVG holds.
func (r *Report) embedded(data []byte) {
	r.detail("SVG embedded image metadata", "present")
	in, err := Detect(data)
	if err != nil {
		return
	}
	r.C2PA = r.C2PA || in.C2PA
	r.SynthID = r.SynthID || in.SynthID
	r.XMP = r.XMP || in.XMP
	r.EXIF = r.EXIF || in.EXIF
	r.GPS = r.GPS || in.GPS
	if r.Location == nil {
		r.Location = in.Location
	}
	r.Manifest = r.Manifest || in.Manifest
	r.ProvenanceReference = r.ProvenanceReference || in.ProvenanceReference
	r.SoftBinding = r.SoftBinding || in.SoftBinding
	r.Watermark = r.Watermark || in.Watermark
	r.Visible = r.Visible || in.Visible
	r.DetailsTruncated = r.DetailsTruncated || in.DetailsTruncated
	if r.Manifests == nil {
		r.Manifests, r.Actions = in.Manifests, in.Actions
	}
	for _, f := range in.Details {
		r.detail(f.Name, f.Value)
	}
}

// svgMetadata reports whether an element holds metadata wherever it appears.
func svgMetadata(name xml.Name) bool {
	switch name.Space {
	case "http://www.w3.org/1999/02/22-rdf-syntax-ns#", xmpNamespace, c2paNamespace:
		return true
	}
	return name.Local == "metadata" || name.Local == "xmpmeta"
}

func cleanSVG(data []byte, report *Report) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	// ASCII needs no conversion, so decoder offsets still match the input.
	decoder.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(charset, "ascii") || strings.EqualFold(charset, "us-ascii") {
			return input, nil
		}
		return nil, errors.New("unsupported SVG encoding")
	}
	invalid := errors.New("invalid SVG")
	var out []byte
	var keep int64
	depth := 0
	seenRoot, seenEditor, seenEmbedded := false, false, false
	inStyle := false
	// Images can sit in links, CSS attributes and style elements.
	embedded := func(start, end int64, text string) {
		remain, clean := cleanEmbedded(data[start:end], text, report)
		if remain && report != nil && !seenEmbedded {
			seenEmbedded = true
			report.detail("SVG embedded images", "present, some could not be cleaned")
		}
		if clean != nil {
			out = append(joinXML(out, data[keep:start]), clean...)
			keep = end
		}
	}
	noteEditor := func() {
		if report != nil && !seenEditor {
			report.detail("SVG editor data", "present")
		}
		seenEditor = true
	}
	// Cut raw spans so namespace prefixes, entities and drawing content survive unchanged.
	for {
		start := decoder.InputOffset()
		token, err := decoder.Token()
		if err == io.EOF {
			if !seenRoot || depth != 0 {
				return nil, invalid
			}
			return joinXML(out, data[keep:]), nil
		}
		if err != nil {
			return nil, err
		}
		kind := "metadata"
		switch t := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if seenRoot || t.Name.Local != "svg" || t.Name.Space != "" && t.Name.Space != "http://www.w3.org/2000/svg" {
					return nil, invalid
				}
				seenRoot = true
			}
			editor := svgEditors[t.Name.Space]
			if !editor && !svgMetadata(t.Name) {
				depth++
				inStyle = t.Name.Local == "style"
				tag := data[start:decoder.InputOffset()]
				for i, span := range attrSpans(tag, len(t.Attr)) {
					a := t.Attr[i]
					declares := (a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns") && svgPrivate(a.Value)
					if !declares && !svgPrivate(a.Name.Space) {
						embedded(start+int64(span[0]), start+int64(span[1]), a.Value)
						continue
					}
					if svgEditors[a.Name.Space] || svgEditors[a.Value] {
						noteEditor()
					}
					if report != nil && (a.Name.Local == "docname" || a.Name.Local == "export-filename" || a.Name.Local == "absref") {
						report.detail("SVG "+a.Name.Local, a.Value)
					}
					out = joinXML(out, data[keep:start+int64(span[0])])
					keep = start + int64(span[1])
				}
				continue
			}
			switch {
			case editor:
				noteEditor()
			case t.Name.Local == "xmpmeta" || t.Name.Space == xmpNamespace:
				kind = "XMP "
			default:
				kind = "SVG metadata"
			}
			if err := skipSVGMetadata(decoder, t, report); err != nil {
				return nil, err
			}
		case xml.EndElement:
			depth--
			inStyle = false
			continue
		case xml.Directive:
			// Browsers do not need a DOCTYPE. One with declarations can define entities.
			if bytes.ContainsRune(t, '[') || !bytes.HasPrefix(t, []byte("DOCTYPE")) {
				return nil, errors.New("SVG with DTD declarations is unsupported")
			}
		case xml.CharData:
			if start == 0 {
				t = bytes.TrimPrefix(t, []byte("\ufeff"))
			}
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return nil, invalid
			}
			if inStyle {
				embedded(start, decoder.InputOffset(), string(t))
			}
			continue
		case xml.ProcInst:
			switch t.Target {
			case "xml", "xml-stylesheet":
				continue
			case "xpacket":
				kind = "XMP "
			default:
				if report != nil {
					report.detail("SVG instruction", t.Target+" "+string(t.Inst))
				}
			}
		case xml.Comment:
			if report != nil {
				report.detail("SVG comment", string(t))
			}
		default:
			continue
		}
		end := decoder.InputOffset()
		if report != nil {
			report.observe(kind, data[start:end])
		}
		out = joinXML(out, data[keep:start])
		keep = end
	}
}

// joinXML appends the input that follows a removed span. Text on both sides can
// form "]]>", which XML forbids outside CDATA, so it escapes the final character.
func joinXML(out, next []byte) []byte {
	tail := out[max(0, len(out)-2):]
	seam := string(tail) + string(next[:min(2, len(next))])
	if i := strings.Index(seam, "]]>"); i >= 0 {
		gt := i + 2 - len(tail)
		out = append(append(out, next[:gt]...), "&gt;"...)
		next = next[gt+1:]
	}
	return append(out, next...)
}

// attrSpans locates n attributes, with their leading whitespace, in a start tag
// that the XML decoder has already accepted.
func attrSpans(tag []byte, n int) [][2]int {
	const space = " \t\r\n"
	spans := make([][2]int, n)
	pos := bytes.IndexAny(tag, space+"/>")
	for i := range spans {
		start := pos
		name := len(tag) - len(bytes.TrimLeft(tag[pos:], space))
		quote := name + bytes.IndexAny(tag[name:], `"'`)
		pos = quote + 2 + bytes.IndexByte(tag[quote+1:], tag[quote])
		// Keep the separator when the next attribute has none of its own.
		if !bytes.ContainsRune([]byte(space+"/>"), rune(tag[pos])) {
			start = name
		}
		spans[i] = [2]int{start, pos}
	}
	return spans
}

// skipSVGMetadata consumes the element opened by root and reports its contents.
func skipSVGMetadata(decoder *xml.Decoder, root xml.StartElement, report *Report) error {
	if report == nil {
		return decoder.Skip()
	}
	var token xml.Token = root
	for depth := 0; ; {
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Local == "xmpmeta" || t.Name.Space == xmpNamespace {
				report.XMP = true
			}
			if t.Name.Local == "manifest" && t.Name.Space == c2paNamespace {
				var encoded string
				if err := decoder.DecodeElement(&encoded, &t); err != nil {
					return err
				}
				report.C2PA = true
				if payload, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)); err == nil {
					report.observe("caBX", payload)
				}
			} else {
				depth++
			}
		case xml.EndElement:
			depth--
		}
		if depth == 0 {
			return nil
		}
		var err error
		if token, err = decoder.Token(); err != nil {
			return err
		}
	}
}
