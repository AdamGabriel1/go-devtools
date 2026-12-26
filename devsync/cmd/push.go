package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
)

var pushFile string
var pushMessage string

var pushCmd = &cobra.Command{
	Use:   "push",
	Short: "Commit and push local changes to the remote",
	Long: `push imports every local target file listed in the active profile
into the store (encrypting sensitive ones with the age recipient),
commits the store, and pushes to the configured remote.

--file restricts the import to a single source path. --message overrides
the default commit message.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(false)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		cfg, err := app.Cfg.Load()
		if err != nil {
			return err
		}
		m, err := app.LoadActiveProfile()
		if err != nil {
			return err
		}
		if pushFile != "" {
			// Restrict the manifest to just this one file.
			f, ok := m.FindBySource(pushFile)
			if !ok {
				if f2, ok2 := m.FindByTarget(pushFile); ok2 {
					f = f2
				} else {
					return errNotFoundInProfile(pushFile)
				}
			}
			m.Files = []profile.File{f}
		}

		if app.UI.DryRun {
			for _, f := range m.Files {
				app.UI.DryRunf("would import %s -> store/%s%s", f.Target, f.Source, sensSuffix(f.Sensitive))
			}
			return nil
		}

		if err := app.ImportLocal(context.Background(), cfg, m); err != nil {
			return err
		}
		return app.Push(context.Background(), cfg, pushMessage)
	},
}

// sensSuffix returns " (sensitive)" when sensitive is true, else "".
func sensSuffix(sensitive bool) string {
	if sensitive {
		return " (sensitive, will be encrypted)"
	}
	return ""
}

// errNotFoundInProfile is a small helper so push and friends reuse the
// same diagnostic wording.
func errNotFoundInProfile(name string) error {
	return fmt.Errorf("file %q not in active profile", name)
}

func init() {
	pushCmd.Flags().StringVar(&pushFile, "file", "", "push only this source path")
	pushCmd.Flags().StringVarP(&pushMessage, "message", "m", "", "commit message (default: auto-generated)")
}
