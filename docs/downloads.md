# Using the queue

[Haul documentation](README.md)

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
Press **,** for Settings and **b** for [Bandwidth](settings.md#bandwidth). Use arrows and Enter to preview a theme,
switch layout or toggle display options. Esc returns to the queue. Ctrl+R
reloads the config. Set `layout` and `reduced_motion` under `[ui]` to keep
preferences across sessions. Reduced motion hides scrolling graphs.

## Playlists and schedules

Enter `courses | 2 | ~/Downloads/courses` in the playlist form. The parallel limit and directory are optional. The scheduler rotates across eligible playlists and standalone files. Within each group the first eligible file goes first. The default is one active file per playlist, three globally, with up to eight connections per file. Actual connections depend on size and server support.

Under `[downloads]`, `connection_budget` limits total reserved connections and `connections_per_host` caps reservations by the original URL hostname across playlists. A zero setting derives the limit from the global defaults. Redirect targets may share infrastructure. Use `haul add --connections 4 URL` for a per-job ceiling. `adaptive_connections = true` reduces reservations for small or unknown sizes. The configured minimum split still applies. Retried transfers back off their connection count.

- `2027-01-10 09:30` starts once, in local time. Missed starts become eligible immediately.
- `02:00-07:00` allows downloads every day during the window.
- `mon,wed,fri 23:00-06:00` runs overnight starting on those days.
- `off` clears a schedule.

Both playlist and file schedules must allow a transfer. Closing a window pauses it. Opening a window preserves manual pauses.

The footer shows what Space will do. Use **b** to pause scheduled downloads or to choose Resume for manually paused and stopped downloads. Actions apply to eligible targets and leave skipped downloads marked. Stopped downloads appear as `cancelled` and stay stopped until you explicitly resume or restart them. With the CLI, use `haul cancel ID` to stop and `haul resume ID` to continue. Resume respects playlist holds, schedules and source validation. Retry applies to failed downloads only.

## Removing downloads

Use **d** to remove queue records and keep files, or **D** to delete owned data as well. The preview shows each destination, the known bytes, staging paths and any skipped jobs. Scroll with **j/k** or the arrows. Press **y** to confirm or **Esc** or **n** to cancel. Active transfers continue during preview. After confirmation Haul waits for a checkpoint and detaches the writer. A job that finishes in the meantime is skipped.

The CLI also previews first. For example, run `haul remove "$ID1" "$ID2" --delete`. Review the paths and repeat the same command with the displayed code within five minutes. Use `--confirm-delete-many CODE` for multi-file deletion and `--confirm CODE` for a single deletion or record-only removal. Codes are single-use and expire on daemon restart. If a preview expires, request a new one. Update both the client and daemon to use deletion. The daemon rejects older direct deletion requests.

**Permanent deletion has no undo.** Haul checks ownership before deletion and skips replaced files, symlinks and unexpected staging contents. Earlier job records may lack the evidence required to delete data safely. Record-only removal remains available. Use `haul list` to check failures and retained paths before retrying.
