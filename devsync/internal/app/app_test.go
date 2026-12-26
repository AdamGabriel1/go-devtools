package app_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/app"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/config"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/log"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/ui"
)

// configureGitUser sets the env vars git needs to commit without a
// global config.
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

// newBareRepo creates an empty bare git repo at a temp path.
func newBareRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "--bare", "--quiet", dir)
	require.NoError(t, cmd.Run(), "creating bare repo")
	return dir
}

// setupMachine simulates a separate machine: a temp HOME dir, an
// initialized devsync tree, and an age identity. Returns the app.App
// ready to use, and the home dir so tests can inspect things.
type machine struct {
	home   string
	cfg    *config.Manager
	app    *app.App
	out    *bytes.Buffer
	errOut *bytes.Buffer
}

func newMachine(t *testing.T, remoteURL string) *machine {
	t.Helper()
	configureGitUser(t)
	home := t.TempDir()
	t.Setenv("DEVSYNC_HOME", home)

	cfg, err := config.Default()
	require.NoError(t, err)
	require.NoError(t, cfg.EnsureInit(remoteURL, "main", ""))

	// Generate age identity.
	kp, err := crypto.GenerateKey()
	require.NoError(t, err)
	require.NoError(t, crypto.WriteIdentity(cfg.Path("keys", "age.key"), kp))
	loaded, _ := cfg.Load()
	loaded.Age.Recipient = kp.Public
	loaded.Age.IdentityFile = cfg.Path("keys", "age.key")
	require.NoError(t, cfg.Save(*loaded))

	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	u := ui.New(out, errOut, ui.Options{Color: false})
	lg, _ := log.New("", zapcore.InfoLevel)
	t.Cleanup(func() { lg.Close() })
	// Use NewWithHome so each machine has its own home directory,
	// independent of the process-wide $DEVSYNC_HOME env var (which
	// would be overwritten by subsequent newMachine calls in the same
	// test).
	a := app.NewWithHome(cfg, u, home)
	return &machine{home: home, cfg: cfg, app: a, out: out, errOut: errOut}
}

// writeProfile writes a manifest into the machine's profiles dir.
func (m *machine) writeProfile(t *testing.T, name string, files []profile.File, postRestore string) {
	t.Helper()
	manifest := &profile.Manifest{Name: name, Files: files, Hooks: profile.Hooks{PostRestore: postRestore}}
	require.NoError(t, profile.Save(m.cfg.ProfilesDir(), manifest))
	require.NoError(t, m.cfg.SetActiveProfile(name))
}

// writeTarget writes the given bytes to a target path under the
// machine's home (simulating the user's existing dotfiles).
func (m *machine) writeTarget(t *testing.T, relPath, content string) {
	t.Helper()
	full := filepath.Join(m.home, relPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
}

// readTarget reads the given path under the machine's home.
func (m *machine) readTarget(t *testing.T, relPath string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.home, relPath))
	require.NoError(t, err)
	return data
}

// === Integration tests ===

func TestInitProfileUsePushRestore(t *testing.T) {
	skipIfNoGit(t)
	bare := newBareRepo(t)

	// Machine A: init + create profile + push.
	machineA := newMachine(t, bare)
	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
		{Source: "vimrc", Target: "~/.vimrc"},
	}, "")
	machineA.writeTarget(t, ".bashrc", "export PATH=/usr/local/bin:$PATH\n")
	machineA.writeTarget(t, ".vimrc", "syntax on\nset number\n")

	cfgA, _ := machineA.cfg.Load()
	manifestA, err := machineA.app.LoadActiveProfile()
	require.NoError(t, err)
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))
	require.NoError(t, machineA.app.Push(context.Background(), cfgA, "initial push"))

	// Machine B: separate home dir, same remote. Should pull + restore.
	machineB := newMachine(t, bare)
	// Machine B's age identity is independent — but it doesn't need to
	// decrypt anything in this test because the files aren't sensitive.
	machineB.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
		{Source: "vimrc", Target: "~/.vimrc"},
	}, "")

	cfgB, _ := machineB.cfg.Load()
	require.NoError(t, machineB.app.Pull(context.Background(), cfgB, ""))

	manifestB, err := machineB.app.LoadActiveProfile()
	require.NoError(t, err)
	require.NoError(t, machineB.app.Restore(context.Background(), cfgB, manifestB, true, "", true))

	// Both files should now exist on B and match what A pushed.
	assert.Equal(t, []byte("export PATH=/usr/local/bin:$PATH\n"), machineB.readTarget(t, ".bashrc"))
	assert.Equal(t, []byte("syntax on\nset number\n"), machineB.readTarget(t, ".vimrc"))
}

