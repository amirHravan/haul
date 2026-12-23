# Pause, recovery and data safety

[Haul documentation](README.md)

## When a transfer stops

| Symptom | First action |
|---|---|
| Waiting for a schedule or slot | Inspect the hold in the details panel. Check the playlist too. |
| Expired direct URL | Supply a replacement with `haul replace ID`. Keep the partial data. |
| Missing checkpoint | Try `haul repair ID` on a stopped job. Review the verification cost. |
| Interrupted media | Read [media restart and cleanup](media.md#temporary-media-cleanup) before restarting. |
| Daemon unavailable | Run `haul doctor` and check the [service](install.md#service-and-tray). |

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
