# Haul bandwidth and speed history research

Reviewed 2026-12-21. The user confirmed per-file playlist limits on 2026-12-22. The first three priorities are covered by the [bandwidth implementation](../README.md#bandwidth). Items 4–6 remain proposals. The goal is to leave bandwidth available for browsing and calls while showing where Haul's traffic goes.

## Findings before implementation

- The comma menu in [commands.go](../internal/tui/commands.go) changes session display preferences. [The daemon](../internal/daemon/server.go) accepts a live global cap. [The aria2 adapter](../internal/engine/aria.go) passes a job cap at creation. [Playlists](../internal/core/core.go) have a concurrency setting but no bandwidth field.
- [The sampler](../internal/tui/model.go) retains up to 60 one-second samples and fills gaps with zeros. [The graph](../internal/tui/view.go) scales to the largest visible sample. With a 12 MiB/s spike, both 1 and 1.5 MiB/s map to the bottom level because the graph rounds down to one of eight heights. The spike can dominate for up to a minute. Narrowing the terminal changes the visible time range and can change the scale.
- The earlier local test in [H06](../SPEC.md#h06-network-controls) measured near-full use of a simulated shared link with or without the TUI. The speed of a single file cannot establish total link capacity or the cause of a slowdown on the user's connection.

## GitHub comparisons

| Reference | Idea for Haul |
|---|---|
| [Surge](https://github.com/SurgeDM/Surge) combines a Go terminal dashboard, background engine and speed graphs. | Keep a compact overview and put detailed history in the inspector. |
| [Motrix](https://github.com/agalwood/Motrix) offers multiple speed profiles. [qBittorrent](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-%28qBittorrent-4.1%29) exposes alternative, global and individual limits. | Toggle a work profile from the keyboard or tray. Preserve stricter playlist and file caps. |
| [AB Download Manager](https://github.com/amir1376/ab-download-manager) has scheduled queues. [Issue 572](https://github.com/amir1376/ab-download-manager/issues/572) reports a discrepancy between displayed speed and network usage. | Verify caps against server-side byte counts, including concurrent jobs and verification reads. The issue is a user report, not evidence of the same bug in Haul. |
| [btop](https://github.com/aristocratos/btop) supports automatic and fixed network scales. | Label the graph ceiling and offer a fixed scale for comparing rates over time. |
| [rclone](https://github.com/rclone/rclone) documents [bandwidth timetables and file limits](https://rclone.org/docs/#bwlimit-bwtimetable). | Schedule a lower daytime rate and a higher night rate independently of the existing start and pause windows. |
| [Gopeed proposal 1567](https://github.com/GopeedLab/gopeed/issues/1567) explores measuring the benefit of extra HTTP connections. | Experiment with fewer connections per host. Treat this as a proposal and benchmark it before changing defaults. |

## Recommended priorities

1. **Speed history.** Keep the full time window across terminal widths by grouping samples into columns. Show the ceiling, current rate and actual peak. In Auto, raise the ceiling immediately for sustained increases and lower it after five seconds at a slower rate. Mark older off-scale peaks and retain their real values. In Fixed, keep the chosen ceiling. Distinguish missing observations from measured zero. Test 12 → 1 → 2 MiB/s, a brief spike, pauses, disconnection, zero speed, narrow screens and ASCII rendering.
2. **Settings → Bandwidth.** Keep comma as the entry point. Show the global limit, selected playlist and focused download together. For each, show the configured limit, current throughput, and what is constraining it. Support KiB/s, MiB/s and Mbps with explicit units. Let users clear one override without changing the others. Separate temporary global limits from saved defaults. Keep playlist and file preferences across restarts.
3. **Playlist limit per file.** Each file gets the full configured ceiling independently. Two files at 2 MiB/s each can use 4 MiB/s together. Pausing one leaves the other at 2 MiB/s. See the [settings design](superpowers/specs/2026-12-22-bandwidth-design.md).
4. **Work mode.** A temporary lower global limit for 15, 30 or 60 minutes, with a visible countdown and restoration of the previous setting. Expose it in the tray and command search. Never resume a manually paused transfer.
5. **Traffic breakdown.** Separate file payload, explicitly approved verification traffic and retry overhead where measured. Show connection count, time under a cap, and why the queue is waiting. Keep unknown quantities unknown. Offer an opt-in latency comparison during real downloads without periodic external probes by default.
6. **Later experiments.** Add per-host connection presets, time-based speed profiles, a metered-network byte budget and a “finish this file first” action. Benchmark on a shared loopback bottleneck with a second small interactive request stream, measuring latency alongside throughput and final hashes.

## Constraints to verify before shipping

[aria2 RPC](https://aria2.github.io/manual/en/html/aria2c.html#aria2.changeOption) permits updating max-download-limit on a running GID without restarting it. Resolve the per-file ceiling when starting or resuming a transfer and whenever a relevant setting changes. Keep the aggregate global cap independent.

Check active, queued and parked transfers, daemon recovery, old SQLite records, RPC failure and rollback. A zero aria2 rate means unlimited, so a zero allocation must never be sent as a cap. Include approved verification reads in the budget. Preserve the existing restriction on media transfers until their backend can enforce the selected limit. Test real bytes, short bursts, steady rate and unaffected neighboring playlists.
