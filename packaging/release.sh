#!/bin/sh
set -eu
umask 022
version=${VERSION:-$(cat VERSION)}
revision=${REVISION:-$(git rev-parse HEAD)}
maintainer=$(cat packaging/maintainer)
printf '%s\n' "$version" | grep -Eq '^[0-9]+[.][0-9]+[.][0-9]+$'
printf '%s\n' "$revision" | grep -Eq '^[0-9a-f]{40}$'
test "$(wc -l < packaging/maintainer)" -eq 1
printf '%s\n' "$maintainer" | grep -Eq '^.+ <[^ <>]+@[^ <>]+>$'
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
export GOOS=linux
arch=$(go env GOARCH)
case "$arch" in amd64|arm64) ;; *) echo "Unsupported Linux package architecture: $arch" >&2; exit 1 ;; esac
name=haul_${version}_linux_${arch}
out=${OUT:-dist}
mkdir -p "$out"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
CGO_ENABLED=0 make install BIN="$root/haul" PREFIX="$root/usr" GOFLAGS="-trimpath -buildvcs=false" VERSION="$version" REVISION="$revision"
doc="$root/usr/share/doc/haul"
mkdir -p "$doc/docs"
install -m644 README.md CHANGELOG.md LICENSE NOTICE THIRD_PARTY_NOTICES.txt config.example.toml "$doc/"
printf '%s\n' "$version" > "$doc/VERSION"
for guide in docs/*.md; do
    [ "$guide" = docs/bandwidth-research.md ] || install -m644 "$guide" "$doc/docs/"
done
cat NOTICE LICENSE THIRD_PARTY_NOTICES.txt > "$doc/copyright"
tar --sort=name --mtime="@$SOURCE_DATE_EPOCH" --owner=0 --group=0 --numeric-owner -C "$root" -cf "$root/haul.tar" usr
gzip -nc "$root/haul.tar" > "$out/$name.tar.gz"
rm "$root/haul" "$root/haul.tar"
mkdir -p "$root/DEBIAN"
chmod 755 "$root"
cat >"$root/DEBIAN/control" <<CONTROL
Package: haul
Version: $version
Architecture: $arch
Maintainer: $maintainer
Depends: aria2
Suggests: gnupg, yt-dlp, ffmpeg, libnotify-bin
Description: Keyboard-first persistent download manager
CONTROL
find "$root" -exec touch -d "@$SOURCE_DATE_EPOCH" {} +
dpkg-deb --root-owner-group --build "$root" "$out/$name.deb"
(cd "$out" && sha256sum "$name.tar.gz" "$name.deb" > "$name.sha256")
