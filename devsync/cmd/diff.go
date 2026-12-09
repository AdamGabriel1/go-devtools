package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var diffCmd = &cobra.Command{
	Use:   "diff <file>",
	Short: "Show a unified diff between the local file and the store version",
	Args:  cobra.ExactArgs(1),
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
		d, err := app.Diff(context.Background(), cfg, m, args[0])
		if err != nil {
			return err
		}
		if d == "" {
			fmt.Fprintln(cmd.OutOrStdout(), "no differences")
			return nil
		}
		fmt.Fprint(cmd.OutOrStdout(), d)
		return nil
	},
}
