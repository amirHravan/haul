# Install and upgrade Haul

[Haul documentation](README.md)

Haul runs on Linux. Install aria2 with JSON-RPC support and keep `aria2c` on the daemon's PATH. On Ubuntu use `sudo apt install aria2`. Use a download directory on a filesystem that supports hard links. FFmpeg, ffprobe and yt-dlp are optional [media tools](media.md).

## From a release package

For an existing installation, follow [upgrade and rollback](#upgrade-and-rollback) before replacing any files. Choose the architecture reported by `dpkg --print-architecture`. The following example uses amd64. Download the Debian package, tar archive and checksum file for the same version into an empty directory. Verify the checksum file against a trusted release source, then run

```sh
(
  set -eu
  sha256sum -c haul_1.0.0_linux_amd64.sha256
  sudo apt install ./haul_1.0.0_linux_amd64.deb
  haul version
  haul doctor
)
```

Both checks must report OK. To use the archive instead, extract it under your user prefix. The archive contains a top-level `usr/` tree.

```sh
(
  set -eu
  sha256sum -c haul_1.0.0_linux_amd64.sha256
  mkdir -p "$HOME/.local"
  tar -xzf haul_1.0.0_linux_amd64.tar.gz --strip-components=1 -C "$HOME/.local"
  "$HOME/.local/bin/haul" version
)
```

## From source

Install Make and Go 1.26 or newer. From the repository root run

```sh
make install
export PATH="$HOME/.local/bin:$PATH"
haul doctor
haul
```

The default prefix is `~/.local`. Put its bin directory on your shell's PATH permanently if needed. A normal development build identifies itself as `dev`. For a versioned build, follow the [release guide](releasing.md).

## Service and tray

Opening Haul starts the daemon on demand. For login startup on a systemd desktop, run `haul service install`. It writes a user unit pointing to the current executable. Use `haul service status` to check it and `haul service uninstall` to stop and remove the unit. Files and history remain.

Closing the terminal interface with **q** leaves the daemon running. Choose **Hide tray** to close the tray icon. Desktop notifications require `notify-send`. GNOME needs an AppIndicator extension for tray support. Check `haul doctor` if the tray is missing.

## Upgrade and rollback

1. Check `command -v haul` and `systemctl --user cat haul.service` for an older installation shadowing the new binary. Keep a copy of the old binary or package.
2. Let media jobs finish. Pause direct transfers and wait until checkpointing finishes. Stop the service with `systemctl --user stop haul.service`. For a detached daemon, send SIGTERM to the specific Haul daemon PID and wait for exit. Opening a client can start it again.
3. With the daemon offline, back up the complete Haul data and configuration directories. Defaults are `~/.local/share/haul` and `~/.config/haul`. Respect `XDG_DATA_HOME` and `XDG_CONFIG_HOME`. Keep the hidden staging directories beside unfinished downloads. Protect the backups as private data.
4. Install the new version using the same method. Start the service with `systemctl --user start haul.service`. If the executable moved, run `haul service install` from the new location. Check `haul version`, `haul doctor` and `haul list` before resuming jobs.
5. To roll back, stop the daemon again. Preserve newer data separately and restore the previous package and matching offline backup. Review any files changed since the backup before starting. Older daemons can ignore newer verification and media fields.

See [recovery](recovery.md) for expired links, damaged checkpoints and service logs.
