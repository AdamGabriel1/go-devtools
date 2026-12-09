package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var syncYes bool

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Pull, resolve conflicts, and push in one step",
	Long: `sync is the all-in-one command: it imports local edits into the
store, pulls the remote, walks through any conflicts (asking whether to
keep local or take remote for each divergent file), and then pushes.

Use --yes to skip confirmation prompts and prefer the local version in
case of conflicts (useful in non-interactive contexts).`,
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
		return app.Sync(context.Background(), cfg, m, syncYes)
	},
}

func init() {
	syncCmd.Flags().BoolVar(&syncYes, "yes", false, "answer yes to all prompts (prefer local on conflict)")
}
