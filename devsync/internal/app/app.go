// Package app wires together config, profile, store, state, remote,
// crypto and ui into the high-level operations the CLI commands need.
//
// The App struct is the only thing commands have to construct: they
// build it once from a *config.Manager and a *ui.UI, then call methods
// like Status, Pull, Push, Sync, Restore on it. All file-level logic
// lives here so commands stay thin and the orchestration is testable
// without going through Cobra.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/config"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/diff"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/remote"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/state"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/store"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/ui"
)

// App is the application context shared by all commands.
type App struct {
	Cfg *config.Manager
	UI  *ui.UI
	// HomeDir is the user's home directory, used to expand ~ in
	// manifest Targets. Defaults to os.UserHomeDir(); tests typically
	// override via NewWithHome so multiple machines can coexist in a
	// single test process.
	HomeDir string
}

// New returns an App backed by the given config manager and UI. The
// home directory defaults to os.UserHomeDir(), or to $DEVSYNC_HOME if
// set (mirroring config.Default()'s behaviour so tests can redirect
// the entire devsync tree via a single env var).
func New(cfg *config.Manager, u *ui.UI) *App {
	home := os.Getenv("DEVSYNC_HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return &App{Cfg: cfg, UI: u, HomeDir: home}
}

// NewWithHome returns an App with an explicit home directory. Useful
// for tests that need to simulate multiple machines in one process.
func NewWithHome(cfg *config.Manager, u *ui.UI, home string) *App {
	return &App{Cfg: cfg, UI: u, HomeDir: home}
}

// LoadActiveProfile returns the manifest for the active profile name in
// config.yaml. Returns an error if no profile is active or the manifest
// is missing.
func (a *App) LoadActiveProfile() (*profile.Manifest, error) {
	cfg, err := a.Cfg.Load()
	if err != nil {
		return nil, err
	}
	if cfg.ActiveProfile == "" {
		return nil, errors.New("no active profile — run `devsync profile use <name>` first")
	}
	m, err := profile.Load(a.Cfg.ProfilesDir(), cfg.ActiveProfile)
	if err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("invalid manifest %s: %w", cfg.ActiveProfile, err)
	}
	return m, nil
}

// RemoteFromConfig returns the configured remote backend.
func (a *App) RemoteFromConfig(cfg *config.Config) remote.Remote {
	return &remote.Git{
		URL:    cfg.Remote.URL,
		Branch: cfg.Remote.Branch,
	}
}

// Store returns the local store handle.
func (a *App) Store() *store.Store { return store.New(a.Cfg.StoreDir()) }

// State loads state.json.
func (a *App) State() (*state.State, error) { return state.Load(a.Cfg.StateFile()) }

// DecryptFn returns a function that decrypts armored ciphertext using
// the machine's local age identity. If the identity file is missing or
// unreadable, a nil DecryptFn is returned — callers that don't need to
// touch sensitive files won't notice.
func (a *App) DecryptFn(cfg *config.Config) crypto.DecryptFn {
	id, err := crypto.LoadIdentity(cfg.Age.IdentityFile)
	if err != nil {
		return nil
	}
	return func(ciphertext []byte) ([]byte, error) {
		return crypto.Decrypt(ciphertext, id)
	}
}

// RecipientFromConfig returns the age Recipient configured in
// config.yaml, or an error if it is missing.
func (a *App) RecipientFromConfig(cfg *config.Config) (crypto.Recipient, error) {
	if strings.TrimSpace(cfg.Age.Recipient) == "" {
		return nil, errors.New("age.recipient is empty — run `devsync init` to generate a key")
	}
	return crypto.LoadRecipient(cfg.Age.Recipient)
}

// ExpandTarget expands ~ in a manifest Target using the App's HomeDir
// (which defaults to os.UserHomeDir() in production and is overridden
// per-machine in tests).
func (a *App) ExpandTarget(target string) (string, error) {
	home := a.HomeDir
	if home == "" {
		// Fall back to the env var so legacy code paths still work.
		home, _ = os.UserHomeDir()
	}
	return profile.ExpandTarget(target, home), nil
}

// FileStatus describes a single file's drift.
type FileStatus struct {
	Source    string
	Target    string
	Sensitive bool
	State     string // up-to-date | modified | out-of-sync | missing
}

