#!/bin/sh
# Makes Saya.tar.gz: Saya with a ready Caldera behind it, so that its users
# do not have to compile anything. The archive keeps the permission to run,
# which a program downloaded on its own loses, so the same double click works
# on every desktop. No release publishes it at present: releases ship the
# AppImage and the CachyOS package, which build Caldera on the computer.
#   scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" dist
# CALDERA_FOLDER is a checkout of the commit named in internal/basalt/basalt.go
# in which ./scripts/install.sh --arch "gfx1030;gfx1100" --models
# "qwen4exp;museglimmer" --skip-doctor has run.
set -eu
if [ $# -ne 3 ]; then
	echo 'usage: scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" OUT_FOLDER (see the top of this script)' >&2
	exit 2
fi
cd "$(dirname "$0")/.."
caldera=$1 chips=$2 out=$3
commit=$(sed -n 's/.*calderaVersion *= *"\([0-9a-f]\{40\}\)".*/\1/p' internal/basalt/basalt.go)
[ "$(git -C "$caldera" rev-parse HEAD)" = "$commit" ] || { echo "that is not Caldera $commit" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/c/bin" "$out"
git -C "$caldera" archive HEAD | tar -x -C "$work/c" --exclude=tests --exclude=docs --exclude=assets --exclude=.github
cp -R "$caldera/data" "$work/c/"
for f in basalt basalt-bench basalt-device basalt-vision; do
	strip -o "$work/c/bin/$f" "$caldera/bin/$f"
	chmod 755 "$work/c/bin/$f"
done
(cd "$work/c" && find . -name __pycache__ -prune -o -type f -print | LC_ALL=C sort | sed 's|^\./||' | zip -q -X -9 "$work/caldera.zip" -@)
printf 'caldera %s %s\n.\n' "$commit" "$chips" | zip -q -z "$work/caldera.zip" >/dev/null
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$work/saya" ./cmd/saya
mkdir "$work/out"
cat "$work/saya" "$work/caldera.zip" > "$work/out/Saya"
chmod 755 "$work/out/Saya"
tar -C "$work/out" --owner=0 --group=0 -czf "$out/Saya.tar.gz" Saya
(cd "$out" && sha256sum Saya.tar.gz | tee Saya.tar.gz.sha256)
