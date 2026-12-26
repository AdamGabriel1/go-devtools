package remote_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/remote"
)

// skipIfNoGit skips the test if git is not installed. devsync hard-
// depends on git for the git backend anyway, but CI sandboxes may not
// have it.
func skipIfNoGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// newBareRepo creates an empty bare git repo and returns its path.
func newBareRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "--bare", "--quiet", dir)
	require.NoError(t, cmd.Run(), "creating bare repo")
	return dir
}

// configureGitUser sets the global git identity for the test process
// so commits don't fail in environments without a configured user.
func configureGitUser(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME":     "devsync-test",
		"GIT_AUTHOR_EMAIL":    "test@devsync.local",
		"GIT_COMMITTER_NAME":  "devsync-test",
		"GIT_COMMITTER_EMAIL": "test@devsync.local",
	} {
		t.Setenv(k, v)
	}
}

func TestGitInitClonesEmptyRemote(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	store := t.TempDir()

	g := &remote.Git{URL: bare, Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), store))

	// After init, the store directory should be a git repo.
	_, err := os.Stat(filepath.Join(store, ".git"))
	assert.NoError(t, err)
}

func TestGitPushAndPullRoundtrip(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	storeA := t.TempDir()
	storeB := t.TempDir()

	g := &remote.Git{URL: bare, Branch: "main"}

	// Initialize both stores as clones of the same bare repo.
	require.NoError(t, g.InitIfNeeded(context.Background(), storeA))
	require.NoError(t, g.InitIfNeeded(context.Background(), storeB))

	// Write a file in storeA, push.
	require.NoError(t, os.WriteFile(filepath.Join(storeA, "bashrc"), []byte("alias ll='ls -la'\n"), 0o644))
	require.NoError(t, g.Push(context.Background(), storeA, "initial commit"))

	// Pull on storeB; the file should appear.
	changed, err := g.Pull(context.Background(), storeB)
	require.NoError(t, err)
	assert.True(t, changed)
	got, err := os.ReadFile(filepath.Join(storeB, "bashrc"))
	require.NoError(t, err)
	assert.Equal(t, []byte("alias ll='ls -la'\n"), got)
}

func TestGitPushNothingToCommit(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	store := t.TempDir()
	g := &remote.Git{URL: bare, Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), store))

	// First push needs an initial commit (write a seed file).
	require.NoError(t, os.WriteFile(filepath.Join(store, "seed.txt"), []byte("seed"), 0o644))
	require.NoError(t, g.Push(context.Background(), store, "initial"))

	// Second push with no changes returns ErrNothingToCommit.
	err := g.Push(context.Background(), store, "no changes")
	assert.ErrorIs(t, err, remote.ErrNothingToCommit)
}

func TestGitIsAheadDetectsRemoteChanges(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	storeA := t.TempDir()
	storeB := t.TempDir()

	g := &remote.Git{URL: bare, Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), storeA))
	require.NoError(t, g.InitIfNeeded(context.Background(), storeB))

	// Push a file from A.
	require.NoError(t, os.WriteFile(filepath.Join(storeA, "vimrc"), []byte("syntax on\n"), 0o644))
	require.NoError(t, g.Push(context.Background(), storeA, "add vimrc"))

	// B has not pulled yet — remote should be ahead of B.
	ahead, err := g.IsAhead(context.Background(), storeB)
	require.NoError(t, err)
	assert.True(t, ahead)

	// After pulling, B should be in sync.
	_, err = g.Pull(context.Background(), storeB)
	require.NoError(t, err)
	ahead, err = g.IsAhead(context.Background(), storeB)
	require.NoError(t, err)
	assert.False(t, ahead)
}

func TestGitHasLocalChanges(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	store := t.TempDir()
	g := &remote.Git{URL: bare, Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), store))
	// Seed an initial commit so the branch exists.
	require.NoError(t, os.WriteFile(filepath.Join(store, "seed.txt"), []byte("seed"), 0o644))
	require.NoError(t, g.Push(context.Background(), store, "init"))

	// Clean store: no local changes.
	has, err := g.HasLocalChanges(context.Background(), store)
	require.NoError(t, err)
	assert.False(t, has)

	// Add a file: now there are local changes.
	require.NoError(t, os.WriteFile(filepath.Join(store, "new.txt"), []byte("x"), 0o644))
	has, err = g.HasLocalChanges(context.Background(), store)
	require.NoError(t, err)
	assert.True(t, has)
}

func TestGitPullConflict(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	bare := newBareRepo(t)
	storeA := t.TempDir()
	storeB := t.TempDir()

	g := &remote.Git{URL: bare, Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), storeA))
	require.NoError(t, g.InitIfNeeded(context.Background(), storeB))

	// Seed storeA with an initial file so the branch exists, then
	// sync storeB so both repos are at the same commit.
	require.NoError(t, os.WriteFile(filepath.Join(storeA, "seed.txt"), []byte("seed"), 0o644))
	require.NoError(t, g.Push(context.Background(), storeA, "init"))
	_, err := g.Pull(context.Background(), storeB)
	require.NoError(t, err)

	// A modifies + commits + pushes a new version.
	require.NoError(t, os.WriteFile(filepath.Join(storeA, "bashrc"), []byte("from A\n"), 0o644))
	require.NoError(t, g.Push(context.Background(), storeA, "A's version"))

	// B modifies + commits locally WITHOUT pushing. We use raw git
	// because remote.Git.Push always pushes after committing.
	require.NoError(t, os.WriteFile(filepath.Join(storeB, "bashrc"), []byte("from B\n"), 0o644))
	require.NoError(t, exec.Command("git", "-C", storeB, "add", "-A").Run())
	require.NoError(t, exec.Command("git", "-C", storeB, "commit", "--quiet", "-m", "B's version").Run())

	// B's pull should now conflict (B has its own commit not on remote,
	// remote has A's commit not in B).
	_, err = g.Pull(context.Background(), storeB)
	assert.ErrorIs(t, err, remote.ErrConflict)
}

func TestGitInitWithNoURLCreatesLocalRepo(t *testing.T) {
	skipIfNoGit(t)
	configureGitUser(t)
	store := t.TempDir()
	g := &remote.Git{URL: "", Branch: "main"}
	require.NoError(t, g.InitIfNeeded(context.Background(), store))

	// Pushing with no URL should just commit locally (no push attempt
	// actually leaves the local repo).
	require.NoError(t, os.WriteFile(filepath.Join(store, "x.txt"), []byte("x"), 0o644))
	require.NoError(t, g.Push(context.Background(), store, "local commit"))
}

func TestGitTypeReturnsGit(t *testing.T) {
	g := &remote.Git{URL: "", Branch: "main"}
	assert.Equal(t, "git", g.Type())
}
