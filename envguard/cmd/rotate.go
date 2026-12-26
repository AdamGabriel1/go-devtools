package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/confirm"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
)

// newRotateCmd implements `envguard rotate [--env <env>] [--new-identity]`.
//
// Rotation flow (per spec):
//  1. Confirm (prod requires force; --env=prod requires both --yes and --force).
//  2. Generate new identity; write envguard.key.new.
//  3. For each .enc in env (or all): decrypt with current key, re-encrypt
//     with recipients updated to include the new pubkey (and exclude the
//     old one if it was a member).
//  4. Atomic rename each .enc.
//  5. Move envguard.key → envguard.key.old.<ts>; envguard.key.new → envguard.key.
//  6. Mark old recipient revoked in config.yaml.
//  7. Audit + print instructions.
func newRotateCmd() *cobra.Command {
	var envName string
	var newIdentityPath string
	var yes bool
	var force bool
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Rotate the local age key and re-encrypt envs",
		Long: `rotate generates a new age identity, re-encrypts all .enc files
to include the new public key (and excludes the old one), then atomically
swaps the private key.

  envguard rotate                       # all envs
  envguard rotate --env=prod --force    # prod env (requires force)

Use --new-identity=<path> to promote an EXISTING new private key file to
primary instead of generating one. This is the team rotation flow: a teammate
shares their age1... public key, you add it via ` + "`envguard key add`" + `, run
` + "`envguard rotate --new-identity=path/to/new.key`" + `, and now both can decrypt
until the old key is removed from config (manual step).

Exit codes:
  3 crypto failure
  4 confirmation denied
`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			envs := c.EnvNames()
			if envName != "" {
				if _, ok := c.Envs[envName]; !ok {
					return NewExitMsg(ExitValidation, "unknown env: "+envName)
				}
				envs = []string{envName}
			}
			// Confirmation: any env with require_confirm=true in the set
			// requires force + (yes OR interactive prompt).
			anyRC := false
			for _, e := range envs {
				if c.Envs[e].RequireConfirm {
					anyRC = true
				}
			}
			pol := confirm.Policy{
				Yes:            yes,
				Force:          force,
				RequireConfirm: anyRC,
				NonInteractive: !isInteractive(),
			}
			if err := pol.Decide(fmt.Sprintf("rotate envs=[%s]", strings.Join(envs, ","))); err != nil {
				if errors.Is(err, confirm.ErrNeedsForce) {
					ui.Errorf("one or more envs have require_confirm=true; pass --force")
					return NewExit(ExitConfirm, err)
				}
				ui.Errorf("aborted")
				return NewExit(ExitConfirm, err)
			}
			// Load current identity.
			oldID, err := loadIdentity(p)
			if err != nil {
				return err
			}
			// Determine new identity: either from --new-identity or generate.
			var newID *crypto.Identity
			var newPrivPath string
			if newIdentityPath != "" {
				data, rerr := os.ReadFile(newIdentityPath)
				if rerr != nil {
					return NewExit(ExitGeneric, fmt.Errorf("read --new-identity: %w", rerr))
				}
				parsed, perr := crypto.ParseIdentity(string(data), oldID.Comment)
				if perr != nil {
					return NewExit(ExitCrypto, fmt.Errorf("parse --new-identity: %w", perr))
				}
				newID = parsed
			} else {
				gen, gerr := crypto.GenerateIdentity(oldID.Comment)
				if gerr != nil {
					return NewExit(ExitCrypto, fmt.Errorf("generate new identity: %w", gerr))
				}
				newID = gen
			}
			newPrivPath = filepath.Join(p.Keys, "envguard.key.new")
			// Write new private key (0600) — NOT yet the primary.
			if !ui.DryRun {
				if err := os.WriteFile(newPrivPath, []byte(newID.String()), 0o600); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write new private key: %w", err))
				}
			}
			// Re-encrypt each .enc for envs in the set, with updated
			// recipients:
			//   - old pubkey removed
			//   - new pubkey added
			//   - other recipients preserved
			// We decrypt with old identity and encrypt with the new list.
			oldPub := oldID.Recipient().String()
			newPub := newID.Recipient().String()
			ui.Verbosef("rotating: old=%s new=%s\n", oldPub[:8]+"…", newPub[:8]+"…")
			for _, env := range envs {
				encPath, ferr := envFile(p, c, env)
				if ferr != nil {
					return ferr
				}
				ct, rerr := os.ReadFile(encPath)
				if rerr != nil {
					if os.IsNotExist(rerr) {
						ui.Warnf("env %s: no encrypted file at %s; skipping", env, encPath)
						continue
					}
					return NewExit(ExitGeneric, fmt.Errorf("read %s: %w", encPath, rerr))
				}
				plain, derr := crypto.Decrypt(ct, oldID)
				if derr != nil {
					return NewExit(ExitCrypto, fmt.Errorf("decrypt %s: %w", encPath, derr))
				}
				// Build updated recipient list.
				var recipients []*crypto.Recipient
				// Take existing config recipients; remove old pub; add new pub.
				for _, r := range c.Envs[env].Recipients {
					if r == oldPub {
						continue
					}
					parsed, _ := crypto.ParseRecipient(r, "")
					if parsed != nil {
						recipients = append(recipients, parsed)
					}
				}
				// Ensure new pub present.
				alreadyHas := false
				for _, r := range recipients {
					if r.String() == newPub {
						alreadyHas = true
						break
					}
				}
				if !alreadyHas {
					recipients = append(recipients, newID.Recipient())
				}
				if len(recipients) == 0 {
					// Safety: never re-encrypt with zero recipients (would be
					// unrecoverable). Restore old pub as fallback.
					recipients = []*crypto.Recipient{oldID.Recipient()}
				}
				newCT, eerr := crypto.Encrypt(plain, recipients...)
				crypto.Wipe(plain)
				if eerr != nil {
					return NewExit(ExitCrypto, fmt.Errorf("re-encrypt %s: %w", encPath, eerr))
				}
				if !ui.DryRun {
					if err := atomicWriteFile(encPath, newCT, 0o644); err != nil {
						return NewExit(ExitGeneric, fmt.Errorf("atomic write %s: %w", encPath, err))
					}
				}
				// Update config: swap recipient string for this env.
				if !ui.DryRun {
					c.RemoveRecipient(env, oldPub)
					if err := c.AddRecipient(env, newPub); err != nil {
						ui.Warnf("could not add new recipient to env %s: %v", env, err)
					}
				}
				ui.Successf("env %s: re-encrypted with %d recipients (old key rotated out)", env, len(recipients))
			}
			if ui.DryRun {
				ui.Printf("[dry-run] would rotate keys; no files modified")
				return nil
			}
			// Save config (now reflects new recipient on each env).
			c.MarkRevoked(oldPub)
			if err := c.Save(); err != nil {
				return NewExit(ExitGeneric, fmt.Errorf("save config: %w", err))
			}
			// Atomic key swap.
			ts := time.Now().UTC().Format("20060102-150405")
			oldKeyPath := filepath.Join(p.Keys, "envguard.key.old."+ts)
			if err := os.Rename(p.PrivKey, oldKeyPath); err != nil {
				return NewExit(ExitGeneric, fmt.Errorf("move old key: %w", err))
			}
			if err := os.Rename(newPrivPath, p.PrivKey); err != nil {
				// Best-effort restore.
				_ = os.Rename(oldKeyPath, p.PrivKey)
				return NewExit(ExitGeneric, fmt.Errorf("promote new key: %w", err))
			}
			if err := os.Chmod(p.PrivKey, 0o600); err != nil {
				ui.Warnf("could not chmod %s to 0600: %v", p.PrivKey, err)
			}
			// Write new .pub file. Try to preserve the original filename
			// (e.g. alice.pub from init). If not found, fall back to the
			// identity comment or the OS user.
			pubName := oldID.Comment
			if pubName == "" {
				pubName = defaultUserName()
			}
			// Look for an existing <name>.pub file in .envguard/keys/ that
			// matches the OLD pubkey; if found, reuse that name (so the
			// filename stays stable across rotations).
			if existing := findPubNameForRecipient(p, oldPub); existing != "" {
				pubName = existing
			}
			newPubPath := filepath.Join(p.Keys, pubName+".pub")
			if err := os.WriteFile(newPubPath, []byte(newPub+"  # "+pubName+"\n"), 0o644); err != nil {
				ui.Warnf("could not write %s: %v", newPubPath, err)
			}
			// Audit.
			logger := openAudit(p, c)
			auditLog(logger, audit.Event{
				Kind: audit.KindRotate,
				Env:  envName,
				Cmd:  "old=" + oldPub[:8] + "… new=" + newPub[:8] + "…",
			})
			if logger != nil {
				_ = logger.Close()
			}
			ui.Successf("rotation complete")
			ui.Printf("  old key:    %s (revoked; keep until team has migrated)", oldKeyPath)
			ui.Printf("  new key:    %s", p.PrivKey)
			ui.Printf("  new pubkey: %s", newPubPath)
			ui.Printf("")
			ui.Printf("Next steps:")
			ui.Printf("  1. Commit .envguard/config.yaml + .envguard/envs/*.enc to git.")
			ui.Printf("  2. Each teammate should run `envguard encrypt` again for any")
			ui.Printf("     local .env files they manage.")
			ui.Printf("  3. Once all teammates confirm they can decrypt, delete %s", oldKeyPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "env to rotate (default: all envs)")
	cmd.Flags().StringVar(&newIdentityPath, "new-identity", "", "path to existing new private key file (team rotation)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation prompts")
	cmd.Flags().BoolVar(&force, "force", false, "force rotation on require_confirm envs")
	return cmd
}
