# Haul

A keyboard-driven Linux download manager for direct HTTP and HTTPS URLs, with optional yt-dlp media downloads. Run `haul` to open your queue and press `q` to leave downloads running in the background.

## Install

Use Go 1.26 or newer and aria2 with JSON-RPC support. On Ubuntu, install the runtime with `sudo apt install aria2`. The optional desktop integration uses a StatusNotifierItem host such as Ubuntu AppIndicators and `notify-send`.

```sh
make install
haul doctor
haul service install
haul
```

The Makefile installs to `~/.local/bin`. Include that directory in your shell's PATH. The user service starts now and on future logins. Without the service, opening Haul starts a detached daemon on demand. Log out or reboot to end a typical user session. Downloads resume when the daemon starts again, subject to the source checks below.

The tray and notifications share a transparent Haul monogram. The launcher keeps the dark tile. Run
`make install` to install the desktop entry and hicolor icons under your prefix.
Use `haul doctor` to check for a StatusNotifierWatcher. GNOME requires an
AppIndicator extension for the tray. Downloads work without a desktop session.

### Linux packages and upgrades
Run `VERSION=1.0.0 REVISION=$(git rev-parse HEAD) make release` with
GNU tar, gzip and dpkg-deb. Verify the checksum file against a trusted
release source, then run `sha256sum -c haul_1.0.0_linux_amd64.sha256` in
dist and install the matching local deb with apt. GoReleaser v2 configuration
also targets Linux arm64 and RPM. Check `haul version` and `haul doctor`.
For upgrades, pause active transfers, wait for checkpointing, stop the user
service and back up the XDG Haul data and config directories with the daemon
offline. Install the new package and restart the service. To roll back,
stop the service, reinstall the previous package and restore its matching
backup before restarting. Never run old daemons on jobs requiring features
they lack, especially signature verification or media jobs.

## First download

Press **a**, paste the URL and press **Enter**. The review screen lets you set the destination with **d**, pick an existing playlist with **p**, or schedule with **S**. Press **Enter** to enqueue.

For a batch, press **A**, paste one URL per line and press **Ctrl+S**. Invalid URLs and duplicates are excluded. Move with **j/k** and press **Space** to include or exclude individual entries.

| Keys | Action |
|---|---|
| Tab, h/l, left/right | Switch between library and downloads |
| j/k, down/up, g/G | Navigate or jump to an end |
| Space | Pause running or queued targets, otherwise resume manually paused targets, or toggle the focused playlist |
| b | Show file actions and eligible/skipped counts. Use j/k or arrows, Enter to choose, Esc to leave |
| Ctrl+P, comma | Search commands, open settings |
| m | Preview a media page and choose a format |
| Enter | Toggle details, or leave the sidebar |
| v, V | Toggle one mark, or mark all matching downloads (press again to unmark them) |
| /, f, s | Search, filter, cycle sort order |
| p, P | Create a playlist, edit the selected playlist's settings |
| K, J | Move a download earlier or later in its queue |
| S | Schedule the selection or focused playlist |
| r, R | Retry, or discard partial data and start over with confirmation |
| x | Stop and retain partial data |
| d, D | Preview removing records and keeping data, or permanently deleting both |
| t, Ctrl+R | Preview the next theme, reload UI configuration |
| Esc, ?, q | Back or clear marks before filters, help, quit |

File actions use all visible marks, including matching downloads outside the viewport. Hidden marks stay selected. If every mark is hidden, file actions are disabled. Press **Esc** to clear marks and use the cursor again. Press **Esc** again to clear search and filters. Sidebar actions still apply to the focused playlist. Moving and restarting each require a single target.

