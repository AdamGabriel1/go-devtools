package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
)

// newEncryptCmd implements `envguard encrypt <file.env> --env=<env> [--stdout]`.
//
// Security notes:
//   - Plaintext is read from disk (caller's responsibility to have it
//     locally; it is NEVER fetched from network).
//   - Ciphertext is written to .envguard/envs/<env>.env.enc via temp+rename.
//   - With --stdout, ciphertext goes to stdout and never touches disk.
func newEncryptCmd() *cobra.Command {
	var envName string
	var stdout bool
	cmd := &cobra.Command{
		Use:   "encrypt <file.env>",
		Short: "Encrypt a .env file for the given env's recipients",
		Long: `encrypt reads the .env file at <file.env>, encrypts it for ALL
recipients registered for --env (in config.yaml), and writes the armored
ciphertext.

  envguard encrypt .env --env=prod

The decrypted payload is the original .env bytes verbatim (no transformation).
The output is armored (` + "`-----BEGIN AGE ENCRYPTED FILE-----`" + `) so it
plays nicely with git diff and merges.

Use --stdout to write ciphertext to stdout instead of .envguard/envs/<env>.env.enc
(useful for piping into another tool or a custom storage location).
`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			envName, err := resolveEnvName(c, envName)
			if err != nil {
				return err
			}
			// Read plaintext .env from disk.
			srcPath := args[0]
			plain, rerr := os.ReadFile(srcPath)
			if rerr != nil {
				return NewExit(ExitGeneric, fmt.Errorf("read %s: %w", srcPath, rerr))
			}
			// Validate parseable (does NOT modify plaintext).
			if items, perr := dotenv.Parse(plain); perr != nil {
				return NewExit(ExitValidation, fmt.Errorf("parse .env: %w", perr))
			} else {
				ui.Verbosef("parsed %d keys from %s\n", len(items), srcPath)
			}
			// Load recipients.
			recipients, err := loadRecipients(c, envName)
			if err != nil {
				return err
			}
			ui.Verbosef("encrypting for %d recipients on env %q\n", len(recipients), envName)
			if ui.DryRun {
				ui.Printf("[dry-run] would encrypt %s → %s (recipients: %d)\n",
					srcPath, outFileDisplay(p, c, envName), len(recipients))
				return nil
			}
			// Encrypt.
			ct, eerr := crypto.Encrypt(plain, recipients...)
			if eerr != nil {
				return NewExit(ExitCrypto, fmt.Errorf("encrypt: %w", eerr))
			}
			// Write output.
			var keyNames []string
			if items, _ := dotenv.Parse(plain); len(items) > 0 {
				for _, kv := range items {
					keyNames = append(keyNames, kv.Key)
				}
			}
			if stdout {
				// Raw ciphertext to stdout, no banner. Audit as normal.
				if _, werr := os.Stdout.Write(ct); werr != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write stdout: %w", werr))
				}
			} else {
				outPath, _ := envFile(p, c, envName)
				if err := atomicWriteFile(outPath, ct, 0o644); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write %s: %w", outPath, err))
				}
				ui.Successf("encrypted %s → %s (recipients: %d)",
					srcPath, outPath, len(recipients))
			}
			// Audit: log env + key COUNT + key NAMES (no values).
			logger := openAudit(p, c)
			auditLog(logger, audit.Event{
				Kind:     audit.KindEncrypt,
				Env:      envName,
				KeyCount: len(keyNames),
				KeyNames: keyNames,
			})
			if logger != nil {
				_ = logger.Close()
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "target env (default: config default_env)")
	cmd.Flags().BoolVar(&stdout, "stdout", false, "write ciphertext to stdout instead of file")
	return cmd
}

// atomicWriteFile writes data to path via temp+rename. Used by encrypt and
// decrypt (decrypt uses 0600; encrypt uses 0600 by default but 0644 is also
// fine since the file is encrypted).
func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := dirOfFile(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".env.enc.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// outFileDisplay returns the env-relative path for display (cleaner than CWD).
func outFileDisplay(p *Paths, c interface{}, envName string) string {
	return ".envguard/envs/" + envName + ".env.enc"
}

// dirOfFile returns the directory component of path, or "." if none.
func dirOfFile(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == os.PathSeparator {
			if i == 0 {
				return string(os.PathSeparator)
			}
			return path[:i]
		}
	}
	return "."
}