// Status enumerates the active profile's files and computes their
// drift state by comparing three hashes:
//
//   - local:   sha256 of the file on the local machine at Target.
//   - last:    sha256 of Target as last recorded in state.json.
//   - store:   sha256 of the file in the store (plaintext hash for
//     sensitive files — we decrypt before hashing so the
//     comparison is meaningful).
//
// The function never returns an error for a single missing file: that
// is reported as State="missing". Real I/O errors are returned.
func (a *App) Status(ctx context.Context, m *profile.Manifest, cfg *config.Config, st *state.State) ([]FileStatus, error) {
	out := make([]FileStatus, 0, len(m.Files))
	dec := a.DecryptFn(cfg)
	for _, f := range m.Files {
		target, err := a.ExpandTarget(f.Target)
		if err != nil {
			return nil, err
		}
		fs := FileStatus{Source: f.Source, Target: target, Sensitive: f.Sensitive}

		// Local hash (empty string when file is missing).
		localHash, err := state.HashFile(target)
		if err != nil {
			return nil, fmt.Errorf("hashing %s: %w", target, err)
		}
		if localHash == "" {
			fs.State = "missing"
			out = append(out, fs)
			continue
		}

		last, hasLast := st.Get(f.Source)
		if !hasLast {
			// Not in state.json yet: file exists locally but we have
			// no record of restoring it. Treat as out-of-sync until
			// the user does a push/restore to register it.
			fs.State = "out-of-sync"
			out = append(out, fs)
			continue
		}

		if localHash != last.Hash {
			fs.State = "modified"
			out = append(out, fs)
			continue
		}

		// Local matches state. Now compare state's hash vs store's.
		storeHash, err := a.storeHash(f, dec)
		if err != nil {
			if os.IsNotExist(err) {
				fs.State = "out-of-sync" // store has no copy
			} else {
				return nil, fmt.Errorf("hashing store %s: %w", f.Source, err)
			}
			out = append(out, fs)
			continue
		}
		if storeHash != last.Hash {
			fs.State = "out-of-sync"
		} else {
			fs.State = "up-to-date"
		}
		out = append(out, fs)
	}
	return out, nil
}

// storeHash returns the sha256 hex of the plaintext contents of the
// store entry for f. For sensitive files this requires decryption.
func (a *App) storeHash(f profile.File, dec crypto.DecryptFn) (string, error) {
	s := a.Store()
	raw, err := s.Read(f.Source, f.Sensitive)
	if err != nil {
		return "", err
	}
	if !f.Sensitive {
		return state.HashBytes(raw), nil
	}
	if dec == nil {
		return "", errors.New("cannot hash sensitive store entry without a decryptor")
	}
	pt, err := dec(raw)
	if err != nil {
		return "", err
	}
	return state.HashBytes(pt), nil
}

// Pull fetches the remote into the store. It does NOT touch the local
// target files — use Restore afterwards to materialise them.
func (a *App) Pull(ctx context.Context, cfg *config.Config, file string) error {
	r := a.RemoteFromConfig(cfg)
	if err := r.InitIfNeeded(ctx, a.Cfg.StoreDir()); err != nil {
		return err
	}
	if changed, err := r.Pull(ctx, a.Cfg.StoreDir()); err != nil {
		if errors.Is(err, remote.ErrConflict) {
			return fmt.Errorf("pull: %w (run `devsync sync` to resolve)", err)
		}
		return err
	} else if changed {
		a.UI.OK("pulled updates from %s", r.Type())
	} else {
		a.UI.Info("already up to date with remote")
	}
	// If --file was given, verify the file is now present in store.
	if file != "" {
		m, err := a.LoadActiveProfile()
		if err != nil {
			return err
		}
		f, ok := m.FindBySource(file)
		if !ok {
			return fmt.Errorf("file %q not in active profile", file)
		}
		if !a.Store().Exists(f.Source, f.Sensitive) {
			return fmt.Errorf("file %q not found in store after pull", file)
		}
	}
	return nil
}

