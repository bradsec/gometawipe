// Unzip prints the files in a ZIP as JSON pairs of name and base64 content.
package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"log"
	"os"
)

func main() {
	archive, err := zip.OpenReader(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	var files [][2]any
	for _, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			log.Fatal(err)
		}
		content, err := io.ReadAll(r) // also checks the CRC
		if err != nil {
			log.Fatal(err)
		}
		files = append(files, [2]any{f.Name, content})
	}
	if err := json.NewEncoder(os.Stdout).Encode(files); err != nil {
		log.Fatal(err)
	}
}
