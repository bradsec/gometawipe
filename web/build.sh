#!/bin/sh
set -eu
CDPATH='' cd -P "$(dirname "$0")/.."
rm -rf web/dist
mkdir web/dist
for file in web/*; do
    case ${file##*/} in
        dist|gen|test|build.sh|node_modules|package*.json|yarn.lock|pnpm-lock.yaml) continue ;;
    esac
    cp -R "$file" web/dist/
done

# A build of exactly a release tag shows that tag. Anything else shows the last tag and "-dev", or "dev" without tags.
version=$(git describe --tags --dirty --match 'v[0-9]*' 2>/dev/null) || version=unknown
if [ "$version" = "$(git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null)" ]; then
    notes=releases/tag/$version
    label=$version
else
    notes=blob/main/CHANGELOG.md
    label=$(git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null) && label=$label-dev || label=dev
fi
sed -e "s|@NOTES@|$notes|" -e "s|@BUILD@|$version|" -e "s|@VERSION@|$label|g" web/index.html > web/dist/index.html

cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" web/dist/
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o web/dist/gometawipe.wasm ./cmd/wasm
go run ./web/gen web/dist/samples
