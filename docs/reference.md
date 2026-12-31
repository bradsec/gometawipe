# GoMetaWipe reference

## Cleaning

Run `gometawipe --help` to see the banner, version and commands. Set `NO_COLOR`
to disable ANSI colours. Redirected help uses plain text.

If the second of two paths already exists, it is treated as another input and
gets its own `_clean` copy. On Windows, GoMetaWipe expands `*` and `?`
itself. Flags can go before or after the paths. Put `--` before paths that start
with a dash.

Each file gets a status line on stderr, followed by a summary. Terminals also
show a progress bar for more than one file.

```text
  cleaned       photos/beach.jpg -> photos_clean/beach.jpg  (12.3 KiB removed)
  failed        photos/broken.png  (unexpected EOF)

Done: 1 cleaned, 1 failed. Removed 12.3 KiB.
```

- **Existing files:** only `-overwrite` replaces files, and only the inputs. If a
  copy already exists, that file is reported as failed and the copy is kept.
- **`-overwrite`:** cannot be undone. Each result is checked, then swapped in
  with a rename, so a failure or interruption keeps the original. Permissions
  are kept. Hard links to the original keep the old contents. An interruption
  can leave a `.gometawipe-*` temporary file.
- **Folders:** scans include subfolders and filter by extension. Symlinks and
  unsupported files, such as TIFF images, are listed as skipped and do not
  change the exit code, unless no supported file is found at all. Files you
  name directly are checked by content.
- **`-out`:** with one input file, a path ending in a supported extension names the
  output file. Otherwise it is a folder, created if needed. With several
  inputs, folders keep their name inside it and files go directly into it.
- **Failures:** other files continue and successful outputs remain.

File contents determine the format. Keep the original extension. The CLI streams videos and M4A, WAV, AIFF and FLAC files
from disk. Other files and standard input are limited to 128 MiB each. Video sent
to standard output needs temporary disk space for a verified copy. Video
counts show non-zero bytes wiped, excluding box type replacements. Mixed
totals add these to the bytes removed from other files. Copies and
mirrored folders never get broader permissions than their originals, but an
existing `-out` folder keeps its own, so choose a private one for private
photos. On Windows, copies take the access rules of their destination folder
instead. Output from standard input gets your default permissions. A forced
termination can leave a partial copy.

A dash means standard input or output.

```sh
./gometawipe - - < generated.png > cleaned.png
./gometawipe -detect - < cleaned.png
```

Windows PowerShell before 7.4 corrupts redirected binary data, so pass file names
there instead. Shell redirection bypasses overwrite protection. Never redirect to the input.
Exit codes are 0 for success, 1 for a processing failure and 2 for invalid usage.
A successful inspection returns 0 regardless of the findings.

## Read-only checks

`-check` prints a human-readable inspection of files or directories and leaves
source files unchanged. Use `-detect` for single-file JSON.

```sh
./gometawipe -check portrait.jpg generated.png
./gometawipe -check photos/ exports/
./gometawipe -check - < photo.jpg
```

Reports include EXIF, GPS and XMP indicators, available camera, serial
number, software, author and timestamp fields, PNG text, JPEG, GIF and SVG comments, SVG
metadata, editor data and embedded images, colour profile and IPTC indicators, C2PA actions,
and the claimed C2PA signer, signing time and software. GPS coordinates are not printed, but
comments and other free text are shown as written. Reports can still reveal names, prompts,
filenames and other private data. Keep them private.

Metadata previews are limited to 32 fields of up to 512 bytes each. Extended
XMP packets are detected without reconstruction. Console reports show up to 128
actions and shorten long values at 1,024 bytes. Use `-detect` for all parsed
actions.

## What gets removed

