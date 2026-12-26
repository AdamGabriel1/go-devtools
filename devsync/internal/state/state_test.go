package state_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/state"
)

func TestLoadMissingReturnsEmptyState(t *testing.T) {
	st, err := state.Load(filepath.Join(t.TempDir(), "missing.json"))
	require.NoError(t, err)
	assert.NotNil(t, st)
	assert.Empty(t, st.Files)
}

func TestSaveAndLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st := state.New().WithPath(path)
	st.Set(state.FileState{
		Hash:      "abc123",
		Target:    "/home/u/.bashrc",
		Source:    "bashrc",
		Sensitive: false,
		MachineID: "host-a",
	})
	require.NoError(t, st.Save())

	loaded, err := state.Load(path)
	require.NoError(t, err)
	fs, ok := loaded.Get("bashrc")
	require.True(t, ok)
	assert.Equal(t, "abc123", fs.Hash)
	assert.Equal(t, "host-a", fs.MachineID)
	assert.Equal(t, "/home/u/.bashrc", fs.Target)
	// UpdatedAt should be a non-empty RFC 3339 string.
	assert.NotEmpty(t, fs.UpdatedAt)
	_, err = time.Parse(time.RFC3339, fs.UpdatedAt)
	assert.NoError(t, err)
}

func TestLoadCorruptReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))
	_, err := state.Load(path)
	require.Error(t, err)
}

func TestSaveAtomicDoesNotLeaveTempFile(t *testing.T) {
	dir := t.TempDir()
	st := state.New().WithPath(filepath.Join(dir, "state.json"))
	st.Set(state.FileState{Hash: "x", Source: "a"})
	require.NoError(t, st.Save())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	// Only state.json should exist; no leftover .state-*.json temp files.
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Equal(t, []string{"state.json"}, names)
}

func TestStateSaveWithoutPathReturnsError(t *testing.T) {
	st := state.New()
	err := st.Save()
	require.Error(t, err)
}

func TestStateDelete(t *testing.T) {
	st := state.New()
	st.Set(state.FileState{Source: "a", Hash: "1"})
	assert.True(t, st.Delete("a"))
	assert.False(t, st.Delete("a"))
}

func TestStateSourcesAreSorted(t *testing.T) {
	st := state.New()
	st.Set(state.FileState{Source: "c", Hash: "x"})
	st.Set(state.FileState{Source: "a", Hash: "x"})
	st.Set(state.FileState{Source: "b", Hash: "x"})
	assert.Equal(t, []string{"a", "b", "c"}, st.Sources())
}

func TestHashFileMissingReturnsEmpty(t *testing.T) {
	h, err := state.HashFile(filepath.Join(t.TempDir(), "missing"))
	require.NoError(t, err)
	assert.Empty(t, h)
}

func TestHashFileProducesStableHex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello\n"), 0o644))
	h1, err := state.HashFile(path)
	require.NoError(t, err)
	h2, err := state.HashFile(path)
	require.NoError(t, err)
	assert.Equal(t, h1, h2)
	assert.Len(t, h1, 64)
	assert.Equal(t, state.HashBytes([]byte("hello\n")), h1)
}

func TestStateMarkSync(t *testing.T) {
	st := state.New()
	st.MarkSync(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC))
	assert.Equal(t, "2025-01-02T03:04:05Z", st.LastSync)
}