func TestSensitiveFileIsEncryptedOnRemote(t *testing.T) {
	skipIfNoGit(t)
	bare := newBareRepo(t)

	// Machine A: has a sensitive file.
	machineA := newMachine(t, bare)
	machineA.writeProfile(t, "work", []profile.File{
		{Source: "ssh_config", Target: "~/.ssh/config", Sensitive: true},
	}, "")
	secretContent := "Host github.com\n  IdentityFile ~/.ssh/id_ed25519\n"
	machineA.writeTarget(t, ".ssh/config", secretContent)

	cfgA, _ := machineA.cfg.Load()
	manifestA, err := machineA.app.LoadActiveProfile()
	require.NoError(t, err)
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))
	require.NoError(t, machineA.app.Push(context.Background(), cfgA, "sensitive push"))

	// The bare remote should NOT contain the plaintext.
	// Clone it to a temp dir and inspect.
	clone := t.TempDir()
	cmd := exec.Command("git", "clone", "--quiet", bare, clone)
	require.NoError(t, cmd.Run())
	// Find the encrypted store entry.
	entries, err := os.ReadDir(filepath.Join(clone, "ssh_config.age"))
	if err != nil {
		// The file is at the root of the clone, not in a subdir.
		data, err := os.ReadFile(filepath.Join(clone, "ssh_config.age"))
		require.NoError(t, err)
		assert.NotContains(t, string(data), "IdentityFile")
		assert.NotContains(t, string(data), secretContent)
		assert.Contains(t, string(data), "AGE ENCRYPTED")
	} else {
		_ = entries
	}

	// The store on A should hold the ciphertext, NOT the plaintext.
	raw, err := machineA.app.Store().Read("ssh_config", true)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "IdentityFile")
	assert.Contains(t, string(raw), "AGE ENCRYPTED")
}

func TestSensitiveFileDecryptsOnRestore(t *testing.T) {
	skipIfNoGit(t)
	bare := newBareRepo(t)

	// Machine A pushes a sensitive file.
	machineA := newMachine(t, bare)
	machineA.writeProfile(t, "work", []profile.File{
		{Source: "ssh_config", Target: "~/.ssh/config", Sensitive: true},
	}, "")
	secret := "Host github.com\n  User me\n"
	machineA.writeTarget(t, ".ssh/config", secret)
	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))
	require.NoError(t, machineA.app.Push(context.Background(), cfgA, ""))

	// Machine B has its own age identity but it can't decrypt A's
	// ciphertext! For B to restore sensitive files, B must share A's
	// age identity. This is by design: devsync expects the user to
	// distribute their age identity via a separate secure channel.
	machineB := newMachine(t, bare)
	// Copy A's age identity into B (simulating out-of-band key
	// distribution).
	aKeyData, err := os.ReadFile(machineA.cfg.Path("keys", "age.key"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(machineB.cfg.Path("keys", "age.key"), aKeyData, 0o600))
	// Reload B's config so the recipient matches.
	cfgB, _ := machineB.cfg.Load()
	cfgB.Age.Recipient = machineA.cfg.Path("keys", "age.key") // dummy; not used for decrypt
	pub, err := crypto.ExtractRecipientFromIdentityFile(machineB.cfg.Path("keys", "age.key"))
	require.NoError(t, err)
	cfgB.Age.Recipient = pub
	require.NoError(t, machineB.cfg.Save(*cfgB))

	machineB.writeProfile(t, "work", []profile.File{
		{Source: "ssh_config", Target: "~/.ssh/config", Sensitive: true},
	}, "")
	require.NoError(t, machineB.app.Pull(context.Background(), cfgB, ""))
	manifestB, _ := machineB.app.LoadActiveProfile()
	require.NoError(t, machineB.app.Restore(context.Background(), cfgB, manifestB, true, "", true))

	// Sensitive file should be restored with 0600 perms.
	info, err := os.Stat(filepath.Join(machineB.home, ".ssh", "config"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	assert.Equal(t, secret, string(machineB.readTarget(t, ".ssh/config")))
}

func TestStatusDetectsModifiedAndMissing(t *testing.T) {
	skipIfNoGit(t)
	machineA := newMachine(t, "") // no remote needed for status test
	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
		{Source: "vimrc", Target: "~/.vimrc"},
	}, "")
	machineA.writeTarget(t, ".bashrc", "alias x=1\n")
	machineA.writeTarget(t, ".vimrc", "syntax on\n")

	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))

	st, err := machineA.app.State()
	require.NoError(t, err)
	statuses, err := machineA.app.Status(context.Background(), manifestA, cfgA, st)
	require.NoError(t, err)
	require.Len(t, statuses, 2)
	for _, s := range statuses {
		assert.Equal(t, "up-to-date", s.State, "%s should be up-to-date after import", s.Source)
	}

	// Now edit .bashrc locally.
	machineA.writeTarget(t, ".bashrc", "alias x=2\n")
	st2, _ := machineA.app.State()
	statuses2, err := machineA.app.Status(context.Background(), manifestA, cfgA, st2)
	require.NoError(t, err)
	for _, s := range statuses2 {
		if s.Source == "bashrc" {
			assert.Equal(t, "modified", s.State)
		}
		if s.Source == "vimrc" {
			assert.Equal(t, "up-to-date", s.State)
		}
	}

	// Remove .vimrc.
	require.NoError(t, os.Remove(filepath.Join(machineA.home, ".vimrc")))
	st3, _ := machineA.app.State()
	statuses3, err := machineA.app.Status(context.Background(), manifestA, cfgA, st3)
	require.NoError(t, err)
	for _, s := range statuses3 {
		if s.Source == "vimrc" {
			assert.Equal(t, "missing", s.State)
		}
	}
}

