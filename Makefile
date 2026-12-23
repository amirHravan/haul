BIN ?= bin/haul
VERSION ?= dev
REVISION ?= unknown
PREFIX ?= $(HOME)/.local
GOFLAGS ?= -trimpath

.PHONY: build install test benchmark

build:
	go build $(GOFLAGS) -ldflags="-s -w -buildid= -X main.version=$(VERSION) -X main.revision=$(REVISION)" -o $(BIN) ./cmd/haul

install: build
	install -Dm755 $(BIN) $(PREFIX)/bin/haul
	install -Dm644 packaging/haul.desktop $(PREFIX)/share/applications/haul.desktop
	install -Dm644 internal/desktop/icons/haul.svg $(PREFIX)/share/icons/hicolor/scalable/apps/haul.svg
	install -Dm644 internal/desktop/icons/haul-symbolic.svg $(PREFIX)/share/icons/hicolor/symbolic/apps/haul-symbolic.svg
	install -Dm644 internal/desktop/icons/haul-tray.png $(PREFIX)/share/icons/hicolor/64x64/apps/haul-notification.png
	for size in 16 22 24 32 48 64 128 256 512; do install -Dm644 internal/desktop/icons/haul-$$size.png $(PREFIX)/share/icons/hicolor/$${size}x$$size/apps/haul.png || exit 1; done

test:
	command -v aria2c
	command -v pgrep
	go vet ./...
	go test -race -count=1 ./...

benchmark: build
	go test -run '^$$' -bench . -benchmem ./internal/tui
	python3 benchmarks/compare.py ./bin/haul
	python3 benchmarks/workloads.py ./bin/haul
	$(MAKE) resources


.PHONY: ci
ci:
	command -v aria2c
	command -v pgrep
	go vet ./...
	HAUL_REQUIRE_ENGINE=1 go test -race -count=1 -v ./...

.PHONY: resources
resources: build
	dbus-run-session -- env HAUL_PRIVATE_BUS=1 python3 benchmarks/resources.py ./bin/haul

.PHONY: release test-release
release:
	@test -z "$$(git status --porcelain)" || { echo "Commit or set aside local changes before packaging." >&2; exit 1; }
	python3 tests/docs.py
	VERSION="$$(cat VERSION)" REVISION="$$(git rev-parse HEAD)" sh packaging/release.sh

test-release:
	sh packaging/test-release.sh
