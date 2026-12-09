package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var restoreAll bool
var restoreYes bool

var restoreCmd = &cobra.Command{
	Use:   "restore [<file>]",
	Short: "Restore files from the store to their targets",
	Long: `restore materialises one (or all) files from the store onto their
target paths. It always backs up the existing local file to
~/.devsync/backups/<timestamp>/<source> first, then writes the new file
(chmod 0600 for sensitive entries). After all files are restored, the
profile's post_restore hook runs if defined.

Use --all to restore every file in the active profile. Use --yes to
skip the per-file confirmation prompt.`,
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
		file := ""
		if len(args) > 0 {
			file = args[0]
		}
		return app.Restore(context.Background(), cfg, m, restoreAll, file, restoreYes)
	},
}

func init() {
	restoreCmd.Flags().BoolVar(&restoreAll, "all", false, "restore every file in the active profile")
	restoreCmd.Flags().BoolVarP(&restoreYes, "yes", "y", false, "answer yes to all confirmation prompts")
}
