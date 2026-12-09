//go:build windows

package execenv

import (
	"os"
	"syscall"
)

// forwardableSignals returns the OS signals envguard forwards to the child
// process on Windows. SIGWINCH does not exist on Windows; Ctrl-Break is the
// closest equivalent and is delivered as os.Interrupt by Go's runtime.
func forwardableSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
