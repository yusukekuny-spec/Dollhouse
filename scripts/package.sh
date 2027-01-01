#!/bin/sh
# Makes Saya.tar.gz: Saya with a ready Caldera behind it. The archive keeps the
# permission to run, which a program downloaded on its own loses, so the same
# double click works on every desktop. No release publishes it at present:
# releases ship the AppImage and the CachyOS package.
#   scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" dist
# See scripts/caldera-zip.sh for CALDERA_FOLDER.
set -eu
if [ $# -ne 3 ]; then
	echo 'usage: scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" OUT_FOLDER (see the top of this script)' >&2
	exit 2
fi
cd "$(dirname "$0")/.."
out=$3
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/out" "$out"
scripts/caldera-zip.sh "$1" "$2" "$work/caldera.zip"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$work/saya" ./cmd/saya
cat "$work/saya" "$work/caldera.zip" > "$work/out/Saya"
chmod 755 "$work/out/Saya"
tar -C "$work/out" --owner=0 --group=0 -czf "$out/Saya.tar.gz" Saya
(cd "$out" && sha256sum Saya.tar.gz | tee Saya.tar.gz.sha256)
