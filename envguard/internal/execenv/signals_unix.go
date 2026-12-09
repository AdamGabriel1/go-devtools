//go:build !windows

package execenv

import (
	"os"
	"syscall"
)

// forwardableSignals returns the OS signals envguard forwards to the child
// process on Unix (Linux/macOS): SIGINT, SIGTERM, SIGWINCH.
//
// SECURITY/UX NOTE: SIGWINCH is forwarded so that terminal-resize events
// propagate to interactive children (vim, less, npm watch, docker compose
// attach, etc.). Without this, terminal-driven children would render with
// stale dimensions after the user resizes their window.
func forwardableSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGWINCH}
}