// Push commits and pushes the store to the remote. Sensitive files are
// already encrypted in the store (they get encrypted at import time),
// so push is a straight commit + push.
func (a *App) Push(ctx context.Context, cfg *config.Config, msg string) error {
	if msg == "" {
		msg = fmt.Sprintf("devsync push from %s at %s", cfg.MachineID, time.Now().UTC().Format(time.RFC3339))
	}
	r := a.RemoteFromConfig(cfg)
	if err := r.InitIfNeeded(ctx, a.Cfg.StoreDir()); err != nil {
		return err
	}
	if err := r.Push(ctx, a.Cfg.StoreDir(), msg); err != nil {
		if errors.Is(err, remote.ErrNothingToCommit) {
			a.UI.Info("nothing to push — store is clean")
			return nil
		}
		return err
	}
	a.UI.OK("pushed to %s", r.Type())
	return nil
}

// Diff returns the unified diff between the local target file and the
// store version. The store version is decrypted for sensitive files.
func (a *App) Diff(ctx context.Context, cfg *config.Config, m *profile.Manifest, target string) (string, error) {
	// Expand all manifest targets before comparing, since the user may
	// pass either the literal "~/.bashrc" form from the manifest or the
	// fully-expanded absolute path of an existing file.
	expandedTarget, err := a.ExpandTarget(target)
	if err != nil {
		return "", err
	}
	var f profile.File
	found := false
	for _, mf := range m.Files {
		et, err := a.ExpandTarget(mf.Target)
		if err != nil {
			continue
		}
		if et == expandedTarget || mf.Target == target || mf.Source == target {
			f = mf
			found = true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("file %q not in active profile", target)
	}

	local, err := os.ReadFile(expandedTarget)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	dec := a.DecryptFn(cfg)
	storeBytes, err := a.Store().ReadPlaintext(f.Source, f.Sensitive, dec)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("store entry %q missing — run `devsync pull` first", f.Source)
		}
		return "", err
	}
	d := diff.Render(local, storeBytes, diff.Options{
		ContextLines: 3,
		Color:        a.UI.Color,
		FromLabel:    expandedTarget,
		ToLabel:      filepath.Join("store", f.Source),
	})
	if d == "" {
		return "", nil
	}
	return d, nil
}

// Restore materialises files from the store onto their targets. The
// exact semantics are described in the spec:
//
//  1. Hash the local file. If it equals the store hash, no-op + warn.
//  2. Otherwise, show the diff and ask for confirmation (unless --yes).
//  3. Back up the local file to backups/<timestamp>/<source>.
//  4. Write the new file from the store (chmod 0600 for sensitive).
//  5. Run hooks.post_restore if defined.
//  6. Update state.json with the new hash.
func (a *App) Restore(ctx context.Context, cfg *config.Config, m *profile.Manifest, all bool, source string, yes bool) error {
	if !all && source == "" {
		return errors.New("restore requires either <file> or --all")
	}
	if all && source != "" {
		return errors.New("restore: --all and <file> are mutually exclusive")
	}
	var files []profile.File
	if all {
		files = m.Files
	} else {
		f, ok := m.FindBySource(source)
		if !ok {
			// Allow target path too.
			if f2, ok2 := m.FindByTarget(source); ok2 {
				f = f2
			} else {
				return fmt.Errorf("file %q not in active profile", source)
			}
		}
		files = []profile.File{f}
	}

	dec := a.DecryptFn(cfg)
	st, err := a.State()
	if err != nil {
		return err
	}

	for _, f := range files {
		if err := a.restoreOne(ctx, cfg, m, st, f, dec, yes); err != nil {
			return err
		}
	}

	if err := st.Save(); err != nil {
		return fmt.Errorf("saving state.json: %w", err)
	}

	// Run post_restore hook if defined and we restored at least one file.
	if m.Hooks.PostRestore != "" {
		hookPath := m.Hooks.PostRestore
		if !filepath.IsAbs(hookPath) {
			// Resolve relative to the profiles dir so users can ship
			// hook scripts alongside their manifests.
			hookPath = filepath.Join(a.Cfg.ProfilesDir(), hookPath)
		}
		if err := a.RunHook(ctx, "post_restore", hookPath); err != nil {
			a.UI.Warn("post_restore hook failed: %v", err)
		}
	}
	return nil
}

