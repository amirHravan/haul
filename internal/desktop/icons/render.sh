#!/bin/sh
# Rebuild packaged artwork with an FFmpeg build that includes librsvg.
set -eu
cd "$(dirname "$0")"
for size in 16 22 24 32 48 64 128 256 512; do
    ffmpeg -v error -y -i haul.svg -vf "scale=$size:$size:flags=lanczos" -frames:v 1 "haul-$size.png"
done

# Use the symbolic H at panel scale. The open arrow and margins show the
# panel through the icon. A thin graphite edge keeps it legible on light panels.
tray=$(mktemp --suffix=.svg)
trap 'rm -f "$tray"' EXIT
sed -e 's/width="16" height="16"/width="256" height="256"/' \
    -e 's/fill="currentColor"/fill="#ecedef" stroke="#101114" stroke-width=".55" stroke-linejoin="round"/' \
    haul-symbolic.svg > "$tray"
ffmpeg -v error -y -i "$tray" \
    -vf "scale=64:64:flags=area" -frames:v 1 haul-tray.png