| Input | Default behaviour |
| --- | --- |
| JPEG, including progressive | Drops EXIF, GPS, timestamps, camera details, thumbnails, XMP, IPTC, ICC, comments, APP11 JUMBF and trailers. Keeps the Adobe colour transform, orientation and the HDR gain map of iPhone photos when present. Replaces common wide-gamut profiles, see below. |
| PNG, including animated | Drops text and compressed text, prompts, EXIF, ICC, gamma, time, caBX and other ancillary chunks except transparency and animation frames. Replaces common wide-gamut profiles. Checks chunk CRCs. |
| WebP, including animated | Removes EXIF, ICC, XMP, C2PA and unknown chunks. Preserves image and alpha data, animation frames and timing, and orientation. Replaces common wide-gamut profiles. |
| GIF | Drops comments and application data including C2PA and XMP. Preserves frames, timing, transparency and standard loop controls. Rejects plain-text and unknown extensions. |
| SVG | Removes metadata elements, RDF, XMP and C2PA elements anywhere in the file, XML comments, processing instructions other than stylesheets, plain DOCTYPE lines and Inkscape, Sodipodi, Illustrator, Sketch and Serif editor data, which can include file paths. Cleans PNG, JPEG, WebP and GIF images embedded as base64, and warns about any it cannot read. Keeps artwork, titles, descriptions, links, scripts and other attributes. Rejects DTD declarations and encodings other than UTF-8 and ASCII. |
| MOV, MP4, M4V | Clears camera and location tags, XMP, header dates, handler and compressor names, ICC profiles, vendor fields and unused media bytes. Removes all tracks except video and audio, including timecode, chapters, subtitles and timed metadata. Blanks user data inside H.264 and HEVC streams, such as Kling's `kling-ai` tag, IDs and encoder settings, and private or AI-labelled metadata inside AV1 streams. Keeps the coded picture and sound, offsets and file size unchanged. |
| M4A, M4B | As for MP4. Also removes cover art, chapters and the store account. Loses the iTunes gapless playback tag. |
| MP3 | Removes ID3v1, ID3v2, APE and Lyrics3 tags at either end or between songs, with their pictures, lyrics, private frames and C2PA. Also drops padding, cut-off frames and up to 64 KiB of unknown data around the sound. Keeps every complete frame, including the Xing or LAME frame that players need for seeking and gapless playback. |
| FLAC | Removes comments, pictures, cue sheets, application data, padding, and ID3 and APE tags. Keeps the stream information, seek table and sound. Keeps the channel mask comment, which says which speakers an unusual file uses. Checks the frame checksums. Keeps zero padding after the sound, because it can be part of the last checksum. |
| WAV | Keeps only the format, sample count and sound. Removes INFO, Broadcast Wave, iXML, GUANO, ID3, XMP, C2PA, `AIGC`, cue points, loops and all other chunks. |
| Ogg Vorbis, Opus | Empties the comments, including pictures, prompts and volume adjustments. Keeps the sound packets and their times. Checks page checksums. |
| AIFF, AIFF-C | Keeps only the format and sound. Removes names, comments, ID3, markers, loops and all other chunks. |
| AAC (ADTS) | Removes ID3 and APE tags. Keeps every frame. |
| HEIC, AVIF | Overwrites EXIF, XMP, C2PA and other metadata items in place, so the picture data does not move. Clears item names and unused bytes, blanks encoder notes, and cuts off data after the picture, such as a motion photo's video. Keeps every picture in the file, including thumbnails, depth maps and HDR gain maps, with the two values an iPhone gain map needs. Rotation is part of the picture. Replaces ICC profiles with generic ones. |
| JPEG XL | Keeps the picture boxes. Removes EXIF, XMP, C2PA, compressed metadata and the data that rebuilds an original JPEG. A bare codestream without a container is unsupported. |
| WebM, MKV | Turns tags, titles, dates, program names, attachments, chapters and unknown elements into empty space, and replaces random track IDs. Blanks notes inside H.264, HEVC and AV1 streams and Vorbis comments. Keeps all tracks, including subtitles, but attached fonts are removed. File size is unchanged. |
| TIFF, RAW, AVI, WMA | Unsupported. Export to another format first. |

Video cleaning rejects fragmented movies, compressed movie headers, encryption,
external media, invalid sample tables and files without a video track. It also rejects several
WebM or MKV files joined into one, several pictures in one block, and labels too large to inspect. MKV tracks
with their own compression or encryption are kept as they are, so notes inside them can remain. The
picture, audio and camera sensor fingerprints remain. So do captions and HDR data
in the stream, encoder names in MPEG-4 Part 2 video and AAC sound, and the settings
note of x264 builds from before 2017 when a decoder needs it to show the picture correctly.

Audio cleaning rejects free-format MP3, MP3 files whose last frame looks like a tag, damaged or
incomplete FLAC and Ogg files, Ogg files with missing pages or several streams, WAV files over 4 GiB or with an unfinished recording, and files with a lot of
unrecognised data around the sound. MP3 frames can still name the encoder, such as `LAME3.100`, and
FLAC keeps a checksum of the original sound. The sound itself can identify a voice, place or device.

Trimming in an editor can leave recoverable footage and sound in the file.
GoMetaWipe preserves these samples and the edits that hide them. Export the
video again in an editor to remove trimmed parts. The web app reads videos and M4A,
WAV, AIFF and FLAC files in slices up to a file size of 2 GiB. Its limit for other files is 128 MiB. ZIP downloads
must fit below 4 GiB including headers. Download larger batches individually.

### Orientation and colour

JPEG and WebP files that rely on an EXIF orientation keep a new EXIF block holding
only that value, so rotated photos still display correctly. `-check` and `-detect`
report this block as EXIF. PNG orientation is discarded.

Colour profiles can name a device or editor, and a calibrated monitor profile can
be close to unique. GoMetaWipe never copies them. It identifies the colour space
from the profile's colour data and then:

| Original profile | Result |
| --- | --- |
| Display P3 or Adobe RGB | Replaced with a small generic profile, so colours still display correctly. It holds no device, creator or real date. |
| sRGB | Removed. Viewers assume sRGB without a profile. |
| Anything else, including ProPhoto, CMYK, greyscale and custom profiles | Removed with a warning, because colours can look different. |

Videos lose any ICC profile, with a warning unless it is sRGB. Their basic colour
settings stay.

