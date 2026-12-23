#!/bin/sh
set -eu
version=${VERSION:-0.0.0}
revision=${REVISION:-unknown}
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-1704067200}
arch=$(go env GOARCH)
name=haul_${version}_linux_${arch}
out=${OUT:-dist}
mkdir -p "$out"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
CGO_ENABLED=0 make install BIN="$root/haul" PREFIX="$root/usr" GOFLAGS="-trimpath -buildvcs=false" VERSION="$version" REVISION="$revision"
mkdir -p "$root/usr/share/doc/haul"
cp README.md config.example.toml "$root/usr/share/doc/haul"
tar --sort=name --mtime="@$SOURCE_DATE_EPOCH" --owner=0 --group=0 --numeric-owner -C "$root" -cf "$root/haul.tar" usr
gzip -nc "$root/haul.tar" > "$out/$name.tar.gz"
rm "$root/haul" "$root/haul.tar"
mkdir -p "$root/DEBIAN"
chmod 755 "$root"
cat >"$root/DEBIAN/control" <<CONTROL
Package: haul
Version: $version
Architecture: $arch
Maintainer: Haul contributors <maintainers@example.invalid>
Depends: aria2
Suggests: gnupg, yt-dlp, ffmpeg, libnotify-bin
Description: Keyboard-first persistent download manager
CONTROL
find "$root" -exec touch -d "@$SOURCE_DATE_EPOCH" {} +
dpkg-deb --root-owner-group --build "$root" "$out/$name.deb"
(cd "$out" && sha256sum "$name.tar.gz" "$name.deb" > "$name.sha256")
