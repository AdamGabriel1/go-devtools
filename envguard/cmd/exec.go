package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/confirm"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/execenv"
)

// newExecCmd implements `envguard exec --env=<env> -- <cmd> [args...]`.
//
// Security-critical flow:
//  1. Decrypt .env.<env>.enc to memory ([]byte).
//  2. Parse KEY=VALUE pairs.
//  3. Build env slice (shell + secrets; secrets win).
//  4. Set cmd.Env, wire stdio, start child, forward signals, wait.
//  5. After Wait, WIPE the decrypted bytes (best-effort).
//  6. Audit: log env + cmd + exit (NEVER values, NEVER key names by default
//     unless --verbose and redaction policy allows).
func newExecCmd() *cobra.Command {
	var envName string
	var yes bool
	var force bool
	var strict bool
	cmd := &cobra.Command{
		Use:   "exec -- <cmd> [args...]",
		Short: "Run a command with secrets injected into its environment",
		Long: `exec decrypts the .env.<env>.enc file in memory, parses KEY=VALUE
pairs, and runs the given command with those vars set in its environment.

  envguard exec --env=dev -- npm start
  envguard exec --env=prod --force -- docker compose up

Security guarantees:
  - Secrets NEVER touch disk (no temp file, no swap file we create).
  - Secrets NEVER appear in the parent process env (only the child).
  - After the child exits, the decrypted bytes are best-effort zeroed.
  - The audit log records env, cmd, exit code, and (optionally) key COUNT.
    Key NAMES are only logged with --verbose; VALUES are NEVER logged.
  - SIGINT/SIGTERM/SIGWINCH (Unix) are forwarded to the child.

Exit codes:
  3 crypto failure
  4 confirmation denied
  5 exec failure (propagates child exit code if nonzero known)
`,
		// We need to support `--` to separate our flags from child args.
		DisableFlagParsing: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			envName, err = resolveEnvName(c, envName)
			if err != nil {
				return err
			}
			// Pop the `--` separator from args (cobra leaves it in).
			childArgs := stripSeparator(args)
			if len(childArgs) == 0 {
				return NewExitMsg(ExitValidation, "exec: no command specified (use `envguard exec --env=dev -- npm start`)")
			}
			childName := childArgs[0]
			childArgs = childArgs[1:]
			// Confirmations.
			env, ok := c.Envs[envName]
			pol := confirm.Policy{
				Yes:            yes,
				Force:          force,
				RequireConfirm: ok && env.RequireConfirm,
				NonInteractive: !isInteractive(),
			}
			if err := pol.Decide(fmt.Sprintf("exec env=%s cmd=%s", envName, childName)); err != nil {
				if errors.Is(err, confirm.ErrNeedsForce) {
					ui.Errorf("env %q has require_confirm=true; pass --force to proceed (or run with TTY and confirm)", envName)
					return NewExit(ExitConfirm, err)
				}
				ui.Errorf("aborted")
				return NewExit(ExitConfirm, err)
			}
			// Load identity.
			id, err := loadIdentity(p)
			if err != nil {
				return err
			}
			// Resolve .enc path.
			encPath, err := envFile(p, c, envName)
			if err != nil {
				return err
			}
			// Read ciphertext.
			ct, rerr := os.ReadFile(encPath)
			if rerr != nil {
				if os.IsNotExist(rerr) {
					return NewExitMsg(ExitValidation, "encrypted file not found: "+encPath+" (run `envguard encrypt` first)")
				}
				return NewExit(ExitGeneric, fmt.Errorf("read %s: %w", encPath, rerr))
			}
			// Decrypt in memory.
			plain, derr := crypto.Decrypt(ct, id)
			if derr != nil {
				return NewExit(ExitCrypto, fmt.Errorf("decrypt: %w", derr))
			}
			defer crypto.Wipe(plain)
			// Parse .env pairs.
			items, perr := dotenv.Parse(plain)
			if perr != nil {
				return NewExit(ExitValidation, fmt.Errorf("parse decrypted .env: %w", perr))
			}
			// Build child env (secrets override shell vars; strict fails on collision).
			envSlice, _, berr := execenv.Build(items, strict)
			if berr != nil {
				var ce *execenv.ErrCollision
				if errors.As(berr, &ce) {
					ui.Errorf("refusing to override shell vars (use without --strict to allow): %v", ce.Keys)
				}
				return NewExit(ExitValidation, berr)
			}
			// Verbose info line (NAMES/VALUES never shown).
			if ui.Verbose {
				ui.Verbosef("→ env=%s (%d vars injected) — executing: %s %s\n",
					envName, len(items), childName, strings.Join(childArgs, " "))
			}
			if ui.DryRun {
				ui.Printf("[dry-run] would exec: %s %s (env=%s, %d vars)\n",
					childName, strings.Join(childArgs, " "), envName, len(items))
				return nil
			}
			// Build command.
			child := exec.Command(childName, childArgs...)
			child.Env = envSlice
			child.Stdin = os.Stdin
			child.Stdout = os.Stdout
			child.Stderr = os.Stderr
			// Forward signals to child.
			stop := execenv.ForwardSignals(child)
			defer stop()
			// Start child.
			if err := child.Start(); err != nil {
				if errors.Is(err, exec.ErrNotFound) {
					return NewExitMsg(ExitExec, "command not found: "+childName)
				}
				return NewExit(ExitExec, fmt.Errorf("start: %w", err))
			}
			// Wait.
			werr := child.Wait()
			exitCode := 0
			if werr != nil {
				// Try to extract the real exit code.
				if ee, ok := werr.(*exec.ExitError); ok {
					exitCode = ee.ExitCode()
				} else {
					// Signal-induced death.
					exitCode = ExitExec
				}
			}
			// Audit (key names only if verbose; always count).
			var names []string
			if ui.Verbose {
				for _, kv := range items {
					names = append(names, kv.Key)
				}
			}
			logger := openAudit(p, c)
			auditLog(logger, audit.Event{
				Kind:     audit.KindExec,
				Env:      envName,
				Cmd:      childName + " " + strings.Join(childArgs, " "),
				Exit:     exitCode,
				KeyCount: len(items),
				KeyNames: names,
			})
			if logger != nil {
				_ = logger.Close()
			}
			if werr != nil {
				// Propagate the child's exit code.
				os.Exit(exitCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "target env (default: config default_env)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmations")
	cmd.Flags().BoolVar(&force, "force", false, "force operation on require_confirm envs (e.g. prod)")
	cmd.Flags().BoolVar(&strict, "strict", false, "fail if .enc vars would override existing shell vars")
	return cmd
}

// stripSeparator removes a single leading `--` from args (cobra leaves it
// in when DisableFlagParsing is false). Returns args unchanged if no
// separator.
func stripSeparator(args []string) []string {
	for i, a := range args {
		if a == "--" {
			out := make([]string, 0, len(args)-1)
			out = append(out, args[:i]...)
			out = append(out, args[i+1:]...)
			return out
		}
	}
	return args
}

// FormatExitCode is exposed for tests to assert expected exit code mapping.
func FormatExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	var se *os.Signal
	if errors.As(err, se) {
		return 128 + int(signalToCode(*se))
	}
	return ExitExec
}

// signalToCode returns a numeric value for a signal (Linux convention).
func signalToCode(s os.Signal) syscall.Signal {
	if v, ok := s.(syscall.Signal); ok {
		return v
	}
	return 0
}

// unused: keep strconv import valid even if FormatExitCode is not called in
// all build configurations.
var _ = strconv.Itoa
