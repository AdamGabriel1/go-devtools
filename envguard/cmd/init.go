package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/config"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/gitignore"
)

// newInitCmd implements `envguard init [--name <nome>]`.
//
// Idempotent: running twice does NOT regenerate keys, does NOT duplicate
// gitignore entries, does NOT overwrite config.yaml if it exists.
func newInitCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize .envguard/ in the current directory",
		Long: `init creates the .envguard/ directory layout:

    .envguard/
    ├── keys/
    │   └── envguard.key   # age private key (0600, never committed)
    ├── envs/                # encrypted .env.<env>.enc files live here
    ├── config.yaml         # env → recipients mapping
    └── audit.log           # append-only audit log (JSONL)

The current user's public key is written to .envguard/keys/<name>.pub and
registered as a recipient for the default env (dev).

The .gitignore file (created if missing) is updated to:
  - exclude .env, .env.*, .envguard/keys/*.key
  - include .envguard/envs/*.enc (encrypted files ARE versioned)

Running init twice is safe: no keys are regenerated, no entries duplicated.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			if name == "" {
				name = defaultUserName()
			}
			// 1. Create directory structure.
			for _, dir := range []string{p.Guard, p.Keys, p.Envs} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("mkdir %s: %w", dir, err))
				}
			}
			// 2. Generate identity if envguard.key does not exist.
			idAlreadyExists := fileExists(p.PrivKey)
			var id *crypto.Identity
			var pubPath string
			if idAlreadyExists {
				ui.Verbosef("private key already exists at %s; reusing\n", p.PrivKey)
				loaded, err := loadIdentity(p)
				if err != nil {
					return err
				}
				id = loaded
				id.Comment = name
			} else {
				if ui.DryRun {
					ui.Printf("[dry-run] would generate age identity at %s\n", p.PrivKey)
					return nil
				}
				newID, err := crypto.GenerateIdentity(name)
				if err != nil {
					return NewExit(ExitCrypto, fmt.Errorf("generate identity: %w", err))
				}
				id = newID
				// Write private key 0600.
				if err := os.WriteFile(p.PrivKey, []byte(id.String()), 0o600); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write private key: %w", err))
				}
			}
			pubPath = filepath.Join(p.Keys, name+".pub")
			// 3. Write public key file (idempotent overwrite is fine; it
			// contains the same canonical age1... string). We include a
			// trailing comment so `key list` can show the name.
			if !ui.DryRun {
				if err := os.WriteFile(pubPath, []byte(id.Recipient().String()+"  # "+name+"\n"), 0o644); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("write public key: %w", err))
				}
			}
			// 4. Create / merge config.yaml.
			var c *config.Config
			if cfg, err := config.Load(p.Config); err == nil {
				// Existing config: just ensure `dev` env exists and that
				// our recipient is registered.
				c = cfg
				ui.Verbosef("config.yaml exists; merging\n")
			} else if os.IsNotExist(err) {
				c = config.NewDefault("dev")
			} else {
				return NewExit(ExitValidation, fmt.Errorf("load existing config: %w", err))
			}
			// Ensure default env exists.
			c.AddEnv(c.DefaultEnv, "")
			// Register the user's recipient on the default env (idempotent).
			if !ui.DryRun {
				if err := c.AddRecipient(c.DefaultEnv, id.Recipient().String()); err != nil {
					return NewExit(ExitValidation, fmt.Errorf("add self recipient: %w", err))
				}
				if err := c.SaveAs(p.Config); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("save config: %w", err))
				}
			}
			// 5. Update .gitignore (idempotent).
			gitignorePath := filepath.Join(p.Root, ".gitignore")
			if !ui.DryRun {
				if _, err := gitignore.Ensure(gitignorePath); err != nil {
					return NewExit(ExitGeneric, fmt.Errorf("update .gitignore: %w", err))
				}
			}
			// 6. Audit log (create empty + log init).
			if !ui.DryRun {
				logger := openAudit(p, c)
				auditLog(logger, audit.Event{
					Kind: audit.KindInit,
					Env:  c.DefaultEnv,
				})
				if logger != nil {
					_ = logger.Close()
				}
			}
			// 7. User feedback.
			ui.Successf("initialized %s", p.Guard)
			ui.Printf("  private key: %s (0600; NEVER commit)", p.PrivKey)
			ui.Printf("  public key:  %s", pubPath)
			ui.Printf("  config:      %s", p.Config)
			ui.Printf("  audit log:   %s", p.Audit)
			ui.Printf("  gitignore:   %s", gitignorePath)
			if !idAlreadyExists {
				ui.Printf("")
				ui.Printf("Next steps:")
				ui.Printf("  1. Add teammates' public keys: envguard key add alice.pub --env=dev")
				ui.Printf("  2. Encrypt your .env:         envguard encrypt .env --env=dev")
				ui.Printf("  3. Run with secrets injected: envguard exec --env=dev -- npm start")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name for the local identity (default: current user)")
	return cmd
}

// fileExists returns true if path exists (any type).
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// defaultUserName returns the OS user for naming keys.
func defaultUserName() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "user"
}
