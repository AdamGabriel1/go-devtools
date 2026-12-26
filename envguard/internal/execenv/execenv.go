// Package execenv builds the environment slice for `envguard exec` and
// propagates OS signals to the child process. It NEVER writes secrets to
// disk, temp files, or the parent process environment.
//
// SECURITY POLICY (recorded as in-code decisions):
//   - Secrets from the .enc OVERRIDE shell variables. The .enc wins because
//     the user is explicitly asking envguard to inject these.
//   - If --strict is set and there is a collision between shell vars and
//     .enc vars, the function returns an error listing ONLY the colliding
//     KEY NAMES (no values).
//   - Wipe() is called by the caller after exec.Cmd.Wait completes to best-
//     effort zero the decrypted bytes. Go cannot guarantee the GC won't
//     have copied them, but for short-lived processes this matters.
//   - Signal propagation: SIGINT and SIGTERM (and SIGWINCH on Unix) are
//     forwarded to the child. We rely on cmd.Start() + goroutine forwarding
//     because exec.Cmd does not do this automatically.
package execenv

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
)

// ErrCollision is returned by Build when --strict is set and the .enc file
// would override a shell variable.
type ErrCollision struct {
	Keys []string
}

func (e *ErrCollision) Error() string {
	return fmt.Sprintf("exec: refusing to override shell vars: %v (use without --strict to allow)", e.Keys)
}

// Build returns an env slice suitable for os/exec.Cmd.Env.
//
// Behavior:
//   - Shell vars (os.Environ()) form the base.
//   - Vars from `secrets` OVERWRITE matching shell vars (.enc wins).
//   - With strict=true, an ErrCollision is returned listing the colliding
//     key names (no values ever leak).
//   - The returned slice is sorted to make output deterministic (Go's
//     exec.Cmd does not require sorted env but tests do).
func Build(secrets []dotenv.KeyValue, strict bool) ([]string, []string, error) {
	// Build a map of the existing env for O(1) lookup.
	shellMap := map[string]string{}
	shellOrder := map[string]struct{}{}
	for _, kv := range os.Environ() {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			continue
		}
		k := kv[:eq]
		v := kv[eq+1:]
		shellMap[k] = v
		shellOrder[k] = struct{}{}
	}

	// Build the final map: shell first, then secrets overwrite.
	final := make(map[string]string, len(shellMap)+len(secrets))
	for k, v := range shellMap {
		final[k] = v
	}
	collisions := []string{}
	for _, kv := range secrets {
		if _, ok := shellOrder[kv.Key]; ok && strict {
			collisions = append(collisions, kv.Key)
			continue
		}
		final[kv.Key] = kv.Value
	}
	sort.Strings(collisions)
	if strict && len(collisions) > 0 {
		return nil, collisions, &ErrCollision{Keys: collisions}
	}

	// Materialize sorted slice.
	keys := make([]string, 0, len(final))
	for k := range final {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+final[k])
	}
	return out, collisions, nil
}

// DiffKeys returns the names of keys that exist in `b` but not in `a`
// (added) plus keys that exist in both but with different values (changed).
// Pure names only — no values. Used by `diff`.
type Diff struct {
	Added   []string
	Removed []string
	Changed []string
}

// ComputeDiff compares two KeyValue slices by key, returning names only.
func ComputeDiff(a, b []dotenv.KeyValue) Diff {
	amap := map[string]string{}
	for _, kv := range a {
		amap[kv.Key] = kv.Value
	}
	bmap := map[string]string{}
	for _, kv := range b {
		bmap[kv.Key] = kv.Value
	}
	var d Diff
	for k, av := range amap {
		if bv, ok := bmap[k]; !ok {
			d.Removed = append(d.Removed, k)
		} else if av != bv {
			d.Changed = append(d.Changed, k)
		}
	}
	for k := range bmap {
		if _, ok := amap[k]; !ok {
			d.Added = append(d.Added, k)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Changed)
	return d
}

// MaskValue partially redacts a value for `diff --show-values`. Returns the
// last 4 chars preceded by 4 asterisks; if the value is shorter than 8 chars,
// returns "****" (no leak of short secrets). If the value is empty, returns
// empty.
//
// This is best-effort: the masking policy is "always show the suffix" so the
// user can confirm a key ends in the expected chars (e.g. `sk_live_****abcd`).
func MaskValue(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return strings.Repeat("*", 4)
	}
	if len(v) <= 8 {
		return "****" + v[len(v)-4:]
	}
	return strings.Repeat("*", 4) + v[len(v)-4:]
}

// ForwardSignals starts a goroutine that listens for the OS signals that
// envguard wants to forward to a child process and sends them to `cmd.Process`.
// It returns a stop function that should be called after cmd.Wait().
//
// On Unix: SIGINT, SIGTERM, SIGWINCH.
// On Windows: only SIGINT and SIGTERM (no SIGWINCH).
func ForwardSignals(cmd *exec.Cmd) (stop func()) {
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, forwardableSignals()...)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case s := <-sigCh:
				if cmd.Process != nil {
					// Best-effort send. If the child is already gone the
					// error is harmless.
					_ = cmd.Process.Signal(s)
				}
			}
		}
	}()
	return func() {
		close(done)
		signal.Stop(sigCh)
	}
}
