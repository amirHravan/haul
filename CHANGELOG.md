# Changelog

## v1.0.0

First Linux release. Haul keeps downloads in a persistent queue that can be controlled from a terminal, a script or the desktop tray.

### Highlights

- Background HTTP and HTTPS downloads with checkpoint recovery, source validation, optional SHA-256 and detached GPG verification.
- Keyboard search, combined filters, batch actions, playlist scheduling and per-file bandwidth limits.
- Live transfer details, speed history, desktop notifications and an optional systemd user service.
- Optional yt-dlp imports, YouTube playlists, Zen authentication and cleanup of verified media workspaces.
- JSON status, shell completions and a wait mode for automation.

### Before installing

- Install aria2 separately. Download destinations must support hard links.
- Interrupted media requires an explicit restart. Media transfers require unlimited rates.
- Keep the client and daemon on the same version. Back up existing queues offline before upgrading from a development build.

See [installation and rollback](docs/install.md) and the [user guides](docs/README.md).
