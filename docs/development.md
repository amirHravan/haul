# Development

[Haul documentation](README.md)

## Architecture

The CLI, terminal interface and tray send requests over a private Unix socket. A single daemon owns the queue and persists job and playlist records in SQLite. HTTP transfers run in a supervised aria2 process. Separate workers handle source checks, optional media tools and signature verification.

| Area | Start here |
|---|---|
| Commands and automation | `cmd/haul/` |
| Data types and socket protocol | `internal/core/`, `internal/client/` |
| Scheduling, persistence, publication | `internal/daemon/` |
| HTTP transfer and resume | `internal/engine/` |
| Media workspaces and tools | `internal/media/`, `internal/daemon/media.go` |
| Terminal and desktop clients | `internal/tui/`, `internal/desktop/` |

## Local checks

Use Go 1.26 or newer on Linux with aria2, procps, Make and Python 3. Install fakeroot and dpkg for package testing. Install GnuPG, FFmpeg and yt-dlp to exercise optional paths. Use temporary XDG directories, loopback servers and disposable destinations for integration tests. Leave the installed service and real queue alone.

```sh
make build
make test
python3 tests/cli.py ./bin/haul
make test-release
```

Tests exercise actual aria2 processes against isolated local HTTP servers, including process crashes and byte comparisons. The integration suite needs aria2 and procps. `make benchmark` uses Python 3, loopback HTTP and temporary files to compare three 128 MiB runs against standalone aria2. It also reports daemon-only idle CPU and RSS. The workload matrix validates SHA-256, counts GETs and extra bytes and covers latency, one slow request and a shared rate cap. Set `HGET` to an absolute path to a locally built hget executable for alternating reference trials. The matched batch uses two active jobs, four connections each and a 1 MiB split. Its numbers describe this controlled workload. Real networks, storage and servers can change the result.

Run `make resources` on Linux with dbus-run-session, Python dbus and PyGObject to measure isolated startup, CPU, RSS, descriptors, disk counters and goroutines. This also exercises a private tray watcher, a pseudo-terminal and 12 pause/resume/reconnect cycles. Set `CYCLES` to vary the count.

After `make build`, use `python3 tests/cli.py ./bin/haul` for command-line integration tests and `sh benchmarks/gnome.sh` on Ubuntu GNOME for the private headless AppIndicator test. Use `make test-release` to compare two Linux packages and install, upgrade and downgrade the package in a disposable dpkg root. The upgrade fixture changes the version on the same source code. It tests packaging and leaves a sample user data file in place. Database migrations need separate compatibility tests.

See [branches, tags and releases](releasing.md) before cutting a version.
