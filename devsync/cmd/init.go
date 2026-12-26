package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/config"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
)

var initRemoteURL string
var initBranch string

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Create the ~/.devsync directory and an initial config.yaml",
	Long: `init creates the devsync directory layout under ~/.devsync (or
$DEVSYNC_HOME if set):

  ~/.devsync/
    config.yaml          # remote URL, active profile, age identity
    profiles/            # profile manifests (profiles/<name>.yaml)
    store/               # canonical source of truth for dotfiles
    state.json           # per-file hashes + timestamps + machine-id
    backups/             # pre-restore snapshots for rollback
    keys/age.key         # private age identity (mode 0600)

A new age identity is generated at keys/age.key and the matching
recipient (public key) is written into config.yaml. Sensitive files
listed in any profile manifest will be encrypted for that recipient
before they leave this machine.

init is idempotent: existing files are preserved.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(true)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		cfg := app.Cfg

		if cfg.IsInitialized() {
			app.UI.Info("devsync already initialized at %s", cfg.HomeDir)
			return nil
		}

		app.UI.Verbosef("creating devsync home at %s", cfg.HomeDir)
		if err := cfg.EnsureInit(initRemoteURL, initBranch, ""); err != nil {
			return fmt.Errorf("init: %w", err)
		}

		// Generate an age identity if none exists yet.
		keyPath := cfg.Path("keys", "age.key")
		if _, err := crypto.LoadIdentity(keyPath); err != nil {
			kp, err := crypto.GenerateKey()
			if err != nil {
				return fmt.Errorf("generating age key: %w", err)
			}
			if err := crypto.WriteIdentity(keyPath, kp); err != nil {
				return fmt.Errorf("writing age key: %w", err)
			}
			// Stash the recipient in config.yaml so other commands can
			// find it without re-reading the secret key file.
			loaded, _ := cfg.Load()
			loaded.Age.Recipient = kp.Public
			loaded.Age.IdentityFile = keyPath
			if err := cfg.Save(*loaded); err != nil {
				return err
			}
			app.UI.OK("generated age identity at %s", keyPath)
			app.UI.Info("age recipient (public key): %s", kp.Public)
		}

		// Seed an example personal.yaml profile so `devsync profile use
		// personal` works immediately.
		example := &profile.Manifest{
			Name: "personal",
			Files: []profile.File{
				{Source: "bashrc", Target: "~/.bashrc"},
				{Source: "vimrc", Target: "~/.vimrc"},
			},
		}
		if err := profile.Save(cfg.ProfilesDir(), example); err != nil {
			return fmt.Errorf("seeding personal profile: %w", err)
		}
		app.UI.OK("wrote example profile: profiles/personal.yaml")

		// Show the next-step guidance.
		app.UI.Arrow("next: `devsync profile use personal` then `devsync profile show personal`")
		return nil
	},
}

func init() {
	initCmd.Flags().StringVar(&initRemoteURL, "remote", "", "git URL of the canonical dotfiles repo (optional; can be set later)")
	initCmd.Flags().StringVar(&initBranch, "branch", "main", "git branch to use (default: main)")
	_ = config.SecretMode // keep config import live even if constants are not used here
}
