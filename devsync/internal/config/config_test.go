package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/config"
)

func TestEnsureInitCreatesExpectedLayout(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	require.NoError(t, m.EnsureInit("git@github.com:me/dotfiles.git", "main", ""))

	for _, sub := range []string{
		m.ProfilesDir(), m.StoreDir(), m.BackupsDir(), m.KeysDir(),
	} {
		info, err := os.Stat(sub)
		require.NoError(t, err, "%s should exist", sub)
		assert.True(t, info.IsDir())
	}
	// config.yaml should exist.
	info, err := os.Stat(m.ConfigFile())
	require.NoError(t, err)
	assert.False(t, info.IsDir())
	// state.json does NOT exist yet — it's created lazily on first
	// state.Save(). That's by design: a fresh machine has no state.
	_, err = os.Stat(m.StateFile())
	assert.True(t, os.IsNotExist(err))

	assert.True(t, m.IsInitialized())

	// keys dir should be 0700.
	info, err = os.Stat(m.KeysDir())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	cfg, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, "git@github.com:me/dotfiles.git", cfg.Remote.URL)
	assert.Equal(t, "main", cfg.Remote.Branch)
	assert.Equal(t, "git", cfg.Remote.Type)
	assert.NotEmpty(t, cfg.MachineID)
}

func TestEnsureInitIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	require.NoError(t, m.EnsureInit("", "main", "machine-1"))
	cfg, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, "machine-1", cfg.MachineID)

	// Second call should not overwrite machine_id when caller passes "".
	require.NoError(t, m.EnsureInit("", "main", ""))
	cfg2, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, "machine-1", cfg2.MachineID)
}

func TestEnsureInitDefaultsBranchToMain(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	require.NoError(t, m.EnsureInit("", "", "mid"))
	cfg, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, "main", cfg.Remote.Branch)
}

func TestLoadUninitializedReturnsErrNotInitialized(t *testing.T) {
	m := config.New(t.TempDir())
	_, err := m.Load()
	assert.ErrorIs(t, err, config.ErrNotInitialized)
}

func TestSaveAndLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	in := config.Config{
		Remote:        config.Remote{Type: "git", URL: "u", Branch: "b"},
		ActiveProfile: "personal",
		Age:           config.Age{IdentityFile: "/tmp/k", Recipient: "age1abc"},
		MachineID:     "mid",
	}
	require.NoError(t, m.Save(in))
	out, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, in, *out)
}

func TestSaveAtomicLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	require.NoError(t, m.Save(config.Config{MachineID: "x"}))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// Only config.yaml should exist.
	assert.Equal(t, []string{"config.yaml"}, names)
}

func TestSetActiveProfile(t *testing.T) {
	dir := t.TempDir()
	m := config.New(dir)
	require.NoError(t, m.EnsureInit("", "main", "m"))
	require.NoError(t, m.SetActiveProfile("work"))
	cfg, err := m.Load()
	require.NoError(t, err)
	assert.Equal(t, "work", cfg.ActiveProfile)
}

func TestDefaultUsesDEVSYNCHomeWhenSet(t *testing.T) {
	t.Setenv("DEVSYNC_HOME", t.TempDir())
	m, err := config.Default()
	require.NoError(t, err)
	assert.True(t, filepath.IsAbs(m.HomeDir))
}
