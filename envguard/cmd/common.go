// Package cmd contains envguard's CLI surface built on cobra. Each subcommand
// lives in its own file. Shared helpers (path resolution, exit codes, color
// output, key loading) live in this file.
//
// EXIT CODES (recorded; tested in cmd_exitcodes_test.go):
//
//	0 success
//	1 generic error
//	2 validation / config error
//	3 crypto failure (key missing, ciphertext corrupt, recipient unknown)
//	4 confirmation denied or no TTY for operation needing confirm
//	5 exec failure (child); propagates child's exit code when nonzero known
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/config"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
)

// Exit codes (kept as constants so tests can assert).
const (
	ExitOK         = 0
	ExitGeneric    = 1
	ExitValidation = 2
	ExitCrypto     = 3
	ExitConfirm    = 4
	ExitExec       = 5
)

// EnvGuardDir is the directory envguard creates relative to CWD.
const EnvGuardDir = ".envguard"

// Paths holds resolved paths for the current envguard project.
type Paths struct {
	Root    string // CWD
	Guard   string // .envguard
	Keys    string // .envguard/keys
	Envs    string // .envguard/envs
	Config  string // .envguard/config.yaml
	Audit   string // .envguard/audit.log
	PrivKey string // .envguard/keys/envguard.key
}

// ResolvePaths builds the standard path layout rooted at the given directory
// (default: cwd via DefaultPaths).
func ResolvePaths(root string) *Paths {
	guard := filepath.Join(root, EnvGuardDir)
	return &Paths{
		Root:    root,
		Guard:   guard,
		Keys:    filepath.Join(guard, "keys"),
		Envs:    filepath.Join(guard, "envs"),
		Config:  filepath.Join(guard, "config.yaml"),
		Audit:   filepath.Join(guard, "audit.log"),
		PrivKey: filepath.Join(guard, "keys", "envguard.key"),
	}
}

// DefaultPaths returns Paths rooted at the current working directory.
func DefaultPaths() *Paths {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return ResolvePaths(cwd)
}

// UI holds the user-facing output streams and flag-driven behavior. All
// output goes through UI so we can centralize color, verbose, and redaction
// policy.
type UI struct {
	Out     io.Writer // stdout
	Err     io.Writer // stderr
	Verbose bool
	NoColor bool
	// DryRun is set by --dry-run; commands check this before side effects.
	DryRun bool
}

// NewUI builds a UI from the cobra flags.
func NewUI(cmd *cobra.Command) *UI {
	noColor := os.Getenv("NO_COLOR") != ""
	// Flag também enxerga as persistentes antes de o cobra processar os argumentos.
	if f := cmd.Flag("no-color"); f != nil && f.Value.String() == "true" {
		noColor = true
	}
	verbose, _ := cmd.Flags().GetBool("verbose")
	dry, _ := cmd.Flags().GetBool("dry-run")
	return &UI{
		Out:     cmd.OutOrStdout(),
		Err:     cmd.ErrOrStderr(),
		Verbose: verbose,
		NoColor: noColor,
		DryRun:  dry,
	}
}

// Print emits a normal line to stdout.
func (u *UI) Print(args ...any) {
	fmt.Fprintln(u.Out, args...)
}

// Printf emits a formatted line to stdout (with trailing newline).
func (u *UI) Printf(format string, args ...any) {
	fmt.Fprintf(u.Out, format+"\n", args...)
}

// Verbosef prints only when --verbose is set. Goes to stderr so stdout stays
// pipe-clean for ciphertext when --stdout is used.
func (u *UI) Verbosef(format string, args ...any) {
	if !u.Verbose {
		return
	}
	fmt.Fprintf(u.Err, format+"\n", args...)
}

// Errorf prints an error to stderr.
func (u *UI) Errorf(format string, args ...any) {
	fmt.Fprintf(u.Err, "error: "+format+"\n", args...)
}

