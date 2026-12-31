#!/bin/sh
# Builds the files of a release: basalto_<version>_<os>_<arch>.tar.gz and
# basalto_<os>_<arch>.tar.gz (for the "latest" download links), each with only
# the program, README.md and LICENSE, plus checksums.txt.
#
#   scripts/release.sh 0.3.1 dist
#
# macOS and Linux only: Basalto isn't tested on Windows.
set -eu
version=${1:?usage: scripts/release.sh <version without v> <out dir>}
out=${2:?usage: scripts/release.sh <version without v> <out dir>}
cd "$(dirname "$0")/.."
rm -rf "$out"
mkdir -p "$out"
for p in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
	os=${p%/*}
	arch=${p#*/}
	name=basalto_${os}_${arch}
	mkdir "$out/$name"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -X github.com/atlana-ai-hq/atlana-basalto/internal/cli.Version=$version" \
		-o "$out/$name/basalto" ./cmd/basalto
	cp README.md LICENSE "$out/$name/"
	tar czf "$out/$name.tar.gz" -C "$out" "$name"
	cp "$out/$name.tar.gz" "$out/basalto_${version}_${os}_${arch}.tar.gz"
	rm -r "$out/$name"
done
cd "$out"
if command -v sha256sum >/dev/null; then sha256sum ./*.tar.gz; else shasum -a 256 ./*.tar.gz; fi | sed 's|\./||' >checksums.txt