func (a *App) restoreOne(ctx context.Context, cfg *config.Config, m *profile.Manifest, st *state.State, f profile.File, dec crypto.DecryptFn, yes bool) error {
	target, err := a.ExpandTarget(f.Target)
	if err != nil {
		return err
	}
	storeHash, err := a.storeHash(f, dec)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("store entry %q missing — run `devsync pull` first", f.Source)
		}
		return err
	}
	localHash, _ := state.HashFile(target)
	if localHash == storeHash {
		a.UI.Info("%s already up to date with store", f.Source)
		return nil
	}

	// Show diff and confirm.
	if !yes {
		d, _ := a.Diff(ctx, cfg, m, target)
		if d != "" {
			fmt.Fprintln(a.UI.Out, d)
		}
		ok, err := a.UI.Confirm(fmt.Sprintf("Restore %s -> %s? [y/N]", f.Source, target))
		if err != nil {
			return err
		}
		if !ok {
			a.UI.Info("skipped %s", f.Source)
			return nil
		}
	}

	// Backup local (even if missing — we still record an empty marker
	// so the user can roll back to "this file didn't exist").
	if err := a.backupLocal(f.Source, target); err != nil {
		return fmt.Errorf("backing up %s: %w", target, err)
	}

	if a.UI.DryRun {
		a.UI.DryRunf("would restore %s -> %s", f.Source, target)
		return nil
	}

	perm := os.FileMode(0o644)
	if f.Sensitive {
		perm = 0o600
	}
	if err := a.Store().ExportToTarget(f.Source, target, f.Sensitive, dec, perm); err != nil {
		return err
	}
	a.UI.OK("restored %s -> %s", f.Source, target)

	// Update state.json with the new local hash (which now equals
	// storeHash) and the store hash for future drift detection.
	st.Set(state.FileState{
		Hash:      storeHash,
		Target:    target,
		Source:    f.Source,
		Sensitive: f.Sensitive,
		MachineID: cfg.MachineID,
	})
	return nil
}

// backupLocal copies the file at target (if it exists) into
// backups/<timestamp>/<source>. Missing files are not an error.
func (a *App) backupLocal(source, target string) error {
	ts := time.Now().UTC().Format("20060102-150405")
	dir := filepath.Join(a.Cfg.BackupsDir(), ts)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, source)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

// RunHook executes a hook script. The hook is invoked with the user's
// environment plus DEVSYNC_ACTIVE_PROFILE / DEVSYNC_MACHINE_ID so the
// script can branch on context.
func (a *App) RunHook(ctx context.Context, name, path string) error {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("hook %s not found at %s", name, path)
		}
		return err
	}
	a.UI.Verbosef("running hook %s (%s)", name, path)
	cmd := exec.CommandContext(ctx, "sh", "-c", path)
	cmd.Stdout = a.UI.Out
	cmd.Stderr = a.UI.Err
	cmd.Env = os.Environ()
	cfg, _ := a.Cfg.Load()
	if cfg != nil {
		cmd.Env = append(cmd.Env,
			"DEVSYNC_ACTIVE_PROFILE="+cfg.ActiveProfile,
			"DEVSYNC_MACHINE_ID="+cfg.MachineID,
		)
	}
	return cmd.Run()
}

// ImportLocal imports the local target file at f.Target into the store
// (encrypting if sensitive). Used by `push` to capture local edits
// before committing.
func (a *App) ImportLocal(ctx context.Context, cfg *config.Config, m *profile.Manifest) error {
	recipient, err := a.RecipientFromConfig(cfg)
	if err != nil {
		return err
	}
	for _, f := range m.Files {
		target, err := a.ExpandTarget(f.Target)
		if err != nil {
			return err
		}
		if _, err := os.Stat(target); err != nil {
			if os.IsNotExist(err) {
				a.UI.Verbosef("skipping %s: target missing", f.Source)
				continue
			}
			return err
		}
		if a.UI.DryRun {
			a.UI.DryRunf("would import %s -> store/%s", target, f.Source)
			continue
		}
		if err := a.Store().ImportFromTarget(f.Source, target, f.Sensitive, recipient); err != nil {
			return err
		}
		a.UI.Verbosef("imported %s", f.Source)
	}
	// Update state.json so future `status` doesn't flag freshly-pushed
	// files as out-of-sync.
	st, err := a.State()
	if err != nil {
		return err
	}
	dec := a.DecryptFn(cfg)
	for _, f := range m.Files {
		target, _ := a.ExpandTarget(f.Target)
		if _, err := os.Stat(target); err != nil {
			continue
		}
		localHash, _ := state.HashFile(target)
		storeHash, err := a.storeHash(f, dec)
		if err != nil {
			continue
		}
		st.Set(state.FileState{
			Hash:      localHash,
			Target:    target,
			Source:    f.Source,
			Sensitive: f.Sensitive,
			MachineID: cfg.MachineID,
		})
		// If localHash != storeHash we still recorded local — the user
		// will see "modified" on next status, which is correct: their
		// working copy differs from what they just pushed.
		_ = storeHash
	}
	return st.Save()
}

