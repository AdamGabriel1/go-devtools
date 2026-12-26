package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
)

// newAuditCmd implements `envguard audit [--since <date>] [--json]`.
func newAuditCmd() *cobra.Command {
	var since string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Read the audit log",
		Long: `audit prints events from .envguard/audit.log in chronological order.
Events never contain secret values; only env names, key names (when allowed
by --verbose), counts, and commands.

  envguard audit
  envguard audit --since 2026-01-01 --json

Use --json for machine-readable JSONL output (one event per line).
`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			p := DefaultPaths()
			if !fileExists(p.Audit) {
				ui.Warnf("no audit log at %s", p.Audit)
				return nil
			}
			events, err := audit.ReadAll(p.Audit)
			if err != nil && len(events) == 0 {
				return NewExit(ExitGeneric, fmt.Errorf("read audit log: %w", err))
			}
			// Filter by --since.
			if since != "" {
				ts, perr := time.Parse("2006-01-02", since)
				if perr != nil {
					return NewExitMsg(ExitValidation, "--since expects YYYY-MM-DD")
				}
				var filtered []audit.Event
				for _, e := range events {
					et, err := time.Parse(time.RFC3339, e.TS)
					if err != nil {
						continue
					}
					if !et.Before(ts) {
						filtered = append(filtered, e)
					}
				}
				events = filtered
			}
			if len(events) == 0 {
				ui.Printf("(no audit events)")
				return nil
			}
			// Stable sort by timestamp (events may not be sorted if log
			// was written concurrently, though our logger serializes).
			sort.SliceStable(events, func(i, j int) bool {
				return events[i].TS < events[j].TS
			})
			if asJSON {
				for _, e := range events {
					b, _ := json.Marshal(e)
					fmt.Fprintln(os.Stdout, string(b))
				}
				return nil
			}
			// Pretty-print.
			for _, e := range events {
				printAuditEvent(ui, e)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "filter events on/after date (YYYY-MM-DD)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output JSONL (one event per line)")
	return cmd
}

func printAuditEvent(ui *UI, e audit.Event) {
	parts := []string{e.TS, string(e.Kind)}
	if e.Env != "" {
		parts = append(parts, "env="+e.Env)
	}
	if e.Cmd != "" {
		parts = append(parts, "cmd="+e.Cmd)
	}
	if e.KeyCount > 0 {
		parts = append(parts, fmt.Sprintf("keys=%d", e.KeyCount))
	}
	if ui.Verbose && len(e.KeyNames) > 0 {
		parts = append(parts, "names=["+strings.Join(e.KeyNames, ",")+"]")
	}
	if e.Exit != 0 {
		parts = append(parts, fmt.Sprintf("exit=%d", e.Exit))
	}
	if e.Err != "" {
		parts = append(parts, "err="+e.Err)
	}
	ui.Printf(strings.Join(parts, " "))
}
