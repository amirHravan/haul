# Haul bandwidth settings and speed history

Approved design · 2026-12-22

## Approaches

The user chose an independent ceiling for every file in a playlist. A shared budget would make each file’s allowance depend on the other active jobs. Offering both modes would add a second setting with a different meaning. Keep one playlist setting labeled “Limit per file”.

## Behavior

- Open **Settings → Bandwidth** with comma. Show the global cap, selected playlist’s limit per file, and focused file’s limit. Accept KiB/s, MiB/s and Mbps. Show which setting limits the file and the current combined rate.
- Apply the lower nonzero file and playlist limits. A 2 MiB/s playlist with one file capped at 500 KiB/s allows that file 500 KiB/s and the next 2 MiB/s. Clearing the individual limit restores the playlist ceiling. The global limit still caps all transfers combined.
- Save playlist and file limits across restarts. Distinguish saved global settings from the existing temporary CLI cap. Preserve manual pauses, scheduled starts and checkpoints. Apply active edits through aria2 without restarting transfers. Count approved verification traffic and flag unsupported media limits explicitly.
- Keep 60 seconds of history across terminal widths. Label the vertical scale, retain the actual peak, and mark clipped historical spikes. Auto mode expands on rising rates and contracts after five seconds at lower rates. Fixed mode holds the selected scale.

## Verification

Measure two simultaneous files with and without a lower global cap. Edit one limit, pause its peer, clear the override and restart the daemon. Verify transferred bytes, hashes, old queue compatibility and rollback on RPC failure. Test graph changes from 12 to 1 to 2 MiB/s, missing samples, zero speed, resizing and ASCII mode.

Profiles, scheduling and adaptive connection experiments remain separate [research ideas](../../bandwidth-research.md).
