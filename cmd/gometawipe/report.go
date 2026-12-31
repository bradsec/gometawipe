package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bradsec/gometawipe"
)

type row struct{ label, value string }

// Quote control characters in untrusted text before writing to a terminal.
func safe(s string) string {
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}

func findings(r gometawipe.Report, err error) []row {
	if err != nil {
		return []row{{"Inspection failed", safe(err.Error())}}
	}
	rows := []row{{"Format", strings.ToUpper(r.Format)}}
	add := func(label, value string) {
		if value != "" {
			if len(value) > 1024 {
				value = strings.ToValidUTF8(value[:1024], "") + "..."
			}
			rows = append(rows, row{safe(label), safe(value)})
		}
	}
	var tags []string
	if r.EXIF {
		tags = append(tags, "EXIF")
	}
	if r.GPS {
		tags = append(tags, "GPS")
	}
	if r.XMP {
		tags = append(tags, "XMP")
	}
	if len(tags) == 0 {
		tags = append(tags, "None detected")
	}
	add("EXIF / GPS / XMP", strings.Join(tags, ", "))
	if r.Orientation != 0 {
		add("EXIF orientation", strconv.Itoa(r.Orientation))
	}
	if r.HiddenVideo {
		add("Trimmed parts", "Still inside. "+trimmedNote)
	}
	if r.GainMap {
		add("HDR gain map", "Present")
	}
	for _, field := range r.Details {
		add(field.Name, field.Value)
	}
	status := "No marker detected"
	if r.Manifest {
		status = "Manifest store found (signature unchecked)"
	} else if r.C2PA {
		status = "Marker found (manifest unconfirmed)"
	}
	add("C2PA", status)
	for _, m := range r.Manifests {
		if m.Active {
			add("Signed by (unverified)", m.Signer)
			add("Signed at", m.SignedAt)
			add("Generator", m.Generator)
			break
		}
	}
	if r.ProvenanceReference {
		add("Provenance", "Reference found")
	}
	if r.SoftBinding {
		add("Soft binding", "Marker found")
	}
	if r.Watermark {
		add("Watermark", "Metadata mention")
	}
	if r.SynthID {
		add("SynthID", "Metadata mention")
	}
	if r.Visible {
		add("Visible watermark", "Metadata mention")
	}
	add("Pixel watermark", "Unknown (metadata inspection only)")
	for i, a := range r.Actions {
		if i == 128 {
			add("More actions", fmt.Sprintf("%d omitted. Use -detect for JSON.", len(r.Actions)-i))
			break
		}
		add(fmt.Sprintf("Action %d", i+1), a.Action)
		add("Software", a.SoftwareAgent)
		add("Description", a.Description)
		add("Source type", a.DigitalSourceType)
	}
	return rows
}
