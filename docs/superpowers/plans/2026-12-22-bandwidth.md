# Bandwidth Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans step by step.

**Goal:** Set independent playlist and file ceilings, persist defaults and make speed changes visible.
**Architecture:** The daemon owns limits and updates aria2 live. Clients share a parser and display the daemon snapshot.
**Tech Stack:** Go 1.26+, SQLite, aria2, Bubble Tea.
**Spec:** [Bandwidth design](../specs/2026-12-22-bandwidth-design.md)

## Global Constraints

Keep manual intent and checkpoints. Preserve old JSON, socket clients and TOML. Test in isolated queues.

## Review Focus

- Missing samples stay distinct from zero.
- Compressed graphs retain old peaks.
- Failed edits restore engine rates.
- Paused GIDs inherit changes on resume.
- Selection updates cannot redirect edits.

### Task 1 — Rates and history

- [x] Test ParseRate("8 Mbps") == 1000000, overflow and 12→1→2 MiB/s, gaps, fixed scale and narrow ASCII in internal/{core/rate,tui/graph}_test.go.
- [x] Implement core.ParseRate(string) (int64,error) in rate.go and use in config.go. Update tui/model.go and view.go for five-second auto range and 60-second buckets.
- [x] Run go test ./internal/core ./internal/tui and review.

### Task 2 — Live limits

- [x] Test effective minimum, paused jobs, legacy storage and rollback in internal/daemon/bandwidth_test.go.
- [x] Add Queue.Bandwidth and Playlist.SpeedLimit in internal/core/core.go. Implement manager.bandwidth(core.Request) error, store default in SQLite, update manager launch, engine.SetJobLimit(string,int64) and server dispatch. Wire cmd/haul/main.go.
- [x] Run go test ./internal/daemon ./internal/engine ./cmd/haul and measure two real transfers in tests/transfer_test.go with pause, restart and hashes. Review.

### Task 3 — Settings

- [x] Test selection changes, resize, keyboard and backgrounds in internal/tui/bandwidth_test.go.
- [x] Add Bandwidth to internal/tui/commands.go and editor in bandwidth.go with captured targets, effective rate, current total and graph ceiling.
- [x] Verify go test ./internal/tui, review, update README, config.example.toml and SPEC, run make test and make build.

Use the plan and SPEC as the ledger because this checkout has no base commit.

## Verification record

- Task 1 passed core and TUI tests after regression checks for idle history and invalid rates.
- Task 2 passed engine, daemon, CLI and isolated transfer tests. An 11-second window captured bursts after live changes. Verification waits now respond to edits. Explicit rejections roll back prior changes. An unconfirmed rollback triggers engine reconciliation.
- Task 3 passed keyboard, target removal and narrow-screen tests. The final vet and race suite, build and isolated CLI smoke passed. The graph ceiling is session-only and saved global limits use the private database.
