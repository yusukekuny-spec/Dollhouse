#!/usr/bin/env bash
# Build the current checkout, with engine downloads deferred to first setup.
# CALDERA_ZIP, when set, is a ready Caldera from scripts/caldera-zip.sh that
# the packages carry; without it Caldera is compiled at the first setup.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
version=$(sed -n 's/^const Version = "\([^"]*\)"/\1/p' internal/saya/http.go)
[[ -n $version && $(uname -m) == x86_64 && $(uname -s) == Linux ]]
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p dist
out=$root/dist
target=${1:-both}
case "$target" in appimage|cachyos|both) ;; *) echo "Use appimage, cachyos or both" >&2; exit 2;; esac
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/saya-bin" ./cmd/saya
if [[ -n ${CALDERA_ZIP:-} ]]; then
    unzip -tq "$CALDERA_ZIP"
    cat "$CALDERA_ZIP" >> "$work/saya-bin"
fi
assets=()
if [[ $target != cachyos ]]; then
    download() {
        curl -fLsS --retry 3 "$1" -o "$work/$2"
        echo "$3  $work/$2" | sha256sum --check -
    }
    download https://github.com/AppImage/appimagetool/releases/download/1.9.1/appimagetool-x86_64.AppImage tool ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0
    download https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64 runtime 2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d
    chmod +x "$work/tool" "$work/runtime"
    app=$work/Saya.AppDir
    install -Dm755 "$work/saya-bin" "$app/usr/bin/saya"
    install -m755 packaging/linux/AppRun "$app/AppRun"
    id=io.github.yusukekuny_spec.Saya
    sed 's|^Exec=/usr/bin/saya$|Exec=saya|' packaging/linux/saya.desktop > "$app/$id.desktop"
    install -m644 internal/saya/ui/icon.svg "$app/$id.svg"
    install -Dm644 "$app/$id.svg" "$app/usr/share/icons/hicolor/scalable/apps/$id.svg"
    install -Dm644 "$app/$id.desktop" "$app/usr/share/applications/$id.desktop"
    install -Dm644 -t "$app/usr/share/doc/saya" LICENSE THIRD-PARTY.md
    name="Saya-$version-x86_64.AppImage"
    (cd "$work"; ./tool --appimage-extract >/dev/null
     ARCH=x86_64 VERSION="$version" ./squashfs-root/AppRun --runtime-file "$work/runtime" "$app" "$out/$name")
    chmod +x "$out/$name"
    assets+=("$name")
fi
if [[ $target != appimage ]]; then
    cp packaging/cachyos/{PKGBUILD,saya,saya.service} packaging/linux/saya.desktop README.md LICENSE THIRD-PARTY.md docs/{TECHNICAL,MODULES,READINESS}.md docs/saya-banner.svg "$work/"
    cp internal/saya/ui/icon.svg "$work/saya.svg"
    name="saya-cachyos-$version-1-x86_64.pkg.tar.zst"
    if command -v makepkg >/dev/null; then
        (cd "$work"; PKGEXT=.pkg.tar.zst makepkg --nodeps --clean)
    else
        docker run --rm -v "$work:/input" archlinux:base-devel bash -euc '
            useradd -m builder
            mkdir /home/builder/pkg
            cp /input/{PKGBUILD,saya-bin,saya,saya.service,saya.svg,saya.desktop,README.md,LICENSE,THIRD-PARTY.md,TECHNICAL.md,MODULES.md,READINESS.md,saya-banner.svg} /home/builder/pkg/
            chown -R builder:builder /home/builder/pkg
            cd /home/builder/pkg
            runuser -u builder -- makepkg --nodeps --clean
            cp *.pkg.tar.zst /input/'
    fi
    install -m644 "$work/$name" "$out/$name"
    assets+=("$name")
fi
(cd "$out"; sha256sum "${assets[@]}" > SHA256SUMS)
