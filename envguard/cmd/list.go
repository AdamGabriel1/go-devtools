package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// newListCmd implements `envguard list`.
//
// Lists envs configured, recipients per env, and whether the local key is
// accepted in each env.
func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List configured envs and recipients",
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			c, err := loadConfig(p)
			if err != nil {
				return err
			}
			// Determine local pubkey.
			selfRecipient := ""
			if id, ierr := loadIdentity(p); ierr == nil {
				selfRecipient = id.Recipient().String()
			}
			for _, envName := range c.EnvNames() {
				env := c.Envs[envName]
				you := ""
				if selfRecipient != "" {
					for _, r := range env.Recipients {
						if r == selfRecipient {
							you = green(ui.NoColor, " (you can decrypt)")
							break
						}
						if c.IsRevoked(r) && r == selfRecipient {
							you = red(ui.NoColor, " (your key is REVOKED)")
						}
					}
				}
				rc := ""
				if env.RequireConfirm {
					rc = yellow(ui.NoColor, " [require_confirm]")
				}
				ui.Printf("env: %s%s%s", envName, rc, you)
				ui.Printf("  file:       %s", env.File)
				ui.Printf("  recipients: %d", len(env.Recipients))
				for _, r := range env.Recipients {
					marker := "    "
					if r == selfRecipient {
						marker = "  * "
					}
					ui.Printf("%s%s", marker, shortFingerprint(r))
				}
				ui.Printf("")
			}
			if len(c.RevokedRecipients) > 0 {
				ui.Printf("revoked recipients: %d", len(c.RevokedRecipients))
				for _, r := range c.RevokedRecipients {
					ui.Printf("  %s", shortFingerprint(r))
				}
			}
			return nil
		},
	}
	return cmd
}

// unused: keep fmt import alive even if pretty-print shrinks.
var _ = fmt.Sprint
