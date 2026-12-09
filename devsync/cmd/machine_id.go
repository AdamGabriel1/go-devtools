package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var machineIDCmd = &cobra.Command{
	Use:   "machine-id",
	Short: "Print the devsync machine-id of this host",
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
		fmt.Fprintln(cmd.OutOrStdout(), cfg.MachineID)
		return nil
	},
}