Convert images in the last group to sRGB before cleaning to keep their colours,
and keep the originals when using `-overwrite`. PNG `cICP` colour data is handled
the same way. PNG gamma and chromaticity chunks are removed without a warning.

The generic profiles are for accurate colour, not disguise. GoMetaWipe writes
the same bytes every time, so they can show that it processed an image.

iPhone JPEGs can hold an HDR gain map, a small greyscale copy of the picture that says which
areas to brighten on an HDR screen. Without it, photos look duller. GoMetaWipe keeps the
map, removes its metadata, and writes new EXIF, XMP and index blocks that hold only the
values needed to apply it. These show that the photo came from an Apple device, but not
which model. A map with a different shape from the picture is removed, because it can
be left over from before a crop. If someone edited the picture but left the old map in place, the map can
still show a faint outline of the original. The CLI and web app say when a map is kept. To
be safe, export the edited picture as a PNG, then clean that. Other kinds of gain map, such as Ultra HDR from
Android phones, are removed with a warning.

SVG editor data is not rendered, but removing it loses layer names, guides and
live effects when the file is reopened in the editor. Keep the original for editing.

## Detection

`-detect` returns JSON. The report distinguishes a C2PA container marker from
a recognised JUMBF store. It reads EXIF orientation, GPS presence in EXIF and XMP,
XMP indicators, provenance references, watermark mentions and supported CBOR
actions across manifests. `color_profile` is `sRGB`, `Display P3`, `Adobe RGB` or
`unrecognised`, and is absent without a profile. `hdr_gain_map` is true if a JPEG has an HDR gain map of any kind. `manifests` lists each C2PA manifest with
its signer, issuer, algorithm, signing time, software and assertions. Binary values are
shown as hex or as a size, and coordinates as `<coordinate left out>`. Action descriptions can contain sensitive data.
Treat them as untrusted input. Detection never follows references.

For video, `format` is `mov`, `mp4`, `webm` or `mkv`. Detection reads QuickTime keyed metadata,
user data, iTunes tags and XMP. It reports camera details, software, dates,
titles, authors, comments and the number of dropped tracks where available. QuickTime
ISO 6709 locations, `©xyz` and 3GPP `loci` set `gps`. Parsed coordinates are
available through `Report.Location` and omitted from JSON.

For audio, `format` is `mp3`, `m4a`, `aac`, `flac`, `wav`, `aiff` or `ogg`, which includes Opus. Detection reads the tags listed
above, C2PA in ID3 `GEOB` frames, WAV chunks and MP4 boxes, and locations in iXML and GUANO data.
It names cover art without inspecting it, and lists compressed ID3 frames without their contents.

`hidden_video` is true when a retained track has more than one second of
media outside its edit list. Empty edits do not count as played media.
The warning also applies to the cleaned file. A false value cannot rule out
hidden footage, for example when duration information is missing.

The parser reassembles JPEG APP11 fragments and reads C2PA actions v1 and v2.
It does not authenticate signatures, check whether a signer is trusted or establish
which claims are true. It keeps up to 64 manifests, 256 assertions in each, 1,024 actions and 4 MiB
of manifest data per image. JSON assertions nested more than 32 levels deep are skipped.
It can miss malformed or oversized assertions. Compressed PNG text and CBOR
action assertions have a 1 MiB inspection limit each, and compressed text stops
being inspected after about 16 MiB per image. Individual inspected PNG
metadata chunks over 16 MiB cause an error. Local inspection always reports
`pixel_watermark_verdict` as `unknown`. Cleaning can remove a mention of a watermark, but never the
watermark, because that means changing the picture or sound.

## Go integration

- `Clean` returns a new byte slice. It and `Detect` return `ErrUnsupportedFormat`, which
  you can check with `errors.Is`, if the data is not a supported format. `VerifyClean` checks if filtering again
  would change the output. It checks framing, not the compressed media.
- `Detect(encoded)` returns a `Report` without uploading the file. `Report.Location`
  holds the GPS coordinates. Its JSON form leaves them out. Free text in
  credentials can still describe a place in other ways.
- `DetectVideo(src, size)` and `VerifyVideo(src, size)` inspect and verify MOV,
  MP4, M4A, WebM and MKV files through an `io.ReaderAt` without loading the whole file.
  `Report.HiddenVideo` flags potentially recoverable trimmed media.
- `StreamVideo(dst, src, size)` takes an `io.ReaderAt` and the file length in
  bytes. Keep the source unchanged and discard partial output on error.
  The parser limits the movie header (`moov`) to 64 MiB, the file type box
  to 4 KiB, boxes to 250,000 and media chunks to 1,048,576.
- `DetectAudio`, `VerifyAudio` and `StreamAudio` do the same for WAV, AIFF and FLAC files. The cleaned file can be
  shorter than the source.
- `StreamPNG(dst, src)` filters a PNG using bounded memory. It stops at
  IEND and leaves the trailer unread. Discard partial output on any error.

Set upload limits in your application. GoMetaWipe uses only the Go standard
library. It runs no external programs and makes no network requests.
