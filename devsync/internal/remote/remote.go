// Package remote abstracts the canonical store backend. The devsync
// store/ directory on disk is the local source of truth; a Remote is
// what the store synchronises against.
//
// Only the "git" backend is implemented in this version. The interface
// is shaped so an "s3" backend can be added later without changing the
// cmd layer: every method takes the local store directory and a context,
// and returns the same shapes the git backend does.
package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Remote is the contract a store backend must satisfy. Implementations
// should be safe to call from `--dry-run` mode (no destructive writes).
type Remote interface {
	// InitIfNeeded makes storeDir a working clone of the remote, or
	// initialises an empty repo if the remote is empty. Subsequent
	// calls are no-ops.
	InitIfNeeded(ctx context.Context, storeDir string) error

	// Pull synchronises the local store with the remote: it fetches
	// and fast-forwards (or, if behind and ahead, signals a conflict
	// via ErrConflict). Returns true if any file changed locally.
	Pull(ctx context.Context, storeDir string) (changed bool, err error)

	// Push commits any uncommitted changes in storeDir with msg and
	// pushes to the remote. Returns ErrNothingToCommit if there is
	// nothing to push.
	Push(ctx context.Context, storeDir string, msg string) error

	// IsAhead reports whether the remote has commits the local store
	// does not yet have. Used by `status` to flag "out-of-sync".
	IsAhead(ctx context.Context, storeDir string) (bool, error)

	// HasLocalChanges reports whether the local store has uncommitted
	// modifications (added, modified, or deleted files).
	HasLocalChanges(ctx context.Context, storeDir string) (bool, error)

	// Type returns the backend identifier ("git", "s3", ...).
	Type() string
}

// ErrConflict is returned by Pull when both sides have diverged from
// the common ancestor and a fast-forward is impossible. The caller
// (sync command) is expected to drive 3-way merge resolution.
var ErrConflict = errors.New("remote and local have diverged; manual merge required")

// ErrNothingToCommit is returned by Push when there are no local
// changes to send.
var ErrNothingToCommit = errors.New("nothing to commit")

// Git is the only Remote implementation in this version. It shells out
// to the `git` binary, which is already a hard requirement on every
// developer's machine that uses devsync for dotfile sync.
type Git struct {
	URL    string
	Branch string
	// AuthorName / AuthorEmail are used for commits so they don't
	// depend on the user's global git config (which may be missing
	// on CI machines). If empty, devsync falls back to defaults.
	AuthorName  string
	AuthorEmail string
}

// Type returns "git".
func (g *Git) Type() string { return "git" }

// InitIfNeeded makes storeDir a clone of g.URL if it isn't already a
// git repo. When the remote is empty (a freshly-init'd bare repo), the
// clone is essentially an empty working tree and the function succeeds.
//
// For tests we also support an empty URL: in that case the store is
// initialised as a non-bare repo with no remote (useful for
// `devsync init` without `--remote`).
func (g *Git) InitIfNeeded(ctx context.Context, storeDir string) error {
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		return fmt.Errorf("creating store dir: %w", err)
	}
	if _, err := os.Stat(filepath.Join(storeDir, ".git")); err == nil {
		// Already a git repo. Make sure the remote URL is up to date
		// in case the user changed config.yaml between runs.
		if g.URL != "" {
			if err := g.git(ctx, storeDir, "remote", "set-url", "origin", g.URL); err != nil {
				return err
			}
		}
		return g.ensureBranch(ctx, storeDir)
	}

	// Not yet a git repo: either clone or init.
	if g.URL != "" {
		// Try to clone. If the remote is empty, `git clone` fails; we
		// fall back to `git init` + remote add.
		if err := g.runGit(ctx, "", "clone", "--quiet", "--branch", g.Branch, g.URL, storeDir); err != nil {
			// Clone failed — try the init path as a fallback so a
			// brand-new empty remote still works.
			if err := os.MkdirAll(storeDir, 0o755); err != nil {
				return fmt.Errorf("creating store dir: %w", err)
			}
			if err := g.git(ctx, storeDir, "init", "--quiet", "--initial-branch="+g.Branch); err != nil {
				return err
			}
			if err := g.git(ctx, storeDir, "remote", "add", "origin", g.URL); err != nil {
				return err
			}
		}
		return g.ensureConfig(ctx, storeDir)
	}

	// No remote URL: just init a local repo.
	if err := g.git(ctx, storeDir, "init", "--quiet", "--initial-branch="+g.Branch); err != nil {
		return err
	}
	return g.ensureConfig(ctx, storeDir)
}

