# Working on Haul

Haul is a Linux-first Go download manager. Running `haul` opens a keyboard-first TUI. Exiting it leaves downloads running. The user prioritizes file integrity and reliable pause/resume above all else, then throughput and low resource use (P1), interface polish (P2), and optional media support (P3). Preserve the terminal background by default. Use the system `aria2c` executable on PATH. Haul manages its own process.

## Start a fresh session

1. Read the handoff at the top of [SPEC.md](SPEC.md) and run `git status --short`. Preserve existing work, including untracked files.
2. Follow the user's current request. For “continue”, start at the first unfinished step of the active item. If none is active, take the highest-priority open item. Read just that section and its dependencies. For example, `awk '/^## / {show = ($2 == "H01")} show' SPEC.md` prints only H01.
3. Check current behavior against the relevant code and tests. The [user guides](docs/README.md) describe shipped behavior and [config.example.toml](config.example.toml) documents settings. SPEC describes future work. No prior chat, external notes or benchmark cache is needed.
4. Finish a coherent, testable change. Before handing off or switching context, update the SPEC handoff with the active ID, completed steps, next concrete action, checks actually run and any blocker. Keep it short. Preserve task IDs, check off verified work and advance the pointer. When interrupted, name any unverified changes and the next test to run. Record durable decisions with the relevant item. Replace stale session notes.

## Branches and releases

Follow the [release workflow](docs/releasing.md). Start ordinary changes on a focused branch from `main`. Stabilize a release on `release/vX.Y.Z` and tag the reviewed commit with an annotated `vX.Y.Z` tag when releasing. Keep published tags immutable. Preparing a release and publishing it are separate actions.

## Where to look

| Concern | Entry points |
|---|---|
| CLI, startup and service | `cmd/haul/main.go`, `packaging/systemd/` |
| Shared types, JSON protocol and TOML defaults | `internal/core/` |
| Client commands, snapshots and deltas | `internal/client/client.go`, `internal/daemon/server.go` |
| Queue edits, scheduling, SQLite and publication | `internal/daemon/{queue,manager,store}.go` |
| aria2 RPC, checkpoints and source validation | `internal/engine/{aria,resume}.go` |
| Bubble Tea v2 input, selection and rendering | `internal/tui/{model,view}.go` |
| Tray and notifications | `internal/desktop/tray.go`, `manager.notify` in the daemon |

## Invariants

- The daemon owns the queue and serializes changes. TUI, CLI and tray use the private Unix socket. Use stable job IDs. Keep slow network and desktop work off the queue loop.
- Preserve manual intent separately from engine state. A window opening, login or playlist resume must respect manual pauses. Keep the aria2 GID on live pause. Release its slot after checkpointing. Revalidate the source before continuing.
- Protect existing files and checkpoints. Never silently restart, overwrite, or publish unverified partial data. Keep staging beside the destination. Treat removal from history and physical deletion as distinct actions.
- Keep SQLite job JSON, existing config and socket clients compatible. Test old data when types change. Plan migration and rollback for incompatible changes. Keep tokens, signed URLs, cookies and proxy credentials out of diagnostics, screenshots and notifications.

## Verification

- Go 1.26+, `aria2c` on PATH and `pgrep` from procps. Use `make build` for `bin/haul`. The installed binary and running daemon may differ from the checkout.
- Test with isolated XDG config, data, state and runtime directories, temporary destinations and loopback servers. See [tests/transfer_test.go](tests/transfer_test.go). Disable tray and notifications unless testing them. Avoid touching the user's queue, service or installed binary during tests.
- Run focused tests, then `make test` for vet and race-enabled tests after code changes. For transfer changes, check actual bytes and failure outcomes. For UI changes, test keyboard navigation, resizing, transparent and solid backgrounds. Run `make benchmark` for performance work (Python 3). Check what each benchmark measures before comparing results.
- Update help, README and example config when behavior changes. Report unverified paths and relevant tradeoffs. For documentation-only edits, check references, task order and handoff consistency.