Press **/** to search as you type. Fuzzy matching favors filenames, then playlists, IDs and URL hosts and paths. Signed queries and fragments are excluded. Use **Up/Down** or **Ctrl+P/N** to move through matches. A wider terminal shows a preview. **Enter** keeps the results and focuses the highlighted job. **Esc** cancels edits and restores the previous selection.

Press **f** to filter. Type a prefix, use **Ctrl+J/K** to browse suggestions and **Tab** to insert one. Combine filters such as `paused .zip @courses >10MiB`. Use **Ctrl+F** to switch between search and filter and **Ctrl+U** to clear the current input. Sorting changes the display. **K/J** changes the download order. On narrow screens **Tab** opens the hidden sidebar.

The details panel shows bytes remaining, ETA, live connections, retries, piece completion and a speed graph. Each piece cell represents a portion of aria2's bitfield. A question mark means the server hasn't provided the total size.

**Enter** toggles the inspector. Average and peak use up to 60 seconds of
TUI samples. Events show changes observed while focused. When aria2 supplies
server data, S1, S2 and so on identify sources within each sample, and #1/S1
is a connection to S1. The total rate covers the file.

Use **Ctrl+P** to find a command, then arrows and Enter to run it.
Press **,** for Settings and **b** for [Bandwidth](#bandwidth). Use arrows and Enter to preview a theme,
switch layout or toggle display options. Esc returns to the queue. Ctrl+R
reloads the config. Set `layout` and `reduced_motion` under `[ui]` to keep
preferences across sessions. Reduced motion hides scrolling graphs.

## Optional media

Install yt-dlp, FFmpeg and ffprobe on the daemon's PATH. Use `haul doctor` to
check availability. Direct HTTP(S) downloads still use aria2. Use **m** in
the queue and enter a page URL, then arrows and Enter to choose a format.
The CLI can preview available format IDs and import up to 100 playlist entries.

```sh
haul media "$PAGE"
haul add --engine yt-dlp "$PAGE" --height 720 --language en --container mkv
haul add --engine yt-dlp "$PAGE" --audio --container mp3
haul add --engine yt-dlp "$PAGE" --format "$FORMAT_ID"
haul add --engine yt-dlp "$PLAYLIST_PAGE" --media-playlist --playlist courses
```

### YouTube with Zen

Press **m**, then **Ctrl+Y** to enable Zen for this import. Paste the HTTPS YouTube playlist URL and press Enter. Confirm the entry count and select **Up to 720p with audio**, best quality, or audio only. Open a Haul playlist first to use its destination and concurrency. A YouTube watch link with a list parameter selects one video. Use the playlist page to import the whole list.

The CLI equivalent for a new course is

```sh
haul playlist create courses --parallel 1 --dir "$HOME/Downloads"
haul add --engine yt-dlp --zen --media-playlist --height 720 --playlist courses "$PLAYLIST_PAGE"
```

For a single video, preview with `haul media --zen "$PAGE"`. The height option sets a maximum. yt-dlp can fall back to a lower resolution. Playlist filenames start with their position.

To configure Zen, put the absolute path of a signed-in Zen profile directory on one line in `~/.config/haul/zen-profile` (mode 0600). Use the profile directory containing `cookies.sqlite`. Haul reads that file path at run time and passes the directory to yt-dlp by file descriptor. The queue stores the Zen choice. Haul does not export cookie values or store the profile path in jobs.

**Cookie access** is opt-in for HTTPS YouTube watch pages, playlists and youtu.be links. yt-dlp's Firefox reader can read all cookies in the profile's default container, including other sites. Use a dedicated Zen profile to isolate the account. Named containers are excluded. Sign in again in Zen if the session expires. Do not combine `--zen` and `--cookies`.

For YouTube, Haul prefers `~/.local/share/haul/youtube/bin/yt-dlp` when installed. It enables Node when available. Install a compatible yt-dlp with its JavaScript components in a private virtual environment using the following commands. The directories above follow XDG config and data overrides.

```sh
python3 -m venv ~/.local/share/haul/youtube
~/.local/share/haul/youtube/bin/python -m pip install --upgrade 'yt-dlp[default]'
```

### Media formats and authentication

Video defaults to MKV and also accepts MP4 or WebM. Audio defaults to MP3
and accepts M4A, Opus or FLAC. An exact format ID selects that stream alone.
For authenticated pages, set `HAUL_MEDIA_COOKIES` to a private Netscape
cookie file (mode 0600, up to 8 MiB) in the preview and daemon environments,
then add `--cookies`. The child receives an in-memory copy. Page URLs and
format choices are stored in the private queue. Shell arguments may be visible
to local processes.

Media jobs follow playlist concurrency and schedules. They require unlimited
global, playlist and file rates and do not use the direct-download network, checksum or signature
settings. Stop with **x**. Interrupted extraction or merging, including a
schedule closing, requires a confirmed **R** restart. This fetches the original
page again for fresh streams. Haul cannot safely resume across formats or
expired stream links. Only completed output with the requested stream type is
eligible for publication.

### Temporary media cleanup

Haul keeps partial media in private `.haul-media-ID-*` folders while a job
is unfinished. Once the final file passes verification, is published and
is saved as completed, Haul removes unchanged temporary streams recorded
for that job. It keeps the finished file and download history.

Press **,** then **c** to preview cleanup across completed media jobs.
Review the paths and estimated space, then press **y** to confirm or **Esc**
to cancel. The CLI equivalent is `haul cleanup` followed by
`haul cleanup --confirm CODE`. The latest preview is valid for five minutes
and can be used once. Preview size is the sum of file lengths. Actual disk
space released can differ.

Older attempts and abrupt shutdowns may leave folders without a recorded
identity. These require a manual preview after completion. Haul skips
changed outputs, unrecognized contents, links and missing destinations.
It checks file identities again at confirmation. Keep the job in history
until cleanup is finished so Haul can identify its destination.

## Playlists and schedules

Enter `courses | 2 | ~/Downloads/courses` in the playlist form. The parallel limit and directory are optional. The scheduler rotates across eligible playlists and standalone files. Within each group the first eligible file goes first. The default is one active file per playlist, three globally, with up to eight connections per file. Actual connections depend on size and server support.

Under `[downloads]`, `connection_budget` limits total reserved connections and `connections_per_host` caps reservations by the original URL hostname across playlists. A zero setting derives the limit from the global defaults. Redirect targets may share infrastructure. Use `haul add --connections 4 URL` for a per-job ceiling. `adaptive_connections = true` reduces reservations for small or unknown sizes. The configured minimum split still applies. Retried transfers back off their connection count.

- `2027-01-10 09:30` starts once, in local time. Missed starts become eligible immediately.
- `02:00-07:00` allows downloads every day during the window.
- `mon,wed,fri 23:00-06:00` runs overnight starting on those days.
- `off` clears a schedule.

Both playlist and file schedules must allow a transfer. Closing a window pauses it. Opening a window preserves manual pauses.

The footer shows what Space will do. Use **b** to pause scheduled downloads or to choose Resume for manually paused and stopped downloads. Actions apply to eligible targets and leave skipped downloads marked. Stopped downloads appear as `cancelled` and stay stopped until you explicitly resume or restart them. With the CLI, use `haul cancel ID` to stop and `haul resume ID` to continue. Resume respects playlist holds, schedules and source validation. Retry applies to failed downloads only.

## Command line

```sh
haul playlist create courses --parallel 2 --dir ~/Downloads/courses
haul schedule --playlist courses --window 23:00-06:00 --days mon,tue,wed
haul add --playlist courses --file urls.txt
haul add --file -
haul add --sha256 "$SHA256" "$URL"
haul list
haul pause "$ID"
haul resume "$ID"
haul schedule "$ID" --at "2027-01-10 09:30"
haul schedule "$ID" --clear
haul playlist set courses --parallel 3
haul playlist retry courses
haul help
```

Use full IDs or unique prefixes, for example `haul pause "$ID1" "$ID2"`. An ambiguous prefix rejects the whole request before any changes. Multiple references to the same job count once. For file actions, Haul reports each target as applied, skipped or failed, then prints totals. Applied means the daemon accepted the change. Checkpointing and transfer work can still be in progress. Missing IDs fail individually and ineligible jobs are skipped. Either outcome gives a nonzero exit status. In the TUI, successful targets are unmarked and the rest stay marked for review.

Bulk import remains atomic. Invalid or duplicate URLs reject the whole import. `haul add --file -` reads from stdin until EOF.

### Automation and verification

`haul URL` works like `haul add URL`. Add `--wait` to wait for the new IDs.
Exit 0 means success, 1 a command error or partial action, and 2 a waited
download failed, stopped or disappeared. Paused jobs keep waiting.
`haul status --json`, `haul add URL --json --wait` and `haul pause ID --json`
emit IDs, job status and per-target results without raw job URLs.
Use `source <(haul completion bash)` or save the output of
`haul completion zsh` as `_haul` on fpath, or `haul completion fish` as
`~/.config/fish/completions/haul.fish`.

For a single URL, add `--signature FILE --signer FULL_FINGERPRINT` and
optionally `--sha256 HEX`. Authenticate the expected signing or primary key
fingerprint independently, then import that public key into the daemon user's
GPG keyring. Haul stores the detached signature (up to 64 KiB) and checks
it before publication. A valid signature proves possession of the signing
key. Trust in that key comes from your fingerprint check.

## Notifications

The daemon sends desktop notices after queue changes commit, even with the TUI closed. Use `[desktop]` in config.example.toml to choose files, failures, summaries, optional disk or action alerts and quiet hours. `notifications = false` disables delivery. A bulk import of five or more files defaults to summary-only delivery. Playlist work added before settlement joins the open run. A paused job keeps it open. Retrying a settled job starts another run. The summary counts completed, failed, cancelled and skipped downloads. Nearby notices are grouped. Delivery is best effort and missing desktop services, timeouts or a full queue can drop notices.

## Network controls

Use `haul probe URL` or pipe a private URL into `haul probe -`. In the add review press **i** to probe the highlighted URL. A bounded one-byte range request shows the final host, redirects, header latency, size, range response and suggested connections.

Set `[network]` in config.example.toml for connect and response timeouts. `proxy_env` names an environment variable containing an HTTP, HTTPS or SOCKS5 proxy URL. For authenticated downloads set `origin` to the exact HTTPS origin and map header names under `[network.header_env]` to environment variable names. Set these in both the client and daemon environments. Only the specified origin receives those values. With custom headers or a proxy, Haul uses a private loopback relay for aria2 and keeps upstream TLS validation enabled. Restart the daemon after configuration changes.

Use `haul add --sha256 HEX --mirror URL PRIMARY` with additional `--mirror` options as needed. Avoid putting secrets in command arguments. Signed source and mirror URLs are stored in the private queue. Retry delays account for Retry-After when available on probes or saved-range requests.

### Bandwidth

Focus a download or open a playlist, then press **,** and **b**. Use arrows and Enter to edit a rate. Enter **0** to clear that limit. The file row always refers to the focused download, even if you have marked several. Upgrade both the daemon and client before using these controls.

| Setting | Example | Effect |
|---|---|---|
| Global now | `haul limit 8Mbps` | Share 1,000,000 bytes/s across transfers until daemon restart. |
| Global default | `haul limit 3MiB/s --save` | Apply immediately and save in the queue database. This takes precedence over TOML. |
| Restore config | `haul limit --config` | Clear saved and temporary global overrides. Use the value loaded at daemon startup. |
| Limit per file | `haul limit 2MiB/s --playlist courses` | Give each existing and future download in courses its own 2 MiB/s ceiling. |
| File | `haul limit 500KiB/s --id "$ID"` | Set a ceiling on one download. Use `haul add --speed 500KiB URL` when adding it. |

File and playlist limits survive restarts. The lower nonzero limit wins. Two files with a 2 MiB/s playlist limit can use 4 MiB/s together if the global cap allows it. Clearing the file limit leaves the playlist limit in place. Changing a rate leaves paused files paused.

Limits apply to body traffic, including approved saved-range verification. During checks Haul reserves half of a nonzero global budget for verification. Buffering and aria2's speed averaging can cause short bursts or pauses after a change. Compare progress over several seconds. The header shows combined transfer speed, not total network activity.

**Graph scale** affects the current TUI session. Enter a rate for a fixed ceiling or **0** for Auto. Auto uses the last five seconds, so it rises immediately and drops as older peaks leave that window. The graph compresses up to 60 seconds into the available columns. An up arrow (`^` in ASCII) marks a peak above the scale. A blank indicates missing data. The inspector keeps the measured peak. History clears when a transfer leaves the active state.

## Removing downloads

Use **d** to remove queue records and keep files, or **D** to delete owned data as well. The preview shows each destination, the known bytes, staging paths and any skipped jobs. Scroll with **j/k** or the arrows. Press **y** to confirm or **Esc** or **n** to cancel. Active transfers continue during preview. After confirmation Haul waits for a checkpoint and detaches the writer. A job that finishes in the meantime is skipped.

The CLI also previews first. For example, run `haul remove "$ID1" "$ID2" --delete`. Review the paths and repeat the same command with the displayed code within five minutes. Use `--confirm-delete-many CODE` for multi-file deletion and `--confirm CODE` for a single deletion or record-only removal. Codes are single-use and expire on daemon restart. If a preview expires, request a new one. Update both the client and daemon to use deletion. The daemon rejects older direct deletion requests.

**Permanent deletion has no undo.** Haul checks ownership before deletion and skips replaced files, symlinks and unexpected staging contents. Earlier job records may lack the evidence required to delete data safely. Record-only removal remains available. Use `haul list` to check failures and retained paths before retrying.

## Configuration

Haul uses your terminal emulator's background and opacity by default. The focused selection keeps its highlight. For a solid theme background, set `transparent_background = false` under `[ui]` in `~/.config/haul/config.toml` and press **Ctrl+R**.

Copy [config.example.toml](config.example.toml) to `~/.config/haul/config.toml` to customize defaults. Built-in themes are `dark`, `light`, `catppuccin` and `mono`. To add a theme, set `theme = "ocean"` under `[ui]` and create `~/.config/haul/themes/ocean.toml` with any of these overrides.

```toml
active = "#39d6c2"
paused = "#ffc76b"
completed = "#92dd87"
failed = "#ff808f"
selected = "#1e3853"
muted = "#91a5c1"
text = "#dce8f8"
background = "#101923"
```

Set `ascii = true` for basic glyphs. Optional mouse support enables wheel scrolling. The key names in [the action map](internal/tui/model.go) can be overridden in `[keybindings]`. Use Ctrl+R for UI settings. Restart the daemon for transfer, refresh and desktop settings with `systemctl --user restart haul.service`.

## Recovery and data

Haul supervises a private aria2 process using authenticated loopback RPC. Clients share a versioned JSON socket at `$XDG_RUNTIME_DIR/haul/daemon.sock`. The daemon stores jobs, URLs, playlists and schedules in `~/.local/share/haul/haul.db` using SQLite WAL. Signed URLs can contain secrets. Protect that file and its backups.

While a transfer is running, its data and control file live inside `.haul-<id>` in the destination directory. Haul publishes completed transfers using a hard link, so use a filesystem that supports hard links. Existing filenames receive numeric suffixes. Before transfer Haul checks available space for known sizes and tests hard links. It syncs the payload and directories before marking publication complete. Removing a record alone leaves any partial data in that hidden directory.

Before deleting, Haul records its intent in SQLite and moves each target to a unique sibling named `.haul-delete-<id>` without overwriting anything. If interrupted, Haul reconciles missing files on startup and preserves records for remaining data. Check `haul list` for the retained path. Save any data you need before moving it out of that path. Restart the daemon to reconcile the record after manual recovery. Avoid downgrading the daemon during recovery because older versions do not recognize pending deletions.

The status column distinguishes connecting, checking saved data, resuming, downloading, pausing, verifying a checksum and publishing. A pausing job still occupies a slot. Details and `haul list` show manual and playlist holds, scheduling restrictions, queue limits and retry delays.

**Pause and resume direct transfers** with Space, or use `haul pause "$ID"` and `haul resume "$ID"`. Pausing releases the download slot once aria2 has checkpointed the transfer. Haul keeps the original transfer in aria2 until you resume, cancel, remove or restart it. After a daemon restart Haul restores from the checkpoint. A manual pause stays in effect across restarts and playlist schedule changes.

**Verification and bandwidth.** With a valid checkpoint and matching strong ETag or supplied SHA-256, a normal resume requests metadata and one byte to confirm range support. The server may send additional data if it ignores the range. Haul rejects that response. The remaining download uses network traffic as usual.

If Haul needs to compare saved ranges, it stops before downloading those ranges and keeps the staged file. This can happen with weak validators, a replacement link or a repaired checkpoint. Press **r** on the failed job to review the cost. Press **y** to allow one attempt or **Esc** to leave the job stopped. The CLI equivalents are `haul retry ID --allow-verification` and `haul resume ID --allow-verification`. Permission expires when the attempt starts or the daemon exits. Haul never publishes unchecked bytes. Details show verification bytes and time.

For an expired link, pause the partial download or wait for failure. Pipe one replacement URL into `haul replace ID` on stdin, then resume or retry. Haul requires a matching strong ETag and size or a supplied SHA-256. It compares the saved ranges before switching URLs. A rejected candidate leaves the original URL in place.

On a normal service stop Haul asks aria2 to checkpoint active transfers and saves the latest progress before shutting down. It preserves manual pauses.

If the checkpoint disappeared just as a transfer finished, use **r** or `haul retry ID` for a failed job. For a full-size staged file, Haul checks a supplied SHA-256 locally. Otherwise it requires permission to compare every byte against the original server with a matching strong ETag and size. The network check can cost as much bandwidth as a new download. Size alone never permits publication. Failed checks keep the staged data.

At a clean pause Haul backs up valid control metadata up to 1 MiB in SQLite. For a missing or truncated control file, use `haul repair ID` on a stopped, paused or failed transfer. Repair requires an unchanged payload and a matching backup. Truncated metadata is preserved beside the destination. The next resume requires permission to compare every saved range.

If the source changed, the server ignores ranges, or checkpoint data is missing, Haul stops and keeps the partial data. Use **r** to retry after a temporary error. Only use **R** or `haul restart "$ID" --yes` to explicitly discard partial data and start over.

Use `haul service status` and `journalctl --user -u haul.service` to diagnose service issues. Standalone daemon errors go to `~/.local/state/haul/daemon.log`. `haul service uninstall` stops and removes the user service while preserving files and history. All data directories respect XDG overrides.

## Development

```sh
make test
make benchmark
```

Tests exercise actual aria2 processes against isolated local HTTP servers, including process crashes and byte comparisons. The integration suite needs aria2 and procps. The benchmark uses Python 3, loopback HTTP and temporary files to compare three 128 MiB runs against standalone aria2. It also reports daemon-only idle CPU and RSS. The workload matrix validates SHA-256, counts GETs and extra bytes and covers latency, one slow request and a shared rate cap. Set `HGET` to an absolute path to a locally built hget executable for alternating reference trials. The matched batch uses two active jobs, four connections each and a 1 MiB split. Its numbers describe this controlled workload. Real networks, storage and servers can change the result.


Run `make resources` on Linux with dbus-run-session, Python dbus and PyGObject to measure isolated startup, CPU, RSS, descriptors, disk counters and goroutines. This also exercises a private tray watcher, a pseudo-terminal and 12 pause/resume/reconnect cycles. Set `CYCLES` to vary the count.

After `make build`, use `python3 tests/cli.py ./bin/haul` for command-line integration tests and `sh benchmarks/gnome.sh` on Ubuntu GNOME for the private headless AppIndicator test. Use `make test-release` to compare two Linux packages and exercise a staged upgrade and rollback.
