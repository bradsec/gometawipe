# GoMetaWipe

<img src="web/banner.svg" alt="GoMetaWipe" width="588" height="156">

[![CI](https://github.com/bradsec/gometawipe/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/bradsec/gometawipe/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/bradsec/gometawipe)](https://github.com/bradsec/gometawipe/releases/latest)
[![Go 1.27.5](https://img.shields.io/badge/go-1.27.5-00ADD8?logo=go&logoColor=white)](go.mod)
[![Dependencies: none](https://img.shields.io/badge/dependencies-none-brightgreen)](go.mod)
[![Licence: MIT](https://img.shields.io/badge/licence-MIT-green)](LICENSE)

GoMetaWipe is a web app, CLI and Go library for removing metadata before publishing images, videos and audio.

## Web app

**Web app: <https://bradsec.github.io/gometawipe/>**

Use the web app to inspect and clean images, videos and audio in your browser, without installing or
uploading anything. For whole folders, use the CLI.

Choose, drop or paste one or more files. The app lists what each one reveals, such as
its location, owner, camera, dates, AI prompts and C2PA Content Credentials. Switch
between the original and the cleaned copy, then download copies one at a time or as a zip.

It uses this Go library compiled to WebAssembly, so it cleans files exactly as the CLI
does. Files are processed on your device. The page's security policy blocks it from
sending data to any other site. If a file holds GPS coordinates, the page shows them
with a Google Maps button. It warns you first, and Google receives the location only if you
continue. You can export the findings as a PDF
through the browser's print window, or save them as JSON. Both include the coordinates, and the page says so.

## Requirements

The browser needs WebAssembly and a version from 2024 or later. It accepts videos and
M4A, WAV, AIFF and FLAC files up to 2 GiB each, and images and other sound files up to 128 MiB. Phones can run out of
memory sooner. ZIP downloads must be smaller than 4 GiB including headers.
If a browser cannot show or play a file, as with HEIC photos in most browsers, you can still download the cleaned copy.

To build the CLI, use Go 1.27.5 or newer. Go 1.21 and later download that toolchain automatically
unless `GOTOOLCHAIN` is set to `local`.

## Installation

Releases have downloads for Linux, macOS and Windows on the
[releases page](https://github.com/bradsec/gometawipe/releases). Check the file against
`SHA256SUMS` and unpack it. `gh attestation verify FILE --repo bradsec/gometawipe` confirms
that GitHub built it from this repository. The programs are not signed, so macOS and Windows
can warn about them or block them. Installing with Go avoids that.
Choose `amd64` for Intel and AMD processors, `arm64` for Apple silicon and other
64-bit ARM systems, or Linux `arm` for 32-bit Raspberry Pi systems.

To install the CLI with Go:

```sh
go install github.com/bradsec/gometawipe/cmd/gometawipe@latest
```

## Quick start

Run `gometawipe photo.jpg` to save `photo_clean.jpg` beside the original.
The CLI runs locally, leaves the source untouched unless you pass `-overwrite`, and copies compressed
data without recompression. It removes ordinary camera metadata as well as
embedded Content Credentials and generator prompts. It does not detect or
remove watermarks in the picture or sound; see [Limitations](#limitations).

## Usage

### Cleaning

| Command | Result |
| --- | --- |
| `gometawipe photo.jpg` | `photo_clean.jpg` next to the original |
| `gometawipe photos/` | `photos_clean/` next to the folder, with the same subfolders |
| `gometawipe *.jpg` | A `_clean` copy next to each file |
| `gometawipe photo.jpg new.jpg` | `new.jpg`, if that path does not exist yet |
| `gometawipe photos/ cleaned` | `cleaned/`, if that path does not exist yet |
| `gometawipe photos/ -out cleaned` | `cleaned/`, new or existing |
| `gometawipe photos/ -overwrite` | Originals replaced |

If the second path already exists, GoMetaWipe treats it as another input.
Use `-out` to write into an existing folder. Only `-overwrite` replaces
originals, and you cannot undo it. The CLI verifies every cleaned copy.
It streams videos and M4A, WAV, AIFF and FLAC files from disk. Other files and standard input are limited to 128 MiB.

See [cleaning options](docs/reference.md#cleaning) for path rules, permissions,
standard input and output, and exit codes.

### Read-only checks

`-check` prints a human-readable inspection of files or directories and leaves
source files unchanged. Use `-detect` for single-file JSON.

Keep reports private. Free text can reveal names, filenames and prompts.
See [inspection examples](docs/reference.md#read-only-checks) and the
[JSON fields and detection limits](docs/reference.md#detection).

### What gets removed

GoMetaWipe cleans JPEG, PNG, WebP, GIF, SVG, HEIC, AVIF and JPEG XL, including animated PNG and WebP. Depending on the
format, it removes EXIF, GPS, XMP, IPTC, comments, prompts, C2PA credentials,
colour profiles and editor data. JPEG and WebP retain EXIF orientation.
iPhone JPEG and HEIC photos also retain their HDR gain map, a small greyscale copy of the picture.
If you blurred or covered something, the map may still show it.
PNG loses orientation, and videos lose any ICC colour profile. Colours can change with some profiles.

For MOV, MP4, M4V and M4A, all three tools keep the original video and audio
samples and file size. They remove location and camera tags, timestamps and
extra tracks, including subtitles, chapters and telemetry.

For WebM and MKV, they do the same, but keep every track, including subtitles.

For MP3, AAC, FLAC, WAV, AIFF, Ogg Vorbis and Opus, it removes tags, cover pictures, lyrics, recorder
details and C2PA credentials, and leaves the encoded sound alone. That includes what AI
music tools add to a file, such as the C2PA record and "made with suno" comment from Suno, prompts and
workflows from ComfyUI, and the `AIGC` label that China requires.

See the [format table](docs/reference.md#what-gets-removed) and
[orientation and colour guide](docs/reference.md#orientation-and-colour).

### Go integration

From your application module, run
`go get github.com/bradsec/gometawipe@latest`. For a sibling checkout, first run
`go mod edit -replace=github.com/bradsec/gometawipe=../gometawipe`.

```go
package publish

import "github.com/bradsec/gometawipe"

func PrepareImage(encoded []byte) ([]byte, error) {
    cleaned, err := gometawipe.Clean(encoded)
    if err != nil {
        return nil, err
    }
    if err := gometawipe.VerifyClean(cleaned); err != nil {
        return nil, err
    }
    return cleaned, nil
}
```

See the [Go reference](docs/reference.md#go-integration) for verification,
errors, GPS data, upload limits and streaming PNGs and videos.

## Limitations

**Trimmed parts can remain inside a video.** Anyone can recover them. Export
the video again in an editor to remove them before sharing.

Fragmented and encrypted movies are unsupported, as are MOV files without a video track. Video cleaning leaves the picture and audio intact,
including camera sensor fingerprints. It blanks labels, IDs and encoder settings
inside H.264, HEVC and AV1 streams.

TIFF, camera RAW, AVI and WMA files are unsupported, as are HEIC and AVIF image sequences.
Export them to another format first. SVG cleaning does **not** make active content
safe to display. The CLI warns when an SVG contains embedded images that it could not clean. Those images, visible text, external records, sidecars,
filenames and identifying details in pixels can still disclose information.
Keep the original if you need to verify a signature later.

**GoMetaWipe removes metadata, not watermarks.** Removing a watermark means changing the
picture or sound, and GoMetaWipe never does that. These remain after cleaning:

- visible marks, such as the Gemini sparkle, a Kling logo or an "AI generated" label
- invisible watermarks, such as SynthID
- camera sensor patterns

It cannot detect them either: a watermark mention in a report comes from metadata, not
from analysing the picture or sound. Cleaning removes the mention, not the watermark.
The web app lists watermarks that a file says it has, and marks them "Not removed".

Audio works the same way. Google Lyria adds a SynthID watermark to the sound itself, ElevenLabs has a watermark
of its own, and Suno's credentials refer to a fingerprint of the song. Cleaning removes none of these.
Some services restrict removing their labels to hide where a song came from, so check their terms.

Services can also recognise an image without its metadata, by matching it
against stored fingerprints or using AI classifiers. Provenance and
watermarking methods change quickly, and newer or undocumented ones may not be
recognised. A cleaned file or a report with no findings does not show that an
image is anonymous, untraceable or free of AI generation.

## Development

From a checkout, build the CLI and clean a file or a folder.

```sh
go build -o gometawipe ./cmd/gometawipe
./gometawipe photo.jpg      # saves photo_clean.jpg
./gometawipe photos/        # saves copies in photos_clean/
```

Run `go test ./...` to test the Go code. See the [development guide](docs/development.md)
for additional checks, web app builds, browser tests and releases.

## Support

If you find this useful, please consider starring the repository. It helps others discover the project. You can also show your support for the development of this project through [Ko-fi](https://ko-fi.com/bradsec).

[Report a problem](https://github.com/bradsec/gometawipe/issues).

## Credits and acknowledgements

- **Archivo** by [The Archivo Project Authors (Omnibus-Type)](https://github.com/Omnibus-Type/Archivo),
  [SIL Open Font License 1.1](web/fonts/archivo-OFL.txt). Used in the web app.
- **TermBlock**, the heading font, is based on Aardvark, a freeware TheDraw font.
  See the [font notes](web/fonts/termblock.txt) in `web/fonts`.
- **wasm_exec.js** by [The Go Authors](https://github.com/golang/go),
  [BSD 3-Clause](https://go.dev/LICENSE). It runs the Go code in the browser.
  The web app build copies it from the Go toolchain.
- The example photo is a public domain [elephant seal photo](https://commons.wikimedia.org/wiki/File:Piedras_Blancas_Elephant_Seal_Rookery_(29063156566).jpg)
  from Wikimedia Commons.

## Licence

[MIT](LICENSE)
