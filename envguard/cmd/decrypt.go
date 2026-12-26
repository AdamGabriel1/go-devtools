package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/config"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/confirm"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
)

// newDecryptCmd implements `envguard decrypt <file.env.enc> [--env] [--out] [--stdout]`.
func newDecryptCmd() *cobra.Command {
	var envName string
	var outPath string
	var stdout bool
	var yes bool
	var force bool
	cmd := &cobra.Command{
		Use:   "decrypt <file.env.enc>",
		Short: "Decrypt an .env.<env>.enc to a file or stdout",
		Long: `decrypt reads an armored age file, decrypts it with the local
private key, and writes the plaintext to --out (default: ./.env, mode 0600).

  envguard decrypt .envguard/envs/dev.env.enc --out .env
  envguard decrypt .envguard/envs/prod.env.enc --out .env --force

Use --stdout to write plaintext to stdout (no file written, no confirmation
asked). This is the standard mode for piping:

  envguard decrypt .envguard/envs/dev.env.enc --stdout | head -n 2

For envs with require_confirm=true (e.g. prod), interactive prompts require
both a TTY and the user to confirm; --yes alone is NOT enough in non-TTY
contexts — you must pass --force to override.

Exit codes:
  3 crypto failure (key missing, ciphertext corrupt, recipient unknown)
  4 confirmation denied or missing in non-TTY context
`,
		Args: cobra.ExactArgs(1),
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
			// Load identity.
			id, err := loadIdentity(p)
			if err != nil {
				return err
			}
			// Read ciphertext.
			srcPath := args[0]
			ct, rerr := os.ReadFile(srcPath)
			if rerr != nil {
				return NewExit(ExitGeneric, fmt.Errorf("read %s: %w", srcPath, rerr))
			}
			if !crypto.IsArmored(ct) {
				return NewExitMsg(ExitCrypto, "input is not an armored age file (expected BEGIN AGE ENCRYPTED FILE)")
			}
			// Decrypt.
			plain, derr := crypto.Decrypt(ct, id)
			if derr != nil {
				return NewExit(ExitCrypto, fmt.Errorf("decrypt: %w", derr))
			}
			defer crypto.Wipe(plain)
			// --stdout: emit and exit (no confirmation).
			if stdout {
				if _, werr := os.Stdout.Write(plain); werr != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write stdout: %w", werr))
				}
				logDecryptAudit(p, c, envName, plain)
				return nil
			}
			// Default out path: ./.env
			if outPath == "" {
				outPath = filepath.Join(p.Root, ".env")
			}
			// Confirmations:
			//   - prod / require_confirm envs: need force in CI, or prompt
			//     interactively.
			//   - File overwrite: also ask.
			env, ok := c.Envs[envName]
			pol := confirm.Policy{
				Yes:            yes,
				Force:          force,
				RequireConfirm: ok && env.RequireConfirm,
				NonInteractive: !isInteractive(),
			}
			if err := pol.Decide(fmt.Sprintf("decrypt env=%s to %s", envName, outPath)); err != nil {
				if errors.Is(err, confirm.ErrNeedsForce) {
					ui.Errorf("env %q has require_confirm=true; pass --force to proceed in non-interactive context", envName)
					return NewExit(ExitConfirm, err)
				}
				ui.Errorf("aborted")
				return NewExit(ExitConfirm, err)
			}
			// Overwrite check.
			if fileExists(outPath) && !yes && !force {
				if !ui.DryRun {
					overwrite, _ := confirm.AskYesNo(os.Stdin, os.Stderr,
						fmt.Sprintf("file %s exists; overwrite?", outPath))
					if !overwrite {
						ui.Errorf("aborted (use --yes to skip overwrite check)")
						return NewExitMsg(ExitConfirm, "overwrite declined")
					}
				}
			}
			if ui.DryRun {
				ui.Printf("[dry-run] would write plaintext to %s (mode 0600)\n", outPath)
				return nil
			}
			// Atomic write 0600 via temp+rename.
			if err := atomicWriteFile(outPath, plain, 0o600); err != nil {
				return NewExit(ExitGeneric, fmt.Errorf("write %s: %w", outPath, err))
			}
			ui.Successf("decrypted → %s (mode 0600)", outPath)
			logDecryptAudit(p, c, envName, plain)
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "target env (default: config default_env)")
	cmd.Flags().StringVar(&outPath, "out", "", "output path (default: ./.env)")
	cmd.Flags().BoolVar(&stdout, "stdout", false, "write plaintext to stdout (no file written; no confirmation)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmations (NOT sufficient for prod/require_confirm envs without --force)")
	cmd.Flags().BoolVar(&force, "force", false, "force operation on require_confirm envs")
	return cmd
}

// logDecryptAudit records a decrypt event. Key names only — never values.
func logDecryptAudit(p *Paths, c *config.Config, envName string, plain []byte) {
	logger := openAudit(p, c)
	defer func() { _ = logger.Close() }()
	if logger == nil {
		return
	}
	var names []string
	if items, perr := dotenv.Parse(plain); perr == nil {
		for _, kv := range items {
			names = append(names, kv.Key)
		}
	}
	auditLog(logger, audit.Event{
		Kind:     audit.KindDecrypt,
		Env:      envName,
		KeyNames: names,
		KeyCount: len(names),
	})
}
