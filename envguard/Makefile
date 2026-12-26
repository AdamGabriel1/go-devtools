# envguard Makefile
# Targets: build, test, test-cover, lint, install, release, clean.
# All Go invocations use the module-mode toolchain; no network needed for
# build / test / lint (only `install` and `release` may fetch Go toolchain).

# Override via env (e.g. `make build VERSION=v1.0.0`).
VERSION ?= dev
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
DATE     ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS  := -X github.com/AdamGabriel1/go-devtools/envguard/cmd.Version=$(VERSION) \
            -X github.com/AdamGabriel1/go-devtools/envguard/cmd.Commit=$(COMMIT) \
            -X github.com/AdamGabriel1/go-devtools/envguard/cmd.BuildDate=$(DATE)
BINARY   := envguard
GOFLAGS  := -trimpath -ldflags "$(LDFLAGS)"

.PHONY: all build test test-cover lint race install release clean cross-build fmt vet

all: build test

# Build the envguard binary into ./bin/.
build:
	go build $(GOFLAGS) -o bin/$(BINARY) .

# Run all tests (race detector on).
test:
	go test -race ./...

# Run tests with coverage. Reports per-package and total coverage.
# Coverage target: ≥ 80% on crypto/exec code (recorded in README).
test-cover:
	go test -race -coverprofile=coverage.out -covermode=atomic ./...
	@echo "--- per-package coverage ---"
	go tool cover -func=coverage.out | grep -E "(crypto|execenv|dotenv|audit|config|gitignore|confirm|cmd):"

# Race detector + verbose.
race:
	go test -race -v ./...

# Run golangci-lint. Requires golangci-lint in PATH (see README for install).
lint:
	golangci-lint run ./...

# gofmt + go vet quick check.
fmt:
	gofmt -w .
	go vet ./...

vet:
	go vet ./...

# Install the envguard binary into $$GOPATH/bin via `go install`.
install:
	go install $(GOFLAGS) ./...

# Cross-compile for Linux/macOS/Windows (amd64/arm64) into ./dist/.
# This mirrors what goreleaser does but without requiring goreleaser.
cross-build:
	mkdir -p dist
	@for os in linux darwin windows ; do \
	  for arch in amd64 arm64 ; do \
	    ext="" ; if [ $$os = windows ] ; then ext=.exe ; fi ; \
	    echo "building $$os/$$arch" ; \
	    GOOS=$$os GOARCH=$$arch go build $(GOFLAGS) -o dist/$(BINARY)-$$os-$$arch$$ext . ; \
	  done ; \
	done

# Run goreleaser in snapshot mode (no upload, no version tag needed).
release-snapshot:
	goreleaser release --snapshot --clean

# Run goreleaser for a real release (requires a git tag and GITHUB_TOKEN).
release:
	goreleaser release --clean

clean:
	rm -rf bin dist coverage.out
