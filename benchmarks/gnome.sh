#!/bin/sh
# Run GNOME's real AppIndicator watcher on an isolated headless display.
set -eu
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export XDG_CONFIG_HOME="$root" XDG_CACHE_HOME="$root" XDG_DATA_HOME="$root"
export XDG_STATE_HOME="$root" XDG_RUNTIME_DIR="$root"
export HAUL_PRIVATE_BUS=1 HAUL_GNOME=1 GSETTINGS_BACKEND=memory
unset DISPLAY WAYLAND_DISPLAY SESSION_MANAGER
dbus-run-session -- sh -ec '
 HOME="$XDG_RUNTIME_DIR" gnome-shell --mode=ubuntu --headless --wayland --no-x11 --virtual-monitor=1280x720 >"$XDG_RUNTIME_DIR/gnome.log" 2>&1 &
 pid=$!
 trap "kill $pid 2>/dev/null || true" EXIT
 if ! python3 benchmarks/resources.py ./bin/haul; then
     tail -20 "$XDG_RUNTIME_DIR/gnome.log"
     exit 1
 fi
'