// Successf prints a success line with an optional green checkmark.
func (u *UI) Successf(format string, args ...any) {
	mark := "✓"
	if u.NoColor {
		mark = "OK"
	} else {
		mark = green(u.NoColor, mark)
	}
	fmt.Fprintf(u.Out, "%s "+format+"\n", append([]any{mark}, args...)...)
}

// Warnf prints a warning line to stderr.
func (u *UI) Warnf(format string, args ...any) {
	mark := "!"
	if !u.NoColor {
		mark = yellow(u.NoColor, mark)
	}
	fmt.Fprintf(u.Err, "%s "+format+"\n", append([]any{mark}, args...)...)
}

// ANSI color helpers (respect NoColor and NO_COLOR).
func green(noColor bool, s string) string {
	if noColor {
		return s
	}
	return "\x1b[32m" + s + "\x1b[0m"
}

func yellow(noColor bool, s string) string {
	if noColor {
		return s
	}
	return "\x1b[33m" + s + "\x1b[0m"
}

func red(noColor bool, s string) string {
	if noColor {
		return s
	}
	return "\x1b[31m" + s + "\x1b[0m"
}

// ExitError is a sentinel returned from RunE handlers to indicate a specific
// exit code. cobra itself does not support custom exit codes; we intercept
// in Execute().
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit %d", e.Code)
	}
	return e.Err.Error()
}

// NewExit wraps an error with a desired exit code.
func NewExit(code int, err error) *ExitError {
	return &ExitError{Code: code, Err: err}
}

// NewExitMsg is shorthand for NewExit(code, errors.New(msg)).
func NewExitMsg(code int, msg string) *ExitError {
	return &ExitError{Code: code, Err: errors.New(msg)}
}

// Execute is the entry point. It runs the root command and converts our
// ExitError into the right os.Exit code. We silenced cobra's own error
// printing (SilenceErrors=true on root) so we are the single source of
// truth for error output. Usage is still printed for arg-count errors etc.
func Execute() int {
	if err := rootCmd.Execute(); err != nil {
		var ee *ExitError
		if errors.As(err, &ee) {
			if ee.Err != nil {
				fmt.Fprintln(os.Stderr, "error:", ee.Err)
			}
			return ee.Code
		}
		// Non-ExitError: cobra validation (e.g. arg count). Print the
		// message and usage hint.
		fmt.Fprintln(os.Stderr, "error:", err)
		// Print usage only on validation errors (not on RunE errors which
		// already have user-friendly messages).
		if isUsageError(err) {
			fmt.Fprintln(os.Stderr, rootCmd.UsageString())
		}
		return ExitValidation
	}
	return ExitOK
}

// isUsageError returns true for cobra-built-in errors (flag parse, arg count)
// vs our own RunE-returned errors.
func isUsageError(err error) bool {
	// cobra wraps flag errors with pflag or returns a custom message that
	// mentions "flag" or "argument". We check the error message as a
	// best-effort heuristic.
	msg := err.Error()
	if strings.Contains(msg, "unknown flag") ||
		strings.Contains(msg, "invalid argument") ||
		strings.Contains(msg, "requires at least") ||
		strings.Contains(msg, "accepts") ||
		strings.Contains(msg, "unknown command") {
		return true
	}
	return false
}

// loadConfig loads .envguard/config.yaml from `p`. Returns a wrapped
// validation error if the file is missing or unparseable.
func loadConfig(p *Paths) (*config.Config, error) {
	c, err := config.Load(p.Config)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, NewExitMsg(ExitValidation, "config.yaml not found; run `envguard init` first")
		}
		return nil, NewExit(ExitValidation, fmt.Errorf("load config: %w", err))
	}
	return c, nil
}

