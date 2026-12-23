# Haul development specification

## Handoff

**Updated 2026-12-23 · H11 local v1.0.0 candidate**

- Established `main` and prepared `release/v1.0.0` with Apache-2.0, a [documentation index](docs/README.md), versioned Linux packaging and a [branch and tag workflow](docs/releasing.md). No remote, tag or publication requested at this stage.
- **Checks.** `go mod verify`, `make test`, `make build`, isolated CLI integration and `make test-release` passed. The native test compared repeat builds and exercised install, a synthetic upgrade and downgrade in a temporary dpkg root. ARM64 cross-compiled. ARM64 runtime, hosted CI and experimental GoReleaser/RPM remain unverified.
- **Next.** Review the candidate. On approval, fast-forward `main` to the exact tested release commit, verify packages and create the annotated `v1.0.0` tag. Keep remote publication separate.
- **Fresh-session prompt.** “Read AGENTS.md and the SPEC.md handoff. Continue the highest-priority unfinished work, verify it and update the handoff.”

## Priority order

Work top to bottom unless the user redirects. Correctness and preventing data loss take precedence across every item. IDs are stable. Checkboxes under each item track remaining work. Keys, thresholds and UI choices below are proposals unless already shipped. Close a step after verifying the behavior and recording the checks in the handoff. Follow [AGENTS.md](AGENTS.md) for the project map and test setup.

