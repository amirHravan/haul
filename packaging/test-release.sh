#!/bin/sh
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for build in a b; do
    VERSION=1.0.0 OUT="$tmp/$build" sh packaging/release.sh
    (cd "$tmp/$build" && sha256sum -c ./*.sha256)
done
diff -r "$tmp/a" "$tmp/b"
VERSION=1.0.1 OUT="$tmp/upgrade" sh packaging/release.sh
mkdir "$tmp/data"
echo keep > "$tmp/data/queue"
export XDG_DATA_HOME="$tmp/data"
for build in a upgrade b; do
    dpkg-deb -x "$tmp/$build/"*.deb "$tmp/root"
    cmp internal/desktop/icons/haul-tray.png "$tmp/root/usr/share/icons/hicolor/64x64/apps/haul-notification.png"
    expected=1.0.0
    if [ "$build" = upgrade ]; then expected=1.0.1; fi
    test "$("$tmp/root/usr/bin/haul" version)" = "haul $expected unknown"
    test "$(cat "$tmp/data/queue")" = keep
done
"$tmp/root/usr/bin/haul" completion bash | bash -n
if command -v zsh >/dev/null; then "$tmp/root/usr/bin/haul" completion zsh | zsh -n; fi
