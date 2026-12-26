# devsync Makefile
#
# Common targets:
#   make build      - compile the devsync binary into ./bin/
#   make test       - run all tests with the race detector
#   make cover     - run tests with coverage and print the total
#   make lint      - run golangci-lint
#   make install   - install the binary to $GOBIN (or $GOPATH/bin)
#   make release   - run goreleaser in snapshot mode (no upload)
#   make clean     - remove build artifacts
#
# The Makefile is intentionally small and self-documenting; CI calls
# the same targets so local and CI builds behave identically.

BINARY   := devsync
BIN_DIR  := bin
BIN_PATH := $(BIN_DIR)/$(BINARY)
PKG      := github.com/AdamGabriel1/go-devtools/devsync
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE     := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS  := -s -w \
            -X $(PKG)/internal/version.Version=$(VERSION) \
            -X $(PKG)/internal/version.Commit=$(COMMIT) \
            -X $(PKG)/internal/version.Date=$(DATE)

GOFLAGS  := -trimpath
GO       := go

# Default target.
.PHONY: all
all: build

# Build the binary with version metadata injected via -ldflags.
.PHONY: build
build:
	@echo "→ building $(BINARY) $(VERSION)"
	@mkdir -p $(BIN_DIR)
	@$(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BIN_PATH) .
	@chmod +x $(BIN_PATH)
	@$(BIN_PATH) version

# Run all tests with the race detector.
.PHONY: test
test:
	@echo "→ running tests with -race"
	@$(GO) test -race ./...

# Run tests with coverage and print a per-package summary plus the
# total coverage at the end.
.PHONY: cover
cover:
	@echo "→ running tests with coverage"
	@$(GO) test -race -coverprofile=coverage.out ./...
	@$(GO) tool cover -func=coverage.out | tail -1
	@$(GO) tool cover -html=coverage.out -o coverage.html
	@echo "→ coverage report: coverage.html"

# Run golangci-lint. Falls back to `go vet` if golangci-lint isn't
# installed, so a fresh checkout without the linter can still get
# useful feedback.
.PHONY: lint
lint:
	@echo "→ running linter"
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not installed; falling back to go vet"; \
		$(GO) vet ./...; \
	fi

# Install the binary into $GOBIN (or $GOPATH/bin if GOBIN is unset).
.PHONY: install
install:
	@echo "→ installing $(BINARY) to $$GOBIN"
	@$(GO) install $(GOFLAGS) -ldflags "$(LDFLAGS)" .

# Run goreleaser in snapshot mode (no upload, no version requirements).
# Use `make release RELEASE=1` to actually release; that requires
# GITHUB_TOKEN and a git tag.
.PHONY: release
release:
	@echo "→ running goreleaser (snapshot)"
	@if [ "$(RELEASE)" = "1" ]; then \
		goreleaser release --clean; \
	else \
		goreleaser release --snapshot --clean; \
	fi

# Validate the goreleaser config without building anything.
.PHONY: release-check
release-check:
	@echo "→ checking goreleaser config"
	@goreleaser check

# Remove build artifacts.
.PHONY: clean
clean:
	@echo "→ cleaning"
	@rm -rf $(BIN_DIR) coverage.out coverage.html dist

# Tidy and verify dependencies.
.PHONY: deps
deps:
	@$(GO) mod tidy
	@$(GO) mod verify

# Show this help.
.PHONY: help
help:
	@grep -E '^#|^[a-zA-Z_-]+:.*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":"} /^[a-zA-Z_-]+:/ {print "  make " $$1} /^#/ {sub(/^#[[:space:]]?/,""); print "    " $$0}'
