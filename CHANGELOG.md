# Changelog

## v0.5.0 - 2026-12-31

Initial release. GoMetaWipe shows and removes metadata without re-encoding. It is a web app, a CLI and a Go library
that uses only the standard library.

- Images: JPEG, PNG, WebP, GIF, SVG, HEIC, AVIF and JPEG XL. iPhone photos keep their HDR brightness data.
- Video: MOV, MP4, M4V, WebM and MKV.
- Audio: MP3, M4A, AAC, FLAC, WAV, AIFF, Ogg Vorbis and Opus.
- Removes locations, dates, device details, names, comments, cover pictures, AI prompts and C2PA Content Credentials.
- Reports list what a file holds, including any watermark it declares. Watermarks in the picture or sound stay.
- The web app works in the browser without uploading files, and exports reports as PDF or JSON.
- The CLI cleans single files and whole folders.
- Downloads for Linux, macOS and Windows come with checksums and a signed record that GitHub built them.
