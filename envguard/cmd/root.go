package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// Version is set via ldflags (-ldflags "-X github.com/AdamGabriel1/envguard/cmd.Version=...").
var Version = "dev"

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "envguard",
		Short: "Encrypted .env manager with profiles (age-based)",
		Long: `envguard — encrypted .env manager with profiles.

It encrypts .env files per environment (dev/staging/prod) using age
multi-recipient encryption, runs commands with secrets injected into the
child process environment (never touching disk), and keeps a local audit
log of sensitive operations.

Quickstart:
  envguard init --name alice
  envguard encrypt .env --env=dev
  envguard exec --env=dev -- npm start

All commands support --help, --verbose, --no-color (and respect NO_COLOR).
Operations that touch secrets NEVER print values; values only appear with
--show-values + interactive confirmation.

Exit codes:
  0 success  1 generic  2 validation  3 crypto  4 confirm  5 exec (child)
`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// Persistent (transversal) flags.
	root.PersistentFlags().BoolP("verbose", "v", false, "verbose output (keys only; never values)")
	root.PersistentFlags().Bool("no-color", false, "disable color output (also respects NO_COLOR)")
	root.PersistentFlags().Bool("dry-run", false, "report what would happen without side effects")
	// Add subcommands.
	root.AddCommand(newInitCmd())
	root.AddCommand(newKeyCmd())
	root.AddCommand(newEncryptCmd())
	root.AddCommand(newDecryptCmd())
	root.AddCommand(newExecCmd())
	root.AddCommand(newDiffCmd())
	root.AddCommand(newRotateCmd())
	root.AddCommand(newAuditCmd())
	root.AddCommand(newListCmd())
	root.AddCommand(newVersionCmd())
	return root
}

func init() {
	rootCmd = newRootCmd()
}

// newVersionCmd implements `envguard version`.
func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the envguard version",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "envguard %s\n", Version)
			return nil
		},
	}
}
