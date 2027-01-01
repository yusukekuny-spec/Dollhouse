#!/usr/bin/env bash
# Packs a built Caldera into a zip that Saya's packages carry behind the
# program, so that people with one of its cards do not have to compile it.
#   scripts/caldera-zip.sh CALDERA_FOLDER "gfx1030 gfx1100" caldera.zip
# CALDERA_FOLDER comes from scripts/build-caldera.sh, or is a checkout of the
# commit in internal/pin/engines.json in which ./scripts/install.sh has run.
set -euo pipefail
[[ $# -eq 3 ]] || { echo 'usage: scripts/caldera-zip.sh CALDERA_FOLDER "gfx1030 gfx1100" OUT.zip' >&2; exit 2; }
out=$(realpath -m "$3") caldera=$(realpath "$1") chips=$2
cd "$(dirname "$0")/.."
commit=$(python3 -c 'import json; print(json.load(open("internal/pin/engines.json"))["engines"]["caldera"]["version"])')
[[ $(git -C "$caldera" rev-parse HEAD) == "$commit" ]] || { echo "that is not Caldera $commit" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/c/bin"
git -C "$caldera" archive HEAD | tar -x -C "$work/c" --exclude=tests --exclude=docs --exclude=assets --exclude=.github
cp -R "$caldera/data" "$work/c/"
for f in basalt basalt-bench basalt-device basalt-vision; do
	strip -o "$work/c/bin/$f" "$caldera/bin/$f"
	chmod 755 "$work/c/bin/$f"
done
rm -f "$out"
(cd "$work/c" && find . -name __pycache__ -prune -o -type f -print | LC_ALL=C sort | sed 's|^\./||' | zip -q -X -9 "$out" -@)
printf 'caldera %s %s\n.\n' "$commit" "$chips" | zip -q -z "$out" >/dev/null
ls -l "$out"
