# Development

## Go checks

```sh
go test ./...
go vet ./...
GOOS=js GOARCH=wasm go vet ./cmd/wasm
go test -race ./...
go test -fuzz=FuzzClean -fuzztime=30s .
go test -bench=BenchmarkPNG -benchmem .
go -C tools tool golangci-lint run --config ../.golangci.yml ../...
go -C tools tool govulncheck ../...
```

The linter and vulnerability scanner have their own module in `tools`, so the library
still has no dependencies.

## Web app

The web app lives in `web` and `cmd/wasm`. It is plain JavaScript with no runtime
packages. The browser tests need Node.js. Build the app, run the tests, then serve it at
<http://localhost:8000> with:

```sh
web/build.sh
(cd web/test && npm ci && npx playwright install && npm test)
python3 -m http.server -d web/dist
```

The worker reads video slices with `FileReaderSync`. Go hashes the original
incrementally. The cleaned Blob refers to unchanged parts of the original file
and stores only the changed parts. The worker verifies the assembled
copy before making it available. Browser tests build videos in memory and
exercise downloads even when the browser cannot decode the sample.

GitHub Pages deploys the app from `main` after CI passes. The footer version comes from
the Git tag. Commits after a release show that tag with `-dev`, and the full build name when you point at it.

## Releases

Releases use [Semantic Versioning
2.0.0](https://semver.org/spec/v2.0.0.html) with Git tags such as `v0.5.0`.

Pull requests and pushes to `main` run the linter, the vulnerability scan, the Go tests on Linux and the browser tests.
Releases also test Windows and ARM. Manual runs add macOS, so start one with `gh workflow run ci.yml`
before a release that changes how files are read or written. Pushing a version tag runs all of them,
then builds the binaries, attests them and creates the GitHub release. The notes come from
the section for that version in `CHANGELOG.md`, so add one before tagging.