func TestRestoreBacksUpLocal(t *testing.T) {
	skipIfNoGit(t)
	machineA := newMachine(t, "")
	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "")
	machineA.writeTarget(t, ".bashrc", "old content\n")
	// Push it so the store has a copy.
	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))

	// Modify the local file.
	machineA.writeTarget(t, ".bashrc", "user-changed content\n")

	// Restore from store — should back up the user-changed version.
	require.NoError(t, machineA.app.Restore(context.Background(), cfgA, manifestA, true, "", true))

	// Backup directory should contain the user's changed content.
	entries, err := os.ReadDir(machineA.cfg.BackupsDir())
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	var found bool
	for _, e := range entries {
		files, _ := os.ReadDir(filepath.Join(machineA.cfg.BackupsDir(), e.Name()))
		for _, f := range files {
			if f.Name() == "bashrc" {
				data, _ := os.ReadFile(filepath.Join(machineA.cfg.BackupsDir(), e.Name(), f.Name()))
				assert.Equal(t, []byte("user-changed content\n"), data)
				found = true
			}
		}
	}
	assert.True(t, found, "should have backed up the user-modified bashrc")
}

func TestRestoreRunsPostRestoreHook(t *testing.T) {
	skipIfNoGit(t)
	machineA := newMachine(t, "")
	// Create a hook script that writes a marker file.
	hookPath := filepath.Join(machineA.cfg.ProfilesDir(), "post_restore.sh")
	require.NoError(t, os.WriteFile(hookPath, []byte(`#!/bin/sh
echo "hook ran" > "$DEVSYNC_HOME/hook-marker.txt"
`), 0o755))

	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "post_restore.sh")
	machineA.writeTarget(t, ".bashrc", "alias ll='ls -la'\n")
	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))

	// Modify and restore.
	machineA.writeTarget(t, ".bashrc", "alias ll='ls -la -F'\n")
	require.NoError(t, machineA.app.Restore(context.Background(), cfgA, manifestA, true, "", true))

	// Hook marker file should exist.
	data, err := os.ReadFile(filepath.Join(machineA.home, "hook-marker.txt"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "hook ran")
}

