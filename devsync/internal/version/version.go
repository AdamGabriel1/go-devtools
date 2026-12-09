// Package version holds build-time version metadata for devsync.
package version

// Version is the canonical release version string, populated by -ldflags
// during goreleaser builds; falls back to "dev" in development.
var Version = "dev"

// Commit is the VCS short hash injected at build time.
var Commit = "none"

// Date is the build date (ISO 8601) injected at build time.
var Date = "unknown"
