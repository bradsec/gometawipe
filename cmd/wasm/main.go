//go:build js && wasm

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"syscall/js"

	"github.com/bradsec/gometawipe"
)

func main() {
	js.Global().Set("processData", js.FuncOf(process))
	js.Global().Set("processVideo", js.FuncOf(processVideo))
	select {}
}

type location struct {
	Latitude  float64  `json:"latitude"`
	Longitude float64  `json:"longitude"`
	Altitude  *float64 `json:"altitude,omitempty"`
}

func reportJSON(r gometawipe.Report, err error) string {
	if err != nil {
		return "null"
	}
	var loc *location
	if p := r.Location; p != nil {
		loc = &location{p.Latitude, p.Longitude, p.Altitude}
	}
	data, err := json.Marshal(struct {
		gometawipe.Report
		Location *location `json:"location"`
	}{r, loc})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func process(_ js.Value, args []js.Value) (result any) {
	defer func() {
		if recover() != nil {
			result = map[string]any{"error": "Could not process this file."}
		}
	}()
	input := make([]byte, args[0].Length())
	js.CopyBytesToGo(input, args[0])
	return processBytes(input)
}

func processBytes(input []byte) map[string]any {
	before, detectErr := gometawipe.Detect(input)
	clean, err := gometawipe.Clean(input)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	if err := gometawipe.VerifyClean(clean); err != nil {
		return map[string]any{"error": "Could not verify the cleaned file."}
	}
	after, afterErr := gometawipe.Detect(clean)
	profile := before.ColorProfile
	losesProfile := detectErr != nil || (profile != "" && profile != "sRGB" && (afterErr != nil || profile != after.ColorProfile))
	losesGainMap := before.GainMap && (afterErr != nil || !after.GainMap)
	embedded := false
	if afterErr == nil && bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(clean, []byte("\ufeff"))), []byte("<")) {
		for _, field := range after.Details {
			if field.Name == "SVG embedded images" {
				embedded = true
				break
			}
		}
	}
	out := js.Global().Get("Uint8Array").New(len(clean))
	js.CopyBytesToJS(out, clean)
	// Browsers offer crypto.subtle only on HTTPS and localhost, so hash here.
	original, cleaned := sha256.Sum256(input), sha256.Sum256(clean)
	res := map[string]any{"sha256": hex.EncodeToString(original[:]), "cleanSHA256": hex.EncodeToString(cleaned[:]), "report": reportJSON(before, detectErr), "remaining": reportJSON(after, afterErr), "clean": out, "same": bytes.Equal(input, clean), "losesProfile": losesProfile, "losesGainMap": losesGainMap, "embedded": embedded}
	if detectErr != nil {
		res["detectError"] = detectErr.Error()
	}
	return res
}