| Order | Priority | Outcome |
|---|---|---|
| [H01](#h01-safe-multi-file-actions) | P1 | Safe multi-file selection, stop, resume and delete |
| [H02](#h02-pause-resume-and-recovery) | P1 | Observable, trustworthy pause and recovery |
| [H03](#h03-integrity-and-regression-coverage) | P1 | File integrity, crash safety and automated regression coverage |
| [H04](#h04-adaptive-connection-allocation) | P1 | Adaptive connection allocation and faster batches |
| [H05](#h05-resource-efficiency) | P1 | Lower memory, CPU, disk and idle costs |
| [H06](#h06-network-controls) | P1 | Network controls, diagnostics and recovery |
| [H07](#h07-desktop-notifications) | P2 | File, playlist and batch notifications |
| [H08](#h08-haul-icon-and-tray) | P2 | Haul application icon and reliable tray integration |
| [H09](#h09-download-inspector) | P2 | Download inspector and connection diagnostics |
| [H10](#h10-keyboard-workflows-and-layout) | P2 | Keyboard workflows, layout and settings |
| [H11](#h11-automation-and-releases) | P2 | CLI automation, verification and releases |
| [H12](#h12-optional-yt-dlp-media-downloads) | P3 | Optional yt-dlp and FFmpeg integration |

## Current baseline

The user chose Go, aria2, Linux first and restart at login. Keep the existing engine for direct HTTP(S). A systemd user service or detached daemon supervises aria2 using authenticated loopback RPC. SQLite WAL stores jobs and playlists. TUI, CLI and optional tray share a versioned Unix socket. The daemon can outlive the TUI.

Working features include bulk preview, search, combined filters, sorting, basic marking, ordered playlists with parallel limits, retry backoff, one-time starts, recurring local-time windows, theme preview, shortcuts, graphs, piece maps and optional SHA-256. The TUI inherits the terminal background by default. The tray uses packaged artwork. Desktop notifications support quiet hours and grouped delivery. Signed files require a pinned GPG fingerprint. Optional media jobs use yt-dlp and FFmpeg. See [README.md](README.md) for current usage.

Live pause parks the original aria2 transfer. Across restarts Haul restores from the payload and control file. Resume currently uses strong ETags, modification time and size, supplied checksums or comparison of saved ranges. Completion publishes a staged payload via a hard link without overwriting an existing destination. Keep these properties throughout the roadmap.

## H01 Safe multi-file actions

**Completed.** See `internal/core/actions.go`, `internal/tui/actions.go`, `internal/daemon/{queue,removal,files}.go` and `tests/transfer_test.go`.

**Selection decisions.** `select_all` defaults to `V` unless an older config already uses it. Successful commands clear only applied IDs. Move and restart require one visible target. Keep `TestHiddenSelection` and `TestFilteredMarks` as regression coverage.

**Action decisions.** `actions` defaults to `b` unless already bound. Space pauses active or queued jobs, otherwise resumes manual holds. Only explicit Resume can requeue stopped jobs through normal validation and scheduling. A stop may still be checkpointing when the menu opens. The daemon rejects premature resume. Keep this distinction in per-ID results.

**Batch decisions.** Protocol 1 clients opt in with `Batch`. Legacy requests retain whole-selection validation. Resolve prefixes and deduplicate before mutation. Ambiguity rejects the request. Missing IDs fail individually. TUI and tray use `ExactIDs` and set `Quick` for Space and tray actions to protect stopped jobs. Applied means the queue accepted the action. Bulk import remains atomic.

**Removal decisions.** The daemon binds single-use previews to the submitted IDs, resolved jobs and operation for up to five minutes. Both interfaces preview record-only removal and physical deletion. Multi-file deletion requires `--confirm-delete-many` in the CLI. Legacy unconfirmed physical deletion is rejected. Active jobs must checkpoint and detach before removal. Jobs that finish during confirmation are skipped.

**Ownership and recovery.** Optional job JSON fields `Owned` and `Removal` require no table migration. Older records without sufficient ownership evidence retain their data. Persist intent before moving a target to a unique sibling via Linux `RENAME_NOREPLACE`. On startup reconcile missing data and keep surviving files for review without replaying an unlink. Resolve outstanding intents before downgrading. See `internal/daemon/removal_test.go` for the crash boundaries.

- [x] **1. Make targets predictable.** Keep `v` to toggle. Add configurable `V` to mark all filtered results across the whole list, including off-screen rows. Pressing it again unmarks those results. Keep IDs stable across refresh, sort and filters. Show visible and hidden counts. Visible means included by the current filters, even when scrolled out of view. Esc clears marks before clearing filters. Prune vanished IDs. Act only on visible marks. If all marks are hidden, disable the action and explain why. Use the cursor only when there are no marks anywhere. Sidebar commands still target the focused playlist.
- [x] **2. Define explicit operations.** Add a configurable `b` actions menu with counts for eligible and skipped jobs. Preserve direct shortcuts and show the next Space action. Apply the same eligibility rules to CLI and tray through the daemon.
- [x] **3. Support mixed batches.** Snapshot full IDs when opening an action. Deduplicate IDs and resolve CLI prefixes before side effects. Reject ambiguous prefixes. Recheck state at execution and report each ID as applied, skipped or failed with a reason. Extend the existing request and response types compatibly. Keep old clients working and preserve all-or-nothing validation on bulk import. Show a summary, retain failures for retry and keep hidden marks. CLI partial failures must be distinguishable from success.
- [x] **4. Make deletion recoverable.** Preview exact names, destinations, counts and known bytes. Distinguish removing records from deleting files. Require explicit confirmation for destructive actions, including a separate CLI confirmation for multi-file deletion. Revalidate identities and ownership after confirmation. Hold affected jobs out of dispatch, stop active writers, wait for checkpoints and detach the engine before unlinking. Skip jobs that changed materially since preview. Refuse replaced files, symlinks and unrelated paths. Keep records for failures. Persist enough intent to reconcile a crash between filesystem and database updates. Never assume a database rollback restores files.
- [x] **5. Verify and document.** Add TUI, CLI, daemon and real-engine tests. Cover changing filters, zero visible marks, off-screen selection, mixed states, concurrent clients, cancellation of confirmation, a finishing job, failed unlink, replaced path, restart midway and unaffected unselected jobs. Verify restored bytes and playlist limits. Update help and README.

| Operation | Intended behavior |
|---|---|
| Pause / Resume | Space pauses when any eligible target is running or ready. Otherwise it resumes manually paused targets. The menu offers explicit choices for mixed sets. Resume clears only the job's manual hold and respects playlist and schedule restrictions. |
| Stop / Resume stopped | `x` stops selected unfinished jobs and keeps checkpoints. Reuse the cancelled state. Explicit Resume may requeue stopped jobs after validation. Automatic scheduling must leave them stopped. |
| Retry / Restart | `r` retries eligible failures with saved data. Keep `R` a separately confirmed single-job restart that discards partial data. |
| Remove / Delete | `d` removes queue records and keeps data. `D` removes records and owned partial or completed files. Show any retained partial paths. Never delete a destination merely because its name matches. |

## H02 Pause, resume and recovery

aria2 can remove its control file before the daemon observes completion. On a normal stop, request checkpoints and reconcile the final statuses within the service timeout. With no control file, never infer progress from the apparent size or piece strip. For a full-size payload with recorded progress, verify the supplied SHA-256 or compare every byte against a matching strong ETag and size. Check file identity again before publishing. Network verification beyond a one-byte range probe requires one-attempt permission via the retry confirmation or `--allow-verification` on retry/resume. Keep the job stopped and the candidate intact when permission is missing. Local SHA-256 verification needs no permission. See TestMissingControlAfterCompletion and TestServiceStopCheckpoint.

- [x] Expose connecting, pausing, paused, checking saved data, resuming, retry countdown, checksum verification and publication. Separate requested intent from confirmed progress. Explain every hold, including playlist limits and windows. Keep the UI responsive during network checks.
- [x] Detect range support and validator quality before offering resume. Handle missing HEAD, changing or weak validators, same-size replacement, missing pieces and truncated checkpoints. Show verification bytes, time and network use. Count verification traffic under bandwidth limits. Keep verification cancellable.
- [x] Allow replacing an expired source URL after confirming equivalent content. Attempt recovery from damaged metadata only for provably valid saved ranges. Preserve data and offer explicit restart when identity or boundaries cannot be established.
- [x] Test rapid toggles, manual pause across login, pause during verification, overnight windows, sleep/wake, clock changes and engine or daemon death. A paused transfer stops network activity, frees its slot and preserves progress. The final hash must match.

## H03 Integrity and regression coverage

- [x] Turn the 14 comparison cases in the appendix into repeatable local integration tests. Extend existing coverage. Check exact bytes, error state, exit status where applicable, and absence of an invalid published file.
- [x] Check free space and destination capabilities. Handle disk full, changed permissions, missing directories and filesystems without hard links. Preserve partial data and provide an actionable recovery path. Test file and directory sync, process death around publication, SQLite write failures and migration from old records.
- [x] Add Linux CI with a pinned Go toolchain, aria2 and procps. Run build, vet, race tests and local HTTP integration tests. Detect skipped engine tests. Keep tests isolated from real user state and external sites.

## H04 Adaptive connection allocation

- [x] Add a shared global connection budget and per-host ceilings alongside global and playlist file limits. Balance standalone jobs and playlists fairly. Honor manual overrides and server limits. Avoid splitting unknown-size or non-range transfers unnecessarily.
- [x] Benchmark candidate sizes. Start with one connection below 1 MiB, 2–4 for 1–8 MiB, 4–8 for 8–64 MiB, 8 for 64–512 MiB and up to 16 above that. Reduce allocations on throttling. Keep the current defaults until measurements justify a change.
- [x] Reproduce the appendix workloads with identical connection budgets, latency and byte checks. Include high latency, one slow connection and rate-limited hosts. Aim for at least 95% of the matched reference throughput on both batch and large files. Compare request count and extra transferred bytes too.

Matched loopback results on 2026-12-21 using hget 2e51cb2 and temporary storage. Three alternating trials per side yielded 67.82 vs 63.36 MiB/s paced, 1280.20 vs 592.66 unrestricted and 59.86 vs 51.56 for the matched batch. Haul used 24 GETs and 384 KiB extra per batch compared with 48 GETs and no extra bytes. One slow request increased Haul traffic by 1.06 MiB. Keep adaptive sizing opt-in.

## H05 Resource efficiency

Local Linux profile on 2026-12-21. Cold daemon and first status took 6.4 ms. Warm status averaged 0.164 ms. Empty idle was 14.96 MiB with no engine and no measurable CPU in a three-second sample. Active RSS was 32.73 MiB headless, 51.60 MiB with the TUI and another 14.1 MiB for the tray on a private test bus. The final H12 sample measured 33.67 MiB headless, 52.05 MiB with TUI and another 13.84 MiB for the tray. Both active goals remain unmet. Disk counters on tmpfs were zero. These are snapshots, not peaks. Repeat on persistent storage before drawing disk conclusions.

- [x] Profile daemon, engine, TUI and tray separately and together. Investigate lazy engine startup, idle polling, redundant probes, full-queue copies, progress fan-out and SQLite writes. Keep history and event buffers bounded. Avoid a mandatory animation loop.
- [x] Extend `make benchmark` beyond its current standalone aria2 comparison. Record cold and warm startup, active and idle RSS, CPU time, disk traffic, descriptors, goroutines and the existing 10,000-job UI benchmark under live updates. Add a prolonged pause/resume and reconnect run. Flag regressions in CI with raw measurements.
- [x] Target under 1% of one core idle, under 30 MiB active headless and under 45 MiB with the TUI, including aria2. Report the tray separately. Treat these as profiling goals. Protect correctness first.

## H06 Network controls

On a 24 MiB/s simulated shared link, one 128 MiB file with eight sockets averaged 23.89 MiB/s during active samples without the TUI and 23.62 MiB/s with it. Both outputs matched SHA-256. The live transfer finished before rate sampling, so actual WAN saturation remains unconfirmed.

- [x] Add `haul probe URL` and a matching TUI preview. Show size, redirects, effective host, latency, range response, resume confidence and suggested connections. Bound probes and redact secrets.
- [x] Support HTTP and SOCKS5 proxies, configurable timeouts, custom headers, authentication and mirrors. Keep probe, verification and transfer settings consistent. Protect credentials across redirects, storage, process listings and logs. Keep TLS verification enabled.
- [x] Add per-job connection and speed overrides plus live global bandwidth controls. Detect offline periods and throttling, honor Retry-After where available, and avoid retry storms. Test network recovery, proxy errors, redirects and aggregate caps during simultaneous verification and download.

- [x] Apply the lower nonzero file and playlist caps to each transfer and its verification. Keep the aggregate cap separate. Save defaults in SQLite and restore the startup TOML value on request. Exercise live edits, rollback, manual pause, restart and final hashes in isolated tests.

## H07 Desktop notifications

Use the dedicated haul-notification.png path for notices. Modern notify-send separates --app-icon from the body image supplied by --icon. Probe support once per sender and use --icon on older versions.

- [x] Expand the daemon's existing file notifications. Emit after committed completion or terminal failure. Add playlist and bulk-import summaries with completed, failed, cancelled and skipped counts. Keep an import group ID so summaries survive restarts. A retry, pause or closed window is still pending.
- [x] Define one summary per run. A playlist run starts when work enters an idle list and ends when all participating jobs are terminal. Added jobs join the open run. Retrying after settlement starts another run. Report mixed outcomes honestly. Avoid duplicate delivery from multiple clients, polling, reconnects or replay.
- [x] Keep `desktop.notifications` as the master switch. Add file, failure and summary preferences, burst grouping and quiet hours. Default to a single summary for large groups. Offer optional disk-space and action-required alerts. Use the Haul icon when available. Never show credentials or signed URLs.
- [x] Test with a fake sender and clock, including a closed TUI, concurrent completions, missing notification service, restart and sender timeout. Bound delivery work so it cannot delay transfers.

## H08 Haul icon and tray

Verified with `sh benchmarks/gnome.sh` after make build. A private headless Ubuntu GNOME Shell owned the AppIndicator watcher. AboutToShow and GetLayout returned active then paused labels. The benchmark now checks the actual 64×64 ARGB IconPixmap, transparent margins and arrow cutout. Desktop tests, headless GNOME and installed binary and PNG comparisons passed. No visual panel interaction.

- [x] Create an original, recognizable Haul app icon with editable SVG source, small symbolic variants and packaged PNG sizes. Replace the generated tray arrow. Reuse the identity for the desktop launcher and notifications. Check legibility on light and dark panels at 16, 22, 24 and 32 px and high DPI.
- [x] Show idle, active, paused and failed states with accessible menu text. Keep speed, progress, open, pause and resume controls. Provide diagnostics for missing AppIndicator support. Verify the actual GNOME D-Bus menu opens and updates during a transfer. Keep the ready callback short because the tray library waits for it before serving the menu. Headless operation must remain independent.

## H09 Download inspector

- [x] Extend Enter details with current, average and peak speed, remaining bytes, ETA, a labeled speed history, piece completion, retry timing, destination, resume support, validator status and an event timeline.
- [x] Show connection and source speeds when aria2 exposes them. Distinguish aggregate data from individual connections. Never invent per-connection percentages. Use compact fallbacks at 80×24 and preserve queue context, selection and focus when closing.
- [x] Surface actionable errors with safe next steps. Verify screen-reader-friendly labels, unknown sizes, slow transfers and no secrets in the inspector.

- [x] Preserve up to 60 seconds across widths. Show the last five seconds’ maximum or a session ceiling, mark clipping, distinguish gaps and keep measured peaks.

## H10 Keyboard workflows and layout

Search and filter use a live picker. Escape restores prior queries and cursor by job ID. Keep mark scope, Unicode clipping and preview privacy covered by `internal/tui/picker_test.go`. Ctrl+P moves up within the picker and opens command search on the dashboard.

- [x] Add Ctrl+P command search, contextual shortcut hints, interactive settings and theme preview. Add compact and spacious layouts, optional reduced motion and discoverable batch skip/stop controls. Keep mouse support optional.
- [x] Preserve transparent backgrounds, solid themes, ASCII mode and visible selection. Test keyboard-only operation, long Unicode names, filter changes during updates, resizing from 32×8 to 256×53 and stable focus. Avoid mandatory startup or completion animations.

- [x] Add comma then b for live bandwidth settings with stable targets, effective ceilings and a session graph scale.

## H11 Automation and releases

- [x] Add `haul URL` as shorthand for enqueue, shell completions, machine-readable JSON status and per-item outcomes, and a wait mode with meaningful exit codes. Bare `haul` still opens the TUI.
- [x] Offer optional detached GPG signature verification alongside SHA-256. Explain signer trust. When requested, fail closed before publication. Test missing tools, keys, invalid signatures and successful verification.
- [x] Add version metadata, reproducible release builds, GoReleaser, Linux packages, checksums, install and upgrade instructions, dependency diagnostics and rollback tests. Keep Linux first. Evaluate other platforms separately after isolating systemd, socket and tray assumptions.

Linux release checks use `make test-release` and `python3 tests/cli.py ./bin/haul`. Use `VERSION` and `packaging/maintainer` as release inputs. Test arm64 on its target before claiming runtime support. GoReleaser and RPM remain experimental. Use matching data backups for downgrade because earlier daemons ignore new job fields.

## H12 Optional yt-dlp media downloads

**Safety decision.** A media job retains the page and selection. Interrupted media requires explicit restart, including after a schedule closes. Preserve unverified segments separately. The backend cannot verify continuity across changed streams. Explicit Netscape files use an anonymous memory file. Zen passes a directory descriptor to yt-dlp’s Firefox reader with the default container only. Media cannot run under a global rate cap.

- [x] Integrate yt-dlp as an optional backend. Preserve direct HTTP(S) behavior without extra dependencies. Provide explicit engine selection, metadata preview and a clear availability check for yt-dlp and FFmpeg.
- [x] Support a keyboard format picker, resolution, container, audio-only mode, language preference, optional authenticated sources and media playlist import. Expand entries into ordered Haul jobs with existing concurrency, schedules and notifications. Protect cookie paths and credentials. Store the original page URL and format choice so expired stream URLs can be refreshed on resume.
- [x] Use structured progress and argument arrays. Handle extraction, download, merge, post-processing, cancellation, child cleanup and final publication. Expose resume only when supported. Test with local fixtures and fake executables, including expired links, missing dependencies, unsupported formats and interrupted merges.

- [x] Opt into Zen with Ctrl+Y in the media picker or `--zen`. Restrict browser-enabled inputs to HTTPS YouTube pages. Use a private yt-dlp installation with EJS and Node when available. Expand playlists to numbered titles and preview resolution options.

- [x] Record media workspace and file identities after the tool exits. Auto-clean unchanged attempts only after verified publication and durable completion. Use comma then c or `haul cleanup` for a five-minute manual preview including legacy and unrecorded interrupted attempts. Skip unfinished jobs, changed files and unsafe contents.

## Appendix — evidence behind the priorities

Comparison on 2026-12-20 against [abzcoding/hget at 2e51cb2](https://github.com/abzcoding/hget/tree/2e51cb2eff684c7a48793615e77ffdc5be7c5006). Linux amd64, Go 1.27.5, aria2 1.37.0. Three alternating loopback runs per workload, SHA-256 checked after timing. Haul used a warm daemon through publication. hget used eight connections through process exit and part assembly. Both used the same disk. These are local measurements.

| Median throughput in MiB/s | Haul | hget |
|---|---:|---:|
| 128 MiB, 7 ms per 64 KiB per request | 66.63 | 63.62 |
| 128 MiB, unrestricted loopback | 755.60 | 732.22 |
| Six 4 MiB files, original settings | 24.07 | 54.39 |
| Same batch with eight active connections each side | 51.31 | 51.71 |

The original Haul batch used three concurrent requests with an 8 MiB minimum split. The experiment used two files, four connections per file and a 1 MiB split. hget processed one file at a time. All 24 performance trials produced correct hashes. The largest measured throughput gap largely disappeared when connection counts matched. Prioritize allocation and small-file tests before considering a change of engine.

- **Resources.** Haul including aria2 used about 31 MiB RSS idle and 39.7 MiB on the paced transfer, versus 24.6 MiB for hget during transfer and no resident process afterward. Paced CPU time was 0.36 vs 0.50 seconds. A two-second TUI sample at 120×34 measured 58.9 vs 27.6 MiB and 9% vs 27.5% of one CPU core. The tray was disabled. Treat short samples as directional.
- **Resume cost.** After approximately 5 MiB of a 32 MiB untagged file, Haul received 32 MiB on resume including saved-range verification. hget received about 27 MiB. Haul's Go verification requests currently run outside aria2's speed limit.
- **Fourteen fault and compatibility cases per tool.** Both recovered ordinary and untagged interruptions and an engine kill, handled no ranges, unknown length, HEAD refusal and redirects, and rejected truncation. Haul recovered automatically after engine death. hget required explicit resume. Haul preserved a pre-existing destination while noninteractive hget overwrote it.
- **Five incorrect outputs in the tested hget build.** Changed ETag with same-size replacement, HTTP 404, one transient 503, advertised but ignored ranges and an eight-byte file. Haul either produced the expected bytes or rejected the transfer in these cases. Check response status, returned ranges and content identity explicitly. Never rely solely on exit status or file length.
- **Design lessons.** Borrow hget's probing, connection visibility, peak speed, signatures, proxy controls, optional media extraction and release tooling. Keep Haul's persistent queue, collision-safe publication, keyboard workflows and low-frequency rendering. Avoid filename-only identity, unconditional merges, trusting offsets alone and silently overwriting output.
