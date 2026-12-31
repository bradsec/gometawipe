package gometawipe

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCleanSVG(t *testing.T) {
	const head = "\ufeff" + `<?xml version="1.0"?><s:svg xmlns:s="http://www.w3.org/2000/svg" xmlns:x="adobe:ns:meta/">`
	const meta = `<!--comment--><s:metadata><x:xmpmeta/><c:manifest xmlns:c="http://c2pa.org/manifest">U3ludGhJRA==</c:manifest></s:metadata><s:metadata/>`
	const tail = `<s:title>Title</s:title><s:text><![CDATA[<metadata/>]]></s:text><s:use href="#a"/></s:svg>`
	r, err := Detect([]byte(head + meta + tail))
	if err != nil || r.Format != "svg" || r.Details[0] != (Field{"SVG comment", "comment"}) {
		t.Fatal(r, err)
	}
	// Nothing uses the metadata namespace once its elements are gone.
	want := strings.Replace(head, ` xmlns:x="adobe:ns:meta/"`, "", 1) + tail
	got, err := Clean([]byte(head + meta + tail))
	if err != nil || !r.XMP || !r.C2PA || !r.SynthID || string(got) != want {
		t.Fatal(string(got), r, err)
	}
	again, err := Clean(got)
	if err != nil || string(again) != want {
		t.Fatal("changed clean SVG", err)
	}
	for _, bad := range []string{"", "<html/>", "<svg/><svg/>", "<svg>", "<svg/>junk", "<svg><metadata></svg>", `<!DOCTYPE svg [<!ENTITY a "b">]><svg/>`, `<?xml version="1.0" encoding="ISO-8859-1"?><svg/>`, `<svg xmlns="urn:other"/>`} {
		if _, err := cleanSVG([]byte(bad), nil); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestSVGMetadataDetails(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg"><metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:creator>Jane Doe</dc:creator></rdf:RDF></metadata></svg>`
	r, err := Detect([]byte(src))
	want := []Field{{"SVG metadata", "present"}, {"SVG creator", "Jane Doe"}}
	if err != nil || r.XMP || !reflect.DeepEqual(r.Details, want) {
		t.Fatal(r, err)
	}
}

func TestSVGEditorData(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:i="http://www.inkscape.org/namespaces/inkscape"
  xmlns:sp='http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd' xmlns:x="http://www.w3.org/1999/xlink" sp:docname="client > plan.svg" i:export-filename = '/home/jane/a.png' width="5">` +
		`<sp:namedview i:zoom="1"><i:grid/></sp:namedview><g i:label="Layer" id="g"><use x:href="#a" i:x="1"/></g><i:perspective/></svg>`
	const want = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:x="http://www.w3.org/1999/xlink" width="5">` +
		`<g id="g"><use x:href="#a"/></g></svg>`
	got, err := Clean([]byte(src))
	if err != nil || string(got) != want {
		t.Fatalf("%s\n%v", got, err)
	}
	if err := VerifyClean(got); err != nil {
		t.Fatal(err)
	}
	r, err := Detect([]byte(src))
	details := []Field{{"SVG editor data", "present"}, {"SVG docname", "client > plan.svg"}, {"SVG export-filename", "/home/jane/a.png"}}
	if err != nil || !reflect.DeepEqual(r.Details, details) {
		t.Fatal(r, err)
	}
	// Tightly packed attributes must not merge into the element name.
	got, err = Clean([]byte(`<svg xmlns:i="http://www.inkscape.org/namespaces/inkscape"id="a"/>`))
	if err != nil || string(got) != `<svg id="a"/>` {
		t.Fatalf("%s\n%v", got, err)
	}
}

func TestSVGEmbeddedImageIsReported(t *testing.T) {
	const src = `<svg xmlns:x="http://www.w3.org/1999/xlink"><image x:href="data:image/jpeg;base64,AA"/><image href="DATA:image/png;base64,AA"/><image href="a.png"/></svg>`
	r, err := Detect([]byte(src))
	if err != nil || !reflect.DeepEqual(r.Details, []Field{{"SVG embedded images", "present, some could not be cleaned"}}) {
		t.Fatal(r.Details, err)
	}
}

func TestSVGProlog(t *testing.T) {
	const doctype = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">`
	for _, encoding := range []string{"ASCII", "us-ascii", "UTF-8"} {
		head := `<?xml version="1.0" encoding="` + encoding + `"?>`
		got, err := Clean([]byte(head + doctype + `<svg><!--private--><g/></svg>`))
		if err != nil || string(got) != head+`<svg><g/></svg>` {
			t.Errorf("%s: %s, %v", encoding, got, err)
		}
	}
	if _, err := Clean([]byte(`<?xml version="1.0" encoding="ASCII"?><svg>` + "\xe9</svg>")); err == nil {
		t.Error("accepted non-ASCII bytes")
	}
}

func TestSVGEmbeddedImageInCSS(t *testing.T) {
	for svg, want := range map[string]bool{
		`<svg><style>a{fill:url(DATA:image/png;base64,AA==)}</style></svg>`:       true,
		`<svg><rect style="background:url('data:image/png;base64,AA==')"/></svg>`: true,
		`<svg><style>a{}</style><text>data:image/png</text></svg>`:                false,
	} {
		r, err := Detect([]byte(svg))
		if err != nil || (len(r.Details) == 1) != want {
			t.Error(svg, r.Details, err)
		}
	}
}

func TestSVGMetadataOutsideMetadataElement(t *testing.T) {
	const head, tail = `<svg xmlns="http://www.w3.org/2000/svg"><g>`, `<path d="M0 0"/></g></svg>`
	const rdf = `<r:RDF xmlns:r="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/"><r:Description><dc:creator>Private</dc:creator></r:Description></r:RDF>`
	for name, test := range map[string]struct {
		dirty string
		found func(Report) bool
	}{
		"rdf":     {rdf, func(r Report) bool { return len(r.Details) == 2 && r.Details[1] == Field{"SVG creator", "Private"} }},
		"xpacket": {`<?xpacket begin=""?>` + rdf + `<?xpacket end="w"?>`, func(r Report) bool { return r.XMP }},
		"adobe":   {`<x:other xmlns:x="adobe:ns:meta/">Private</x:other>`, func(r Report) bool { return r.XMP }},
		"c2pa":    {`<c:manifest xmlns:c="http://c2pa.org/manifest">U3ludGhJRA==</c:manifest>`, func(r Report) bool { return r.C2PA && r.SynthID }},
	} {
		src := []byte(head + test.dirty + tail)
		if r, err := Detect(src); err != nil || !test.found(r) {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
		if VerifyClean(src) == nil {
			t.Errorf("%s: accepted metadata", name)
		}
		if got, err := Clean(src); err != nil || string(got) != head+tail {
			t.Errorf("%s: %s, %v", name, got, err)
		}
	}
}

func TestSVGRemovalKeepsTextValid(t *testing.T) {
	const cut = `<r:RDF xmlns:r="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/>`
	for src, want := range map[string]string{
		"]]" + cut + ">":                "]]&gt;",
		"]" + cut + "]>":                "]]&gt;",
		"]<!--a-->]<!--b-->>":           "]]&gt;",
		"]]<!--a--><b/>>":               "]]<b/>>",
		"<![CDATA[a]]><!--a-->>":        "<![CDATA[a]]>>",
		"]]<!--a--><![CDATA[>]]>":       "]]<![CDATA[>]]>",
		"a]<metadata>x</metadata>] > b": "a]] > b",
	} {
		got, err := Clean([]byte("<svg><text>" + src + "</text></svg>"))
		if err != nil || string(got) != "<svg><text>"+want+"</text></svg>" {
			t.Errorf("%s: %s, %v", src, got, err)
		} else if err := VerifyClean(got); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestSVGProcessingInstructions(t *testing.T) {
	const keep = `<?xml version="1.0"?><?xml-stylesheet href="a.css"?>`
	src := []byte(keep + `<?editor Private?><svg><?adobe Private?></svg>`)
	if got, err := Clean(src); err != nil || string(got) != keep+"<svg></svg>" {
		t.Errorf("%s, %v", got, err)
	}
	r, err := Detect(src)
	if err != nil || r.XMP || len(r.Details) != 2 || r.Details[0] != (Field{"SVG instruction", "editor Private"}) {
		t.Errorf("%+v, %v", r, err)
	}
}

func TestSVGNestedXMPNamespace(t *testing.T) {
	r, err := Detect([]byte(`<svg><metadata><x:other xmlns:x="adobe:ns:meta/"/></metadata></svg>`))
	if err != nil || !r.XMP {
		t.Errorf("%+v, %v", r, err)
	}
}

func TestSVGCleansEmbeddedImages(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	clean, err := Clean(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	dirty := slices.Concat(clean[:33], pngChunk("tEXt", []byte("prompt\x00a private cat")), clean[33:])
	enc := base64.StdEncoding.EncodeToString
	const link = "data:image/png;base64,"
	for _, form := range []string{
		`<svg><image width="2" href="%s"/><g/></svg>`,
		`<svg><style>a{fill:url(%s)}</style></svg>`,
		`<svg><style><![CDATA[a{fill:url("%s")}]]></style></svg>`,
		`<svg><rect style='background:url("%s")'/><!--x--></svg>`,
	} {
		src := fmt.Sprintf(form, link+enc(dirty)[:50]+"\n"+enc(dirty)[50:])
		want := strings.ReplaceAll(fmt.Sprintf(form, link+enc(clean)), "<!--x-->", "")
		got, err := Clean([]byte(src))
		if err != nil || string(got) != want || VerifyClean(got) != nil || VerifyClean([]byte(src)) == nil {
			t.Fatalf("%s\n%s\n%v", got, want, err)
		}
		r, err := Detect([]byte(src))
		if err != nil || !slices.Contains(r.Details, Field{"PNG prompt", "a private cat"}) {
			t.Error(r.Details, err)
		}
		if r, err := Detect(got); err != nil || len(r.Details) != 0 {
			t.Error(r.Details, err)
		}
	}
	// The rest of an escaped image is out of reach, so it must be reported.
	r, err := Detect([]byte(`<svg><image href="` + link + enc(clean) + `&#65;"/></svg>`))
	if err != nil || len(r.Details) != 1 || r.Details[0].Name != "SVG embedded images" {
		t.Error(r.Details, err)
	}
}

func TestSVGUnusedNamespace(t *testing.T) {
	got, err := Clean([]byte(`<svg xmlns:c2pa="http://c2pa.org/manifest" width="5"><metadata><c2pa:manifest>AA==</c2pa:manifest></metadata><g/></svg>`))
	if err != nil || string(got) != `<svg width="5"><g/></svg>` {
		t.Fatal(string(got), err)
	}
}