// loadIdentity loads the local private key from envguard.key.
// Returns ExitCrypto if the key is missing or unreadable.
func loadIdentity(p *Paths) (*crypto.Identity, error) {
	data, err := os.ReadFile(p.PrivKey)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, NewExitMsg(ExitCrypto, "private key not found at "+p.PrivKey+"; run `envguard init`")
		}
		return nil, NewExit(ExitCrypto, fmt.Errorf("read private key: %w", err))
	}
	id, err := crypto.ParseIdentity(string(data), "")
	if err != nil {
		return nil, NewExit(ExitCrypto, fmt.Errorf("parse private key: %w", err))
	}
	return id, nil
}

// loadRecipients loads all age recipients for `envName` from config and
// parses each. Returns the parsed recipients + the comments (which we don't
// have here, but the function signature leaves room).
func loadRecipients(c *config.Config, envName string) ([]*crypto.Recipient, error) {
	env, ok := c.Envs[envName]
	if !ok {
		return nil, NewExitMsg(ExitValidation, "unknown env: "+envName)
	}
	if len(env.Recipients) == 0 {
		return nil, NewExitMsg(ExitValidation, "env "+envName+" has no recipients; add at least one with `envguard key add`")
	}
	out := make([]*crypto.Recipient, 0, len(env.Recipients))
	for _, r := range env.Recipients {
		parsed, err := crypto.ParseRecipient(r, "")
		if err != nil {
			return nil, NewExit(ExitValidation, fmt.Errorf("recipient %q: %w", r, err))
		}
		out = append(out, parsed)
	}
	return out, nil
}

// openAudit opens the audit logger (or returns nil if disabled).
func openAudit(p *Paths, c *config.Config) *audit.Logger {
	if !c.Audit.Enabled {
		return nil
	}
	l, err := audit.Open(p.Guard)
	if err != nil {
		// Audit failure is not fatal but is loud.
		fmt.Fprintf(os.Stderr, "warning: could not open audit log: %v\n", err)
		return nil
	}
	return l
}

// auditLog is a safe wrapper that ignores errors (audit is best-effort).
func auditLog(l *audit.Logger, e audit.Event) {
	if l == nil {
		return
	}
	_ = l.Log(e)
}

// isInteractive returns true if stdin is a TTY. We use this to decide
// whether to prompt vs. fail-loudly in CI.
func isInteractive() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// resolveEnvName returns envName or the default_env from config.
func resolveEnvName(c *config.Config, envName string) (string, error) {
	if envName != "" {
		return envName, nil
	}
	if c.DefaultEnv == "" {
		return "", NewExitMsg(ExitValidation, "no --env specified and config has no default_env")
	}
	return c.DefaultEnv, nil
}

// envFile resolves the encrypted-file path for envName. Returns absolute path.
func envFile(p *Paths, c *config.Config, envName string) (string, error) {
	env, ok := c.Envs[envName]
	if !ok {
		return "", NewExitMsg(ExitValidation, "unknown env: "+envName)
	}
	if env.File == "" {
		return "", NewExitMsg(ExitValidation, "env "+envName+" has no file configured")
	}
	// Resolve relative to .envguard/ root (so `envs/dev.env.enc` is under
	// .envguard/envs/dev.env.enc).
	if filepath.IsAbs(env.File) {
		return env.File, nil
	}
	return filepath.Join(p.Guard, env.File), nil
}

// rootCmd is built in root.go via init().
var rootCmd *cobra.Command

// padRight pads s with spaces to at least width chars. Used by diff table.
func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

// findPubNameForRecipient scans .envguard/keys/*.pub files for one whose
// parsed recipient matches `recipientStr`, and returns the basename (without
// the .pub suffix) of the matching file. Used by `rotate` to preserve the
// original .pub filename across rotations.
func findPubNameForRecipient(p *Paths, recipientStr string) string {
	entries, err := os.ReadDir(p.Keys)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.Keys, e.Name()))
		if err != nil {
			continue
		}
		r, _ := parsePubKeyFile(string(data))
		if r == recipientStr {
			// Strip .pub suffix.
			return strings.TrimSuffix(e.Name(), ".pub")
		}
	}
	return ""
}
