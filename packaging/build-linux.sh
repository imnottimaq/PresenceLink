#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
version=${1:-0.1.0}
if [ "${2:-}" != --prepared ]; then
    python3 internal/catalog/catalog.py
fi
test -s internal/catalog/games.tsv
mkdir -p dist
x86_64-w64-mingw32-gcc -Os -s -Wall -Wextra -o cmd/presencelink/winepipe.exe wine/pipe.c -lws2_32
for arch in amd64 arm64; do
    label=$arch
    if [ "$arch" = amd64 ]; then label=x64; fi
    name="PresenceLink-$version-linux-$label"
    dir="dist/$name"
    mkdir -p "$dir"
    GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -tags winehelper -trimpath -ldflags="-s -w -X main.buildVersion=$version -X main.buildChannel=${RELEASE_CHANNEL:-Stable}" -o "$dir/presencelink" ./cmd/presencelink
    cp packaging/linux/presencelink.service LICENSE licenses/*-LICENSE.txt README.md "$dir/"
    install -m 755 packaging/linux/install.sh "$dir/install.sh"
    tar -C dist -czf "dist/$name.tar.gz" "$name"
done
(cd dist && sha256sum "PresenceLink-$version-linux-x64.tar.gz" "PresenceLink-$version-linux-arm64.tar.gz" > SHA256SUMS-linux.txt)