// ensureBranch checks out the configured branch if it exists, or
// creates it from HEAD otherwise.
func (g *Git) ensureBranch(ctx context.Context, storeDir string) error {
	// `git rev-parse --verify` is a cheap existence check.
	if err := g.git(ctx, storeDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+g.Branch); err != nil {
		// Branch doesn't exist; create it from HEAD (which may be
		// the default branch on a fresh clone).
		return g.git(ctx, storeDir, "checkout", "-q", "-B", g.Branch)
	}
	return g.git(ctx, storeDir, "checkout", "-q", g.Branch)
}

// ensureConfig sets local user.name / user.email so commits don't fail
// on machines without a global git identity.
func (g *Git) ensureConfig(ctx context.Context, storeDir string) error {
	name := g.AuthorName
	if name == "" {
		name = "devsync"
	}
	email := g.AuthorEmail
	if email == "" {
		email = "devsync@localhost"
	}
	if err := g.git(ctx, storeDir, "config", "user.name", name); err != nil {
		return err
	}
	return g.git(ctx, storeDir, "config", "user.email", email)
}

// Pull fetches origin/<branch> and merges it into the local branch.
// A fast-forward is preferred; when the local branch has its own
// commits AND the remote has new commits, ErrConflict is returned so
// the sync command can drive 3-way resolution.
func (g *Git) Pull(ctx context.Context, storeDir string) (bool, error) {
	if g.URL == "" {
		return false, nil
	}
	// Fetch the remote's <branch> into FETCH_HEAD. We use FETCH_HEAD
	// (which git always populates) rather than `origin/<branch>` (which
	// may be stale on repos that were init'd rather than cloned,
	// because their remote.origin.fetch refspec was never configured).
	// The explicit refspec `+refs/heads/<branch>` ensures we get the
	// remote's branch tip even if the remote is configured oddly.
	if err := g.git(ctx, storeDir, "fetch", "--quiet", "origin",
		"refs/heads/"+g.Branch); err != nil {
		// If the remote branch doesn't exist yet (first push pending),
		// fetch returns an error but there's nothing to pull.
		return false, nil
	}

	// Compare local vs remote. If local has no commits yet (a fresh
	// repo that hasn't pushed anything), `git rev-parse HEAD` fails; in
	// that case, just reset the local branch to FETCH_HEAD so the
	// store has the remote's content.
	local, err := g.revParse(ctx, storeDir, "HEAD")
	if err != nil {
		if err := g.git(ctx, storeDir, "reset", "--hard", "--quiet", "FETCH_HEAD"); err != nil {
			return false, fmt.Errorf("resetting to FETCH_HEAD: %w", err)
		}
		// Also update the local branch ref to point at FETCH_HEAD so
		// subsequent rev-parse origin/<branch> works.
		_ = g.git(ctx, storeDir, "branch", "-f", g.Branch, "FETCH_HEAD")
		return true, nil
	}
	remote, err := g.revParse(ctx, storeDir, "FETCH_HEAD")
	if err != nil {
		// FETCH_HEAD missing — fetch must have failed silently.
		return false, nil
	}
	if local == remote {
		return false, nil
	}

	// Check if local has commits not in remote (diverged).
	base, err := g.mergeBase(ctx, storeDir, "HEAD", "FETCH_HEAD")
	if err != nil {
		return false, err
	}
	if base != local && base != remote {
		// Both sides have moved on from the common ancestor.
		return false, ErrConflict
	}

	// If local is ahead of remote (base == remote), there's nothing to
	// pull — our local branch is the leading edge.
	if base == remote {
		return false, nil
	}

	// Fast-forward (or merge with --ff-only so we don't create merge
	// commits without the user knowing).
	if err := g.git(ctx, storeDir, "merge", "--ff-only", "--quiet", "FETCH_HEAD"); err != nil {
		return false, fmt.Errorf("merging FETCH_HEAD: %w", err)
	}
	return true, nil
}