// Sync does pull + diff + 3-way conflict resolution + push.
func (a *App) Sync(ctx context.Context, cfg *config.Config, m *profile.Manifest, yes bool) error {
	r := a.RemoteFromConfig(cfg)
	if err := r.InitIfNeeded(ctx, a.Cfg.StoreDir()); err != nil {
		return err
	}
	// Import local changes into the store first (so they appear in the
	// commit we'll push).
	if err := a.ImportLocal(ctx, cfg, m); err != nil {
		return err
	}

	// Commit the imported changes BEFORE pulling, so the working tree
	// is clean and `git merge --ff-only` doesn't refuse to run. We use
	// a private commit method so we don't double-push.
	if err := a.commitIfDirty(ctx, cfg, "devsync: stage local changes for sync"); err != nil {
		// If commit fails for a reason other than "nothing to commit",
		// propagate.
		if !errors.Is(err, remote.ErrNothingToCommit) {
			return err
		}
	}

	// Attempt to pull. If it conflicts, walk the user through resolution.
	pullChanged, pullErr := r.Pull(ctx, a.Cfg.StoreDir())
	_ = pullChanged
	if pullErr != nil {
		if !errors.Is(pullErr, remote.ErrConflict) {
			return pullErr
		}
		a.UI.Warn("remote and local have diverged")
		if err := a.resolveConflict(ctx, cfg, m, yes); err != nil {
			return err
		}
	} else {
		// No conflict: push the commit we made above. If there was
		// nothing to commit, Push returns ErrNothingToCommit which we
		// treat as success.
		if err := r.Push(ctx, a.Cfg.StoreDir(),
			fmt.Sprintf("devsync sync from %s at %s", cfg.MachineID, time.Now().UTC().Format(time.RFC3339))); err != nil {
			if errors.Is(err, remote.ErrNothingToCommit) {
				a.UI.Info("nothing to sync — store is clean")
				return nil
			}
			return err
		}
	}
	a.UI.OK("synced with %s", r.Type())
	st, _ := a.State()
	if st != nil {
		st.MarkSync(time.Now())
		_ = st.Save()
	}
	return nil
}

// commitIfDirty stages all changes in the store and commits them with
// msg. If there's nothing staged, it returns ErrNothingToCommit.
func (a *App) commitIfDirty(ctx context.Context, cfg *config.Config, msg string) error {
	storeDir := a.Cfg.StoreDir()
	g := &remote.Git{URL: cfg.Remote.URL, Branch: cfg.Remote.Branch}
	// Stage everything.
	if err := g.Raw(ctx, storeDir, "add", "-A"); err != nil {
		return err
	}
	// `git diff --cached --quiet` exits 0 when there is nothing staged.
	if err := g.Raw(ctx, storeDir, "diff", "--cached", "--quiet"); err == nil {
		return remote.ErrNothingToCommit
	}
	return g.Raw(ctx, storeDir, "commit", "--quiet", "-m", msg)
}

