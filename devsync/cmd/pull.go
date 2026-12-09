package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var pullFile string

var pullCmd = &cobra.Command{
	Use:   "pull",
	Short: "Fetch the canonical store from the remote",
	Long: `pull fetches the configured remote into ~/.devsync/store/. It does
not touch the local target files — use ` + "`devsync restore`" + ` afterwards to
materialise them.

With --file <source>, only that one entry is verified after the pull
(the remote is still fetched in full; this flag is mostly a sanity
check).`,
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
		if cfg.Remote.URL == "" {
			app.UI.Warn("no remote configured — set one with `devsync init --remote <url>` or edit config.yaml")
		}
		if app.UI.DryRun {
			app.UI.DryRunf("would pull from %s (%s)", cfg.Remote.URL, cfg.Remote.Branch)
			return nil
		}
		return app.Pull(context.Background(), cfg, pullFile)
	},
}

func init() {
	pullCmd.Flags().StringVar(&pullFile, "file", "", "verify only this source exists after pull")
}
