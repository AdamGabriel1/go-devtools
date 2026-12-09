// Package confirm handles interactive y/N prompts with safety guards for
// sensitive operations. The package is intentionally tiny: every function
// is pure and testable.
//
// SECURITY POLICY (recorded as in-code decisions):
//   - Default answer is ALWAYS "no": pressing Enter cancels.
//   - --yes skips the prompt ONLY when the operation is safe. Operations
//     on envs with require_confirm=true (e.g. prod) need --force in
//     addition to --yes. CI (no TTY) is treated the same as --yes for
//     prompt-skipping, but require_confirm envs still demand --force.
//   - --force is the only override for prod/require_confirm.
//   - We never auto-confirm without either TTY+user or --force.
package confirm

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrAborted is returned when the user declines a prompt or the operation
// cannot be confirmed in the current context (no TTY, no --force).
var ErrAborted = errors.New("operation aborted or not confirmed")

// ErrNeedsForce is returned when an env has require_confirm=true and the
// caller did not provide --force. The CLI maps this to exit code 4.
var ErrNeedsForce = errors.New("operation requires --force (env has require_confirm=true)")

// Policy controls how the prompt behaves.
type Policy struct {
	// Yes (skips prompt for safe ops).
	Yes bool
	// Force (overrides require_confirm).
	Force bool
	// RequireConfirm is true when the env config demands explicit confirm.
	RequireConfirm bool
	// NonInteractive is true when stdin is not a TTY (e.g. CI). When true
	// AND RequireConfirm is true, the operation REQUIRES Force.
	NonInteractive bool
	// In (stdin). Defaults to os.Stdin. Override in tests.
	In io.Reader
	// Out (stderr). Defaults to os.Stderr. Override in tests.
	Out io.Writer
}

// Decide returns nil if the operation may proceed, ErrAborted if it must be
// cancelled, or ErrNeedsForce if the caller must supply --force.
//
// Decision table (per spec):
//
//	RC=N  -> proceed (no confirmation needed). --yes is a no-op.
//	RC=Y, NI=Y -> require Force AND Yes (CI must opt-in twice).
//	RC=Y, NI=N -> Force skips prompt; without Force, prompt the user.
//	           (--yes without --force is NOT enough for prod: this is the
//	            "proibido --yes sem --force" rule.)
func (p Policy) Decide(action string) error {
	if p.RequireConfirm {
		if !p.Force {
			if p.NonInteractive {
				// In CI, prod requires --force (and the user should also
				// pass --yes). We do NOT auto-proceed even with --yes
				// because --yes is "proibido para prod sem --force".
				return ErrNeedsForce
			}
			// Interactive: prompt the user. If --yes was passed without
			// --force, we still prompt (the rule prohibits --yes alone).
			return p.prompt(action)
		}
		// Force is set. In CI we additionally require Yes (defense in depth:
		// two flags for prod in CI). In TTY we proceed.
		if p.NonInteractive && !p.Yes {
			return ErrNeedsForce
		}
		return nil
	}
	// Non-require_confirm env: no confirmation needed. Just proceed.
	return nil
}

// prompt asks the user `action [y/N]` and returns nil if they answer yes
// (case-insensitive), ErrAborted otherwise.
func (p Policy) prompt(action string) error {
	in := p.In
	if in == nil {
		in = os.Stdin
	}
	out := p.Out
	if out == nil {
		out = os.Stderr
	}
	_, _ = fmt.Fprintf(out, "%s [y/N] ", action)
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("confirm: read: %w", err)
		}
		return ErrAborted
	}
	ans := strings.TrimSpace(strings.ToLower(scanner.Text()))
	switch ans {
	case "y", "yes":
		return nil
	default:
		return ErrAborted
	}
}

// IsTerminal returns true if f is a terminal. We use the standard library
// check via golang.org/x/term in the cmd layer; this function is here so
// the package is self-contained for tests.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// AskYesNo prompts the user with a custom message. Used by `diff --show-values`
// and similar explicit confirmations.
func AskYesNo(in io.Reader, out io.Writer, msg string) (bool, error) {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stderr
	}
	_, _ = fmt.Fprintf(out, "%s [y/N] ", msg)
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return false, fmt.Errorf("confirm: read: %w", err)
		}
		return false, nil
	}
	ans := strings.TrimSpace(strings.ToLower(scanner.Text()))
	switch ans {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}
