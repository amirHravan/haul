#!/bin/sh
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
version=$(cat VERSION)
revision=$(git rev-parse HEAD)
upgrade=${version%.*}.$((${version##*.} + 1))
python3 tests/docs.py
python3 packaging/notices.py > "$tmp/notices"
cmp THIRD_PARTY_NOTICES.txt "$tmp/notices"
for build in a b; do
    VERSION="$version" REVISION="$revision" OUT="$tmp/$build" sh packaging/release.sh
    (cd "$tmp/$build" && sha256sum -c ./*.sha256)
done
diff -r "$tmp/a" "$tmp/b"
VERSION="$upgrade" REVISION="$revision" OUT="$tmp/upgrade" sh packaging/release.sh
mkdir -p "$tmp/root/var/lib/dpkg" "$tmp/archive" "$tmp/root/home/test/.local/share/haul"
touch "$tmp/root/var/lib/dpkg/status"
export XDG_DATA_HOME="$tmp/root/home/test/.local/share"
echo keep > "$XDG_DATA_HOME/haul/sentinel"
tar -xzf "$tmp/a/"*.tar.gz -C "$tmp/archive"
for build in a upgrade b; do
    pkg=$(echo "$tmp/$build/"*.deb)
    # Simulate the package lifecycle in an isolated dpkg database. The
    # host supplies aria2 for runtime tests outside this disposable root.
    fakeroot dpkg --root="$tmp/root" --log="$tmp/dpkg.log" --ignore-depends=aria2 --install "$pkg"
    expected=$version
    if [ "$build" = upgrade ]; then expected=$upgrade; fi
    test "$(dpkg-deb -f "$pkg" Version)" = "$expected"
    test "$(dpkg-deb -f "$pkg" Maintainer)" = "$(cat packaging/maintainer)"
    test "$(dpkg-deb -f "$pkg" Architecture)" = "$(go env GOARCH)"
    test "$("$tmp/root/usr/bin/haul" version)" = "haul $expected $revision"
    test "$(cat "$XDG_DATA_HOME/haul/sentinel")" = keep
done
diff -r "$tmp/archive/usr" "$tmp/root/usr"
cmp internal/desktop/icons/haul-tray.png "$tmp/root/usr/share/icons/hicolor/64x64/apps/haul-notification.png"
doc="$tmp/root/usr/share/doc/haul"
python3 tests/docs.py "$doc"
for file in LICENSE NOTICE THIRD_PARTY_NOTICES.txt config.example.toml; do
    cmp "$file" "$doc/$file"
done
"$tmp/root/usr/bin/haul" completion bash | bash -n
if command -v zsh >/dev/null; then "$tmp/root/usr/bin/haul" completion zsh | zsh -n; fi
