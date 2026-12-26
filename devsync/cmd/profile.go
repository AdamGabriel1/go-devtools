package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
)

var profileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Manage devsync profiles",
	Long: `profile sub-commands operate on manifests under
~/.devsync/profiles/<name>.yaml. A profile is a declarative list of
dotfile mappings (source path inside the store → target path on disk),
plus optional hooks and hostname filters.`,
}

var profileListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available profiles",
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(false)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		entries, err := profile.List(app.Cfg.ProfilesDir())
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			app.UI.Info("no profiles found under %s", app.Cfg.ProfilesDir())
			app.UI.Arrow("create one: `devsync profile use <name>` after seeding a manifest, or edit profiles/<name>.yaml manually")
			return nil
		}
		cfg, _ := app.Cfg.Load()
		active := ""
		if cfg != nil {
			active = cfg.ActiveProfile
		}
		for _, e := range entries {
			marker := " "
			if e.Name == active {
				marker = "*"
			}
			if e.Err != nil {
				app.UI.Warn("%s %s (parse error: %v)", marker, e.Name, e.Err)
				continue
			}
			fmt.Fprintf(os.Stdout, "%s %s\n", marker, e.Name)
		}
		return nil
	},
}

var profileUseCmd = &cobra.Command{
	Use:   "use [name]",
	Short: "Set the active profile (interactive TUI if no name given)",
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(false)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		entries, err := profile.List(app.Cfg.ProfilesDir())
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return fmt.Errorf("no profiles available — create one first (e.g. profiles/personal.yaml)")
		}
		var name string
		if len(args) > 0 {
			name = args[0]
		} else {
			options := make([]string, 0, len(entries))
			for _, e := range entries {
				options = append(options, e.Name)
			}
			picked, err := app.UI.PickPrompt(options)
			if err != nil {
				return err
			}
			name = picked
		}

		// Validate the profile exists and parses.
		m, err := profile.Load(app.Cfg.ProfilesDir(), name)
		if err != nil {
			return fmt.Errorf("loading profile %s: %w", name, err)
		}
		if err := m.Validate(); err != nil {
			return fmt.Errorf("invalid profile %s: %w", name, err)
		}

		if err := app.Cfg.SetActiveProfile(name); err != nil {
			return err
		}
		app.UI.OK("active profile set to %q", name)
		hostname, _ := os.Hostname()
		if !m.AppliesTo(hostname) {
			app.UI.Warn("profile %q may not apply to this host (%q) — check the hosts: section", name, hostname)
		}
		return nil
	},
}

var profileShowCmd = &cobra.Command{
	Use:   "show <name>",
	Short: "Display the resolved profile manifest",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		app, lg, err := NewApp(false)
		if err != nil {
			return err
		}
		if lg != nil {
			defer lg.Close()
		}
		name := args[0]
		m, err := profile.Load(app.Cfg.ProfilesDir(), name)
		if err != nil {
			return err
		}
		if err := m.Validate(); err != nil {
			return fmt.Errorf("invalid profile %s: %w", name, err)
		}
		hostname, _ := os.Hostname()
		fmt.Fprintf(os.Stdout, "profile: %s\n", name)
		fmt.Fprintf(os.Stdout, "applies to host %q: %t\n", hostname, m.AppliesTo(hostname))
		fmt.Fprintf(os.Stdout, "files (%d):\n", len(m.Files))
		for _, f := range m.Files {
			sens := ""
			if f.Sensitive {
				sens = " [sensitive]"
			}
			fmt.Fprintf(os.Stdout, "  %s -> %s%s\n", f.Source, f.Target, sens)
		}
		if m.Hooks.PostRestore != "" {
			fmt.Fprintf(os.Stdout, "hooks:\n  post_restore: %s\n", m.Hooks.PostRestore)
		}
		if len(m.Hosts.Include) > 0 || len(m.Hosts.Exclude) > 0 {
			fmt.Fprintf(os.Stdout, "hosts:\n")
			if len(m.Hosts.Include) > 0 {
				fmt.Fprintf(os.Stdout, "  include: %v\n", m.Hosts.Include)
			}
			if len(m.Hosts.Exclude) > 0 {
				fmt.Fprintf(os.Stdout, "  exclude: %v\n", m.Hosts.Exclude)
			}
		}
		return nil
	},
}

func init() {
	profileCmd.AddCommand(profileListCmd)
	profileCmd.AddCommand(profileUseCmd)
	profileCmd.AddCommand(profileShowCmd)
}
