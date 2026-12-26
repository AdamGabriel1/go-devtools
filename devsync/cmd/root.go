// Package cmd holds every Cobra command devsync exposes. The root
// command wires global flags (--verbose, --no-color, --dry-run) and
// constructs the shared *config.Manager and *ui.UI before delegating
// to subcommands.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"go.uber.org/zap/zapcore"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/app"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/config"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/log"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/ui"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/version"
)

// Global flags. They are populated by Cobra's PersistentFlags parser
// and read by helpers below.
var (
	flagVerbose bool
	flagNoColor bool
	flagDryRun  bool
)

// rootCmd is the devsync entrypoint.
var rootCmd = &cobra.Command{
	Use:   "devsync",
	Short: "Version and sync your dotfiles across machines",
	Long: `devsync keeps your dotfiles versioned and in sync across machines, with
profile-based contexts (work / personal / server), encrypted backup of
sensitive files, and bidirectional sync with conflict resolution.

Run ` + "`devsync init`" + ` to get started.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the root command. It is the only entrypoint called from
// main.go. It returns the process exit code so main can os.Exit cleanly
// without defers firing twice.
func Execute() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		// Print user-friendly errors to stderr; Cobra is silenced above.
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		return 1
	}
	return 0
}

// NewApp constructs an *app.App from global flags. Every subcommand
// calls this at the start of RunE so we share the same setup: load
// ~/.devsync (or $DEVSYNC_HOME), wire a *ui.UI, attach a logger if
// needed.
//
// allowNotInit should be true for commands that work before `init`
// (e.g. `init`, `version`, `machine-id` when missing). Otherwise a
// missing config returns an error suitable for direct user display.
func NewApp(allowNotInit bool) (*app.App, *log.Logger, error) {
	cfg, err := config.Default()
	if err != nil {
		return nil, nil, err
	}
	if !allowNotInit && !cfg.IsInitialized() {
		return nil, nil, fmt.Errorf("%w — run `devsync init` first", config.ErrNotInitialized)
	}
	color := !flagNoColor
	if flagNoColor {
		color = false
	}
	u := ui.New(os.Stdout, os.Stderr, ui.Options{
		Color:   color,
		Verbose: flagVerbose,
		DryRun:  flagDryRun,
	})
	// Logger is best-effort: if ~/.devsync/devsync.log can't be opened
	// (e.g. before init) we fall back to stderr-only logging.
	var lg *log.Logger
	if cfg.IsInitialized() {
		lg, _ = log.New(cfg.LogFile(), zapcore.InfoLevel)
	} else {
		lg, _ = log.New("", zapcore.InfoLevel)
	}
	return app.New(cfg, u), lg, nil
}

// init registers persistent flags and subcommands. Cobra calls init()
// automatically when the package is imported.
func init() {
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().BoolVar(&flagNoColor, "no-color", false, "disable colored output (also disabled when NO_COLOR is set or output is not a TTY)")
	rootCmd.PersistentFlags().BoolVar(&flagDryRun, "dry-run", false, "show what would be done without touching files")

	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(profileCmd)
	rootCmd.AddCommand(statusCmd)
	rootCmd.AddCommand(pullCmd)
	rootCmd.AddCommand(pushCmd)
	rootCmd.AddCommand(syncCmd)
	rootCmd.AddCommand(diffCmd)
	rootCmd.AddCommand(restoreCmd)
	rootCmd.AddCommand(hookCmd)
	rootCmd.AddCommand(machineIDCmd)
}

// versionCmd prints the devsync version (injected by -ldflags at
// goreleaser build time, "dev" otherwise).
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the devsync version",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Printf("devsync %s (commit: %s, built: %s)\n", version.Version, version.Commit, version.Date)
		return nil
	},
}