// Push commits any uncommitted changes in storeDir with msg and pushes
// to the remote. ErrNothingToCommit is returned when there is nothing
// staged AND the local branch is already in sync with the remote (no
// unpushed commits to send).
func (g *Git) Push(ctx context.Context, storeDir, msg string) error {
	// Stage everything (including removals).
	if err := g.git(ctx, storeDir, "add", "-A"); err != nil {
		return err
	}
	// `git diff --cached --quiet` exits 0 when there is nothing staged.
	hasStaged := false
	if err := g.git(ctx, storeDir, "diff", "--cached", "--quiet"); err != nil {
		hasStaged = true
	}
	if hasStaged {
		if err := g.git(ctx, storeDir, "commit", "--quiet", "-m", msg); err != nil {
			return fmt.Errorf("committing: %w", err)
		}
	}
	if g.URL == "" {
		return nil
	}
	// Check whether the local branch has any commits at all. If not
	// (e.g. a brand-new repo where push was called with no staged
	// changes), there's nothing to push.
	local, err := g.revParse(ctx, storeDir, "HEAD")
	if err != nil {
		return ErrNothingToCommit
	}
	// If we have local commits but they're already on origin (local ==
	// FETCH_HEAD from the last fetch, or local == origin/<branch> if the
	// tracking ref exists), there's nothing to push either. This avoids
	// relying on parsing `git push`'s stdout which --quiet suppresses.
	remote, err := g.revParse(ctx, storeDir, "origin/"+g.Branch)
	if err != nil {
		// origin/<branch> tracking ref may not exist (init'd repo
		// rather than cloned). Try FETCH_HEAD as a fallback: if even
		// FETCH_HEAD doesn't exist, no fetch has ever happened and we
		// fall through to push.
		remote, err = g.revParse(ctx, storeDir, "FETCH_HEAD")
	}
	if err == nil && local == remote {
		return ErrNothingToCommit
	}
	// Push any unpushed local commits to the remote.
	if err := g.git(ctx, storeDir, "push", "--quiet", "-u", "origin", g.Branch); err != nil {
		return fmt.Errorf("pushing to origin: %w", err)
	}
	return nil
}

// IsAhead reports whether origin has commits we don't.
func (g *Git) IsAhead(ctx context.Context, storeDir string) (bool, error) {
	if g.URL == "" {
		return false, nil
	}
	// Fetch without merging so we can compare.
	if err := g.git(ctx, storeDir, "fetch", "--quiet", "origin",
		"refs/heads/"+g.Branch); err != nil {
		// Remote branch may not exist yet — not ahead.
		return false, nil
	}
	local, err := g.revParse(ctx, storeDir, "HEAD")
	if err != nil {
		// No local commits yet. If the remote has the branch, it's
		// trivially "ahead" of us. Otherwise we're both empty.
		remote, err2 := g.revParse(ctx, storeDir, "FETCH_HEAD")
		if err2 != nil {
			return false, nil
		}
		_ = remote
		return true, nil
	}
	remote, err := g.revParse(ctx, storeDir, "FETCH_HEAD")
	if err != nil {
		// FETCH_HEAD missing — remote branch probably doesn't exist.
		return false, nil
	}
	if local == remote {
		return false, nil
	}
	base, err := g.mergeBase(ctx, storeDir, "HEAD", "FETCH_HEAD")
	if err != nil {
		return false, err
	}
	// Remote is ahead iff base == local (local has not moved on).
	return base == local, nil
}

// HasLocalChanges returns whether `git status --porcelain` produces
// any output.
func (g *Git) HasLocalChanges(ctx context.Context, storeDir string) (bool, error) {
	out, err := g.gitOut(ctx, storeDir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// Raw runs an arbitrary git command in storeDir. Used by callers (like
// the app layer's commitIfDirty) that need git operations the higher-
// level methods don't expose directly.
func (g *Git) Raw(ctx context.Context, storeDir string, args ...string) error {
	return g.runGit(ctx, storeDir, args...)
}

// git runs a git command in dir, discarding output.
func (g *Git) git(ctx context.Context, dir string, args ...string) error {
	return g.runGit(ctx, dir, args...)
}

// gitOut runs a git command in dir and returns its stdout.
func (g *Git) gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("git %s: %w (stderr: %s)", strings.Join(args, " "), err, string(ee.Stderr))
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// runGit is the lower-level helper that both git and gitOut call.
func (g *Git) runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w (output: %s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (g *Git) revParse(ctx context.Context, dir, ref string) (string, error) {
	out, err := g.gitOut(ctx, dir, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (g *Git) mergeBase(ctx context.Context, dir, a, b string) (string, error) {
	out, err := g.gitOut(ctx, dir, "merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}
