# Configuration and network controls

[Haul documentation](README.md)

## Configuration

Haul uses your terminal emulator's background and opacity by default. The focused selection keeps its highlight. For a solid theme background, set `transparent_background = false` under `[ui]` in `~/.config/haul/config.toml` and press **Ctrl+R**.

Copy [config.example.toml](../config.example.toml) to `~/.config/haul/config.toml` to customize defaults. Built-in themes are `dark`, `light`, `catppuccin` and `mono`. To add a theme, set `theme = "ocean"` under `[ui]` and create `~/.config/haul/themes/ocean.toml` with any of these overrides.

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

Set `ascii = true` for basic glyphs. Optional mouse support enables wheel scrolling. The key names in the action map in `internal/tui/model.go` can be overridden in `[keybindings]`. Use Ctrl+R for UI settings. Let media jobs finish and pause direct transfers before restarting the daemon for transfer, refresh and desktop settings with `systemctl --user restart haul.service`.

## Network controls

Use `haul probe URL` or pipe a private URL into `haul probe -`. In the add review press **i** to probe the highlighted URL. A bounded one-byte range request shows the final host, redirects, header latency, size, range response and suggested connections.

Set `[network]` in `~/.config/haul/config.toml` for connect and response timeouts. `proxy_env` names an environment variable containing an HTTP, HTTPS or SOCKS5 proxy URL. For authenticated downloads set `origin` to the exact HTTPS origin and map header names under `[network.header_env]` to environment variable names. Set these in both the client and daemon environments. Only the specified origin receives those values. With custom headers or a proxy, Haul uses a private loopback relay for aria2 and keeps upstream TLS validation enabled. Restart the daemon after configuration changes.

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

## Notifications

The daemon sends desktop notices after queue changes commit, even with the TUI closed. Use `[desktop]` in config.example.toml to choose files, failures, summaries, optional disk or action alerts and quiet hours. `notifications = false` disables delivery. A bulk import of five or more files defaults to summary-only delivery. Playlist work added before settlement joins the open run. A paused job keeps it open. Retrying a settled job starts another run. The summary counts completed, failed, cancelled and skipped downloads. Nearby notices are grouped. Delivery is best effort and missing desktop services, timeouts or a full queue can drop notices.
