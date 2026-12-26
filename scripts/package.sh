#!/bin/sh
# Makes the file that users download: Saya with a ready Caldera behind it, so
# that no user has to compile anything.
#   scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" dist
# CALDERA_FOLDER is a checkout of the commit named in internal/basalt/basalt.go
# in which ./scripts/install.sh --arch "gfx1030;gfx1100" --models
# "qwen4exp;museglimmer" --skip-doctor has run.
set -eu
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
cat "$work/saya" "$work/caldera.zip" > "$out/Saya"
chmod 755 "$out/Saya"
# For desktops that refuse to start a downloaded program, an archive keeps it runnable.
tar -C "$out" --owner=0 --group=0 -czf "$out/Saya.tar.gz" Saya
ls -l "$out"
