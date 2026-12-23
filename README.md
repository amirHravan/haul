# Haul

Haul is a keyboard-driven download manager for Linux. Start a download in the terminal, close the interface with **q**, and reopen `haul` later to check progress. A background daemon keeps the queue running.

- **Recover direct downloads** from checkpoints. Haul asks before downloading saved ranges again for verification.
- **Organize a queue** with playlists, recurring windows, per-file limits and a shared bandwidth cap.
- **Verify files** with SHA-256 or detached GPG signatures before publication.
- **Import media** with optional yt-dlp and FFmpeg support, including YouTube playlists and opt-in Zen authentication.

## Quick start

From a source checkout with Go 1.26+, Make and `aria2c` on PATH, run

```sh
make install
export PATH="$HOME/.local/bin:$PATH"
haul doctor
haul
```

Press **a**, paste a direct URL and press **Enter** to review it. Press **Enter** again to enqueue. **Space** pauses or resumes a direct transfer. **?** shows shortcuts.

For automatic startup at login, run `haul service install` on a systemd desktop. See [installation and upgrades](docs/install.md) for Linux package instructions.

## Documentation

| Task | Guide |
|---|---|
| Search, filter, schedule or remove jobs | [Using the queue](docs/downloads.md) |
| Set bandwidth limits, themes or notifications | [Settings](docs/settings.md) |
| Import a playlist or reclaim temporary space | [Media](docs/media.md) |
| Recover a partial download or replace an expired link | [Recovery](docs/recovery.md) |
| Script downloads and check exit codes | [Command line](docs/cli.md) |
| Build, test or prepare a release | [Development](docs/development.md) · [Release workflow](docs/releasing.md) |

[Documentation index](docs/README.md) · [Changelog](CHANGELOG.md)

## License

Haul is licensed under [Apache-2.0](LICENSE). See [NOTICE](NOTICE) and [third-party notices](THIRD_PARTY_NOTICES.txt) for attribution.
