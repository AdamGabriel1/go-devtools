package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
)

// newKeyCmd builds the `envguard key` parent with `add` and `list` subcommands.
func newKeyCmd() *cobra.Command {
	key := &cobra.Command{
		Use:   "key",
		Short: "Manage age recipients (public keys)",
	}
	key.AddCommand(newKeyAddCmd())
	key.AddCommand(newKeyListCmd())
	return key
}

// newKeyAddCmd implements `envguard key add <path.pub> [--env <env>]`.
//
// The pubkey file must contain a single age1... recipient string (leading/
// trailing whitespace and a trailing comment after `#` is tolerated).
// If --env is omitted, the recipient is added to ALL configured envs.
func newKeyAddCmd() *cobra.Command {
	var envName string
	cmd := &cobra.Command{
		Use:   "add <pubkey-file>",
		Short: "Register a teammate's public key as a recipient",
		Long: `add reads an age1... public key from the given file and registers
it as a recipient for one or all envs.

  envguard key add alice.pub --env=dev      # only dev
  envguard key add bob.pub                   # all envs

The pubkey file may have a trailing comment after the key:

  age1xyxy...   # alice@laptop
`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			pubPath := args[0]
			data, rerr := os.ReadFile(pubPath)
			if rerr != nil {
				return NewExit(ExitValidation, fmt.Errorf("read pubkey: %w", rerr))
			}
			recipientStr, comment := parsePubKeyFile(string(data))
			if recipientStr == "" {
				return NewExitMsg(ExitValidation, "pubkey file is empty or malformed")
			}
			// Validate by parsing.
			r, perr := crypto.ParseRecipient(recipientStr, comment)
			if perr != nil {
				return NewExit(ExitValidation, fmt.Errorf("parse recipient: %w", perr))
			}
			// Save a copy of the .pub file in .envguard/keys/<basename>.pub
			// so that `key list` can show comments even after the file is moved.
			basename := filepath.Base(pubPath)
			localPubPath := filepath.Join(p.Keys, basename)
			if !ui.DryRun {
				if err := os.MkdirAll(p.Keys, 0o755); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("mkdir keys: %w", err))
				}
				if err := os.WriteFile(localPubPath, []byte(recipientStr+optionalComment(comment)), 0o644); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("save local .pub: %w", err))
				}
			}
			// Determine the envs to update.
			envsToUpdate := []string{}
			if envName == "" {
				envsToUpdate = c.EnvNames()
			} else {
				if _, ok := c.Envs[envName]; !ok {
					return NewExitMsg(ExitValidation, "unknown env: "+envName)
				}
				envsToUpdate = append(envsToUpdate, envName)
			}
			if ui.DryRun {
				ui.Printf("[dry-run] would add recipient %s to envs: %s\n", r.Fingerprint(), strings.Join(envsToUpdate, ", "))
				return nil
			}
			// Add recipient to config.
			if err := c.AddRecipient(envName, recipientStr); err != nil {
				return NewExit(ExitValidation, fmt.Errorf("add recipient: %w", err))
			}
			if err := c.Save(); err != nil {
				return NewExit(ExitGeneric, fmt.Errorf("save config: %w", err))
			}
			// Audit.
			logger := openAudit(p, c)
			auditLog(logger, audit.Event{
				Kind: audit.KindKeyAdd,
				Env:  envName,
				Cmd:  basename,
			})
			if logger != nil {
				_ = logger.Close()
			}
			// Warn the user that existing .enc files must be re-encrypted.
			ui.Successf("added recipient %s (%s) to: %s",
				r.Fingerprint(), comment, strings.Join(envsToUpdate, ", "))
			ui.Warnf("existing .env.<env>.enc files are NOT automatically re-encrypted")
			ui.Warnf("  re-encrypt with: envguard encrypt <file.env> --env=<env> (for each env)")
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "env to add the recipient to (default: all envs)")
	return cmd
}

// newKeyListCmd implements `envguard key list [--env <env>]`.
func newKeyListCmd() *cobra.Command {
	var envName string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recipients per env (fingerprint + comment)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			// Load our own identity to mark "you".
			selfRecipient := ""
			if id, ierr := loadIdentity(p); ierr == nil {
				selfRecipient = id.Recipient().String()
			}
			// Audit (key_list is informational but we log it anyway).
			logger := openAudit(p, c)
			auditLog(logger, audit.Event{Kind: audit.KindKeyList, Env: envName})
			if logger != nil {
				_ = logger.Close()
			}
			envs := c.EnvNames()
			if envName != "" {
				envs = []string{envName}
				if _, ok := c.Envs[envName]; !ok {
					return NewExitMsg(ExitValidation, "unknown env: "+envName)
				}
			}
			for _, env := range envs {
				e := c.Envs[env]
				ui.Printf("env: %s (require_confirm=%v, %d recipients)",
					env, e.RequireConfirm, len(e.Recipients))
				for _, r := range e.Recipients {
					// Look up a .pub file in .envguard/keys/ that matches this
					// recipient to recover the comment.
					comment := ""
					if pubComment, ok := lookupPubComment(p, r); ok {
						comment = pubComment
					}
					fp := shortFingerprint(r)
					marker := "  "
					if r == selfRecipient {
						marker = "  (you) "
						if !ui.NoColor {
							marker = "  " + green(ui.NoColor, "(you)") + " "
						}
					}
					if c.IsRevoked(r) {
						marker = "  (revoked) "
						if !ui.NoColor {
							marker = "  " + red(ui.NoColor, "(revoked)") + " "
						}
					}
					ui.Printf("%s%-12s  %s", marker, fp, comment)
				}
				if env != envs[len(envs)-1] {
					ui.Printf("")
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "env to list recipients for (default: all)")
	return cmd
}

// parsePubKeyFile returns the recipient string and an optional comment.
// Format: `age1...   # comment` or `age1...` on a single line.
func parsePubKeyFile(s string) (recipient, comment string) {
	// Take the first non-empty, non-comment line.
	lines := strings.Split(s, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// If there's a `#` later in the line, split there.
		if idx := strings.Index(trimmed, " #"); idx > 0 {
			recipient = strings.TrimSpace(trimmed[:idx])
			comment = strings.TrimSpace(trimmed[idx+1:])
			// Strip leading `#`.
			comment = strings.TrimPrefix(comment, "#")
			comment = strings.TrimSpace(comment)
			return recipient, comment
		}
		return trimmed, ""
	}
	return "", ""
}

// optionalComment formats a comment for re-writing to the .pub file.
func optionalComment(comment string) string {
	if comment == "" {
		return "\n"
	}
	return "  # " + comment + "\n"
}

// lookupPubComment scans .envguard/keys/*.pub files for one whose parsed
// recipient matches `recipientStr`, and returns its comment (if any).
func lookupPubComment(p *Paths, recipientStr string) (string, bool) {
	entries, err := os.ReadDir(p.Keys)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.Keys, e.Name()))
		if err != nil {
			continue
		}
		r, c := parsePubKeyFile(string(data))
		if r == recipientStr {
			return c, true
		}
	}
	return "", false
}

// shortFingerprint returns the first 4 + last 4 chars of an age1... string.
func shortFingerprint(s string) string {
	if len(s) < 12 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}
