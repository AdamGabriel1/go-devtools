package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var hookCmd = &cobra.Command{
	Use:   "hook",
	Short: "Run profile hooks manually",
	Long:  `hook runs a hook defined in the active profile's manifest. The only supported hook in this version is post_restore.`,
}

var hookRunCmd = &cobra.Command{
	Use:   "run <name>",
	Short: "Run a named hook (e.g. post_restore)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(false)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		m, err := app.LoadActiveProfile()
		if err != nil {
			return err
		}
		name := args[0]
		switch name {
		case "post_restore":
			if m.Hooks.PostRestore == "" {
				return fmt.Errorf("profile %q has no post_restore hook", m.Name)
			}
			path := m.Hooks.PostRestore
			return app.RunHook(context.Background(), name, path)
		default:
			return fmt.Errorf("unknown hook %q (supported: post_restore)", name)
		}
	},
}

func init() {
	hookCmd.AddCommand(hookRunCmd)
}