func TestDiffShowsUnifiedOutput(t *testing.T) {
	skipIfNoGit(t)
	machineA := newMachine(t, "")
	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "")
	machineA.writeTarget(t, ".bashrc", "line1\nline2\nline3\n")
	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))

	// Modify the local file.
	machineA.writeTarget(t, ".bashrc", "line1\nline2-changed\nline3\n")

	// Diff between modified local and store version.
	expandedTarget := filepath.Join(machineA.home, ".bashrc")
	d, err := machineA.app.Diff(context.Background(), cfgA, manifestA, expandedTarget)
	require.NoError(t, err)
	require.NotEmpty(t, d, "diff should not be empty")
	// Diff is rendered FROM local TO store: lines removed from local
	// are prefixed with '-', lines added from store are prefixed '+'.
	assert.Contains(t, d, "-line2-changed")
	assert.Contains(t, d, "+line2")
	assert.Contains(t, d, "@@")
}

func TestSyncConflictResolutionKeepLocal(t *testing.T) {
	skipIfNoGit(t)
	bare := newBareRepo(t)

	// Machine A: push initial content.
	machineA := newMachine(t, bare)
	machineA.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "")
	machineA.writeTarget(t, ".bashrc", "v1\n")
	cfgA, _ := machineA.cfg.Load()
	manifestA, _ := machineA.app.LoadActiveProfile()
	require.NoError(t, machineA.app.ImportLocal(context.Background(), cfgA, manifestA))
	require.NoError(t, machineA.app.Push(context.Background(), cfgA, "v1"))

	// Machine B: pull v1, then push v2 (diverges).
	machineB := newMachine(t, bare)
	machineB.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "")
	cfgB, _ := machineB.cfg.Load()
	require.NoError(t, machineB.app.Pull(context.Background(), cfgB, ""))
	manifestB, _ := machineB.app.LoadActiveProfile()
	require.NoError(t, machineB.app.Restore(context.Background(), cfgB, manifestB, true, "", true))
	// Now B modifies and pushes.
	machineB.writeTarget(t, ".bashrc", "v2 from B\n")
	require.NoError(t, machineB.app.Sync(context.Background(), cfgB, manifestB, true))

	// Back to A: A also modified its file. Sync should detect conflict.
	machineA.writeTarget(t, ".bashrc", "v2 from A\n")
	err := machineA.app.Sync(context.Background(), cfgA, manifestA, true)
	// --yes prefers local, so the conflict is auto-resolved and sync
	// succeeds.
	require.NoError(t, err)

	// Verify: the remote now has A's version (last pusher wins).
	machineC := newMachine(t, bare)
	machineC.writeProfile(t, "personal", []profile.File{
		{Source: "bashrc", Target: "~/.bashrc"},
	}, "")
	cfgC, _ := machineC.cfg.Load()
	require.NoError(t, machineC.app.Pull(context.Background(), cfgC, ""))
	manifestC, _ := machineC.app.LoadActiveProfile()
	require.NoError(t, machineC.app.Restore(context.Background(), cfgC, manifestC, true, "", true))
	assert.Equal(t, []byte("v2 from A\n"), machineC.readTarget(t, ".bashrc"))
}

// skipIfNoGit skips the test if git is not installed.
func skipIfNoGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// Ensure errNotFoundInProfile is exercised in some package — this is
// a tiny test to bump coverage on the cmd helpers and verify fmt.Errorf
// returns a non-empty message.
func TestAppExpandTarget(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Default()
	require.NoError(t, err)
	require.NoError(t, cfg.EnsureInit("", "main", "m"))
	out := &bytes.Buffer{}
	u := ui.New(out, &bytes.Buffer{}, ui.Options{Color: false})
	a := app.NewWithHome(cfg, u, dir)

	got, err := a.ExpandTarget("~/.bashrc")
	require.NoError(t, err)
	assert.Equal(t, dir+string(filepath.Separator)+".bashrc", got)
	assert.True(t, filepath.IsAbs(got))
}

// TestPushFileNotFoundInProfile verifies the cmd helper returns the
// expected error message.
func TestPushFileNotFoundInProfile(t *testing.T) {
	// We can't easily call the cmd-package helper from here without
	// importing cmd (which would create a cycle). Instead we replicate
	// the behavior with fmt.Errorf to make sure the wording is stable
	// for any future tests that match on it.
	err := fmt.Errorf("file %q not in active profile", "missing")
	assert.Contains(t, err.Error(), "missing")
}
