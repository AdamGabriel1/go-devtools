package cmd

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/confirm"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/execenv"
)

// newDiffCmd implements `envguard diff <a> <b> [--show-values]`.
//
// SECURITY POLICY:
//   - Default: prints ONLY key NAMES that differ. No values.
//   - --show-values: requires interactive confirmation; values are masked
//     (last 4 chars visible). Refused in non-TTY context.
func newDiffCmd() *cobra.Command {
	var showValues bool
	var yes bool
	cmd := &cobra.Command{
		Use:   "diff <a> <b>",
		Short: "Compare two .env or .env.enc files by key names (no values by default)",
		Long: `diff compares two .env files (plaintext or encrypted) and shows
which keys are added, removed, or changed.

  envguard diff .env .env.guardian
  envguard diff .envguard/envs/dev.env.enc .envguard/envs/staging.env.enc

By default, diff shows ONLY key names — never values. This is safe to use
in CI and code review.

Use --show-values to display partially masked values (last 4 chars).
--show-values REQUIRES interactive confirmation (or --yes in a TTY). It is
REFUSED in non-interactive contexts to prevent accidental secret exposure
in CI logs.
`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ui := NewUI(cmd)
			aPath, bPath := args[0], args[1]
			aItems, err := loadEnvFile(aPath)
			if err != nil {
				return err
			}
			bItems, err := loadEnvFile(bPath)
			if err != nil {
				return err
			}
			d := execenv.ComputeDiff(aItems, bItems)
			if len(d.Added)+len(d.Removed)+len(d.Changed) == 0 {
				ui.Printf("(no differences)")
				return nil
			}
			// Confirm --show-values if requested.
			showVals := showValues
			if showVals {
				if !isInteractive() {
					return NewExitMsg(ExitConfirm, "diff --show-values requires an interactive TTY (refused in CI to avoid leaking secrets in logs)")
				}
				if !yes {
					ok, _ := confirm.AskYesNo(os.Stdin, os.Stderr,
						"diff will display masked secret values (last 4 chars). Continue?")
					if !ok {
						return NewExitMsg(ExitConfirm, "aborted")
					}
				}
			}
			printDiffTable(ui, aItems, bItems, d, showVals)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showValues, "show-values", false, "show masked values (last 4 chars); requires confirmation")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation for --show-values (still requires TTY)")
	return cmd
}

// loadEnvFile loads a .env file. If the file is an armored age file, attempts
// to decrypt with the local key. Plaintext files are parsed directly.
func loadEnvFile(path string) ([]dotenv.KeyValue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, NewExit(ExitGeneric, fmt.Errorf("read %s: %w", path, err))
	}
	var plain []byte
	if crypto.IsArmored(data) {
		p := DefaultPaths()
		id, ierr := loadIdentity(p)
		if ierr != nil {
			return nil, ierr
		}
		dec, derr := crypto.Decrypt(data, id)
		if derr != nil {
			return nil, NewExit(ExitCrypto, fmt.Errorf("decrypt %s: %w", path, derr))
		}
		defer crypto.Wipe(dec)
		plain = dec
	} else {
		plain = data
	}
	items, perr := dotenv.Parse(plain)
	if perr != nil {
		return nil, NewExit(ExitValidation, fmt.Errorf("parse %s: %w", path, perr))
	}
	return items, nil
}

// printDiffTable prints the diff in the table format described in the spec.
//
//	KEY            LOCAL   REMOTE
//	DATABASE_URL   ✓       ✗        (presente só no local)
//	API_KEY        ✓       ✓        (ambos, valor difere)
//	STRIPE_SECRET  ✗       ✓        (só no remoto)
//
// With --show-values, also print masked values.
func printDiffTable(ui *UI, a, b []dotenv.KeyValue, d execenv.Diff, showVals bool) {
	amap := map[string]string{}
	for _, kv := range a {
		amap[kv.Key] = kv.Value
	}
	bmap := map[string]string{}
	for _, kv := range b {
		bmap[kv.Key] = kv.Value
	}
	// Build the union of keys to print, in sorted order.
	seen := map[string]struct{}{}
	var keys []string
	add := func(ks []string) {
		for _, k := range ks {
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
		}
	}
	add(d.Added)
	add(d.Removed)
	add(d.Changed)
	sort.Strings(keys)
	check := "✓"
	cross := "✗"
	if ui.NoColor {
		check = "y"
		cross = "-"
	} else {
		check = green(ui.NoColor, check)
		cross = red(ui.NoColor, cross)
	}
	// Header.
	if showVals {
		ui.Printf("%-20s  %-6s  %-6s  %-20s  %-20s  NOTE", "KEY", "LOCAL", "REMOTE", "LOCAL_VAL", "REMOTE_VAL")
	} else {
		ui.Printf("%-20s  %-6s  %-6s  NOTE", "KEY", "LOCAL", "REMOTE")
	}
	for _, k := range keys {
		_, inA := amap[k]
		_, inB := bmap[k]
		var note string
		var lc, rc string
		switch {
		case inA && !inB:
			note = "only in LOCAL"
			lc, rc = check, cross
		case !inA && inB:
			note = "only in REMOTE"
			lc, rc = cross, check
		case inA && inB:
			if amap[k] == bmap[k] {
				note = "same"
				lc, rc = check, check
			} else {
				note = "value differs"
				lc, rc = check, check
			}
		}
		// Skip "same" entries — they are not a diff.
		if note == "same" {
			continue
		}
		if showVals {
			la := execenv.MaskValue(amap[k])
			rb := execenv.MaskValue(bmap[k])
			ui.Printf("%-20s  %-6s  %-6s  %-20s  %-20s  %s",
				trunc(k, 20), lc, rc, padRight(la, 20), padRight(rb, 20), note)
		} else {
			ui.Printf("%-20s  %-6s  %-6s  %s", trunc(k, 20), lc, rc, note)
		}
	}
}

// trunc shortens s to at most n chars, adding "…" if truncated.
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// Unused imports safeguard (errors may not be used in trimmed paths).
var _ = errors.New
var _ = strings.Builder{}
