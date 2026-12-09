package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show drift state of each file in the active profile",
	Long: `status compares the local target file, the last-known hash in
state.json, and the canonical store version to classify each file in
the active profile as:

  up-to-date  local matches state.json and the store
  modified    the user has edited the local file since the last restore
  out-of-sync the store (or remote) has moved on since the last restore
  missing     the local file does not exist yet`,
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
		st, err := app.State()
		if err != nil {
			return err
		}
		statuses, err := app.Status(context.Background(), m, cfg, st)
		if err != nil {
			return err
		}
		if len(statuses) == 0 {
			app.UI.Info("active profile %q has no files", cfg.ActiveProfile)
			return nil
		}
		fmt.Fprintln(cmd.OutOrStdout(), "SOURCE                           STATE          TARGET")
		for _, fs := range statuses {
			sens := ""
			if fs.Sensitive {
				sens = " *"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%-32s %-13s %s%s\n", fs.Source, fs.State, fs.Target, sens)
		}
		return nil
	},
}