// resolveConflict is a simple per-file 3-way resolution. For each file
// in the profile, ask the user whether to keep local, take remote, or
// abort (manual merge).
func (a *App) resolveConflict(ctx context.Context, cfg *config.Config, m *profile.Manifest, yes bool) error {
	dec := a.DecryptFn(cfg)
	for _, f := range m.Files {
		// We have three versions: local target, store (= our committed
		// version), remote (= what we just fetched into store after a
		// conflict). Since the conflict means we couldn't fast-forward,
		// `git merge` will have left the repo with the remote ref
		// unchanged but our working tree ahead. The simplest UX is: do
		// you want to keep your local version or take the remote?
		localTarget, _ := a.ExpandTarget(f.Target)
		fmt.Fprintf(a.UI.Out, "conflict on %s\n", f.Source)
		fmt.Fprintf(a.UI.Out, "  local:  %s\n", localTarget)
		fmt.Fprintf(a.UI.Out, "  store:  %s (your last pushed)\n", f.Source)
		fmt.Fprintf(a.UI.Out, "  remote: origin/%s:%s\n", cfg.Remote.Branch, f.Source)
		var choice string
		if yes {
			choice = "local"
		} else {
			fmt.Fprintf(a.UI.Out, "keep [local|remote|abort]: ")
			if _, err := fmt.Fscanln(os.Stdin, &choice); err != nil {
				return fmt.Errorf("reading conflict choice: %w", err)
			}
			choice = strings.ToLower(strings.TrimSpace(choice))
		}
		switch choice {
		case "local", "l":
			// Drop our local commit (which conflicts with the remote) by
			// resetting to the remote's HEAD, then re-import the local
			// target file. The new commit will be force-pushed so it
			// overrides the remote's history.
			cmd := exec.CommandContext(ctx, "git", "-C", a.Cfg.StoreDir(), "reset", "--hard", "origin/"+cfg.Remote.Branch)
			cmd.Stdout = a.UI.Out
			cmd.Stderr = a.UI.Err
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("git reset --hard origin/%s: %w", cfg.Remote.Branch, err)
			}
			// Re-import local into store.
			recipient, err := a.RecipientFromConfig(cfg)
			if err != nil {
				return err
			}
			if err := a.Store().ImportFromTarget(f.Source, localTarget, f.Sensitive, recipient); err != nil {
				return err
			}
			// Commit the re-imported content before force-pushing.
			if err := a.commitIfDirty(ctx, cfg, fmt.Sprintf("devsync: resolve conflict (keep local) for %s", f.Source)); err != nil {
				if !errors.Is(err, remote.ErrNothingToCommit) {
					return err
				}
			}
			a.UI.OK("kept local version of %s", f.Source)
		case "remote", "r":
			// Take the remote's version. Reset our local branch to match
			// origin/<branch> and force-push that (so our conflicting
			// local commit is dropped from history).
			cmd := exec.CommandContext(ctx, "git", "-C", a.Cfg.StoreDir(), "reset", "--hard", "origin/"+cfg.Remote.Branch)
			cmd.Stdout = a.UI.Out
			cmd.Stderr = a.UI.Err
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("git reset --hard origin/%s: %w", cfg.Remote.Branch, err)
			}
			a.UI.OK("took remote version of %s", f.Source)
			// Refresh local target too so it matches. Best-effort —
			// decryption failures are surfaced as a warning so the
			// user can intervene manually, but don't fail the sync.
			if dErr := a.Store().ExportToTarget(f.Source, localTarget, f.Sensitive, dec, 0); dErr != nil {
				a.UI.Warn("could not refresh %s from remote: %v", localTarget, dErr)
			}
			// No need to push — local HEAD now equals origin/<branch>.
			return nil
		default:
			return fmt.Errorf("conflict on %s not resolved — resolve manually in %s and rerun `devsync sync`",
				f.Source, a.Cfg.StoreDir())
		}
	}
	// Force-push so the user's choice (local) overrides the remote.
	// Use --force-with-lease for safety: it only forces if no one else
	// has pushed since our fetch.
	cmd := exec.CommandContext(ctx, "git", "-C", a.Cfg.StoreDir(), "push", "--force-with-lease", "--quiet", "origin", cfg.Remote.Branch)
	cmd.Stdout = a.UI.Out
	cmd.Stderr = a.UI.Err
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git push --force-with-lease origin %s: %w", cfg.Remote.Branch, err)
	}
	a.UI.OK("pushed local resolution to %s", cfg.Remote.Branch)
	return nil
}
