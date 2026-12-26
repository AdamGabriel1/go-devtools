package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/state"
	"github.com/AdamGabriel1/go-devtools/devsync/internal/store"
)

func TestStorePathSensitiveSuffix(t *testing.T) {
	s := store.New(t.TempDir())
	assert.Equal(t, filepath.Join(s.Root, "bashrc"), s.Path("bashrc", false))
	assert.Equal(t, filepath.Join(s.Root, "ssh_config.age"), s.Path("ssh_config", true))
}

func TestStoreWriteReadRoundtrip(t *testing.T) {
	s := store.New(t.TempDir())
	data := []byte("export PATH=/usr/bin:$PATH\n")
	require.NoError(t, s.Write("bashrc", false, data))
	got, err := s.Read("bashrc", false)
	require.NoError(t, err)
	assert.Equal(t, data, got)

	// File mode for non-sensitive should be 0644.
	info, err := os.Stat(s.Path("bashrc", false))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestStoreWriteSensitiveIsEncryptedOnDisk(t *testing.T) {
	s := store.New(t.TempDir())
	kp, _ := crypto.GenerateKey()
	plaintext := []byte("Host github.com\n  IdentityFile ~/.ssh/id_ed25519\n")
	require.NoError(t, s.EncryptSensitive("ssh_config", plaintext, kp.Recipient()))

	// File should exist at .age path with 0600 mode.
	info, err := os.Stat(s.Path("ssh_config", true))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// On-disk bytes must NOT equal plaintext.
	raw, err := s.Read("ssh_config", true)
	require.NoError(t, err)
	assert.NotEqual(t, plaintext, raw)
	assert.Contains(t, string(raw), "AGE ENCRYPTED FILE")
}

func TestStoreReadPlaintextDecryptsSensitive(t *testing.T) {
	s := store.New(t.TempDir())
	kp, _ := crypto.GenerateKey()
	plaintext := []byte("Host github.com\n  IdentityFile ~/.ssh/id_ed25519\n")
	require.NoError(t, s.EncryptSensitive("ssh_config", plaintext, kp.Recipient()))

	dec := func(ct []byte) ([]byte, error) { return crypto.Decrypt(ct, kp.Identity) }
	got, err := s.ReadPlaintext("ssh_config", true, dec)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)

	// Plaintext for non-sensitive files passes through.
	require.NoError(t, s.Write("bashrc", false, []byte("alias ll='ls -la'\n")))
	got2, err := s.ReadPlaintext("bashrc", false, nil)
	require.NoError(t, err)
	assert.Equal(t, []byte("alias ll='ls -la'\n"), got2)
}

func TestStoreReadPlaintextSensitiveWithoutDecryptFails(t *testing.T) {
	s := store.New(t.TempDir())
	require.NoError(t, s.Write("x.age", true, []byte("garbage")))
	_, err := s.ReadPlaintext("x.age", true, nil)
	require.Error(t, err)
}

func TestStoreHashIsStable(t *testing.T) {
	s := store.New(t.TempDir())
	data := []byte("hello\n")
	require.NoError(t, s.Write("bashrc", false, data))
	h1, err := s.Hash("bashrc", false)
	require.NoError(t, err)
	h2, err := s.Hash("bashrc", false)
	require.NoError(t, err)
	assert.Equal(t, h1, h2)
	assert.Len(t, h1, 64) // sha256 hex
}

func TestStoreHashMatchesHashBytes(t *testing.T) {
	s := store.New(t.TempDir())
	data := []byte("hello\n")
	require.NoError(t, s.Write("bashrc", false, data))
	h, err := s.Hash("bashrc", false)
	require.NoError(t, err)
	assert.Equal(t, state.HashBytes(data), h)
}

func TestStoreImportFromTarget(t *testing.T) {
	s := store.New(t.TempDir())
	kp, _ := crypto.GenerateKey()
	// Create a target file.
	src := filepath.Join(t.TempDir(), "vimrc")
	require.NoError(t, os.WriteFile(src, []byte("syntax on\n"), 0o644))
	require.NoError(t, s.ImportFromTarget("vimrc", src, false, nil))
	got, err := s.Read("vimrc", false)
	require.NoError(t, err)
	assert.Equal(t, []byte("syntax on\n"), got)

	// Sensitive import should produce encrypted bytes in the store.
	src2 := filepath.Join(t.TempDir(), "ssh_config")
	require.NoError(t, os.WriteFile(src2, []byte("Host *"), 0o600))
	require.NoError(t, s.ImportFromTarget("ssh_config", src2, true, kp.Recipient()))
	raw, err := s.Read("ssh_config", true)
	require.NoError(t, err)
	assert.NotEqual(t, []byte("Host *"), raw)
	assert.Contains(t, string(raw), "AGE ENCRYPTED")
}

func TestStoreExportToTarget(t *testing.T) {
	s := store.New(t.TempDir())
	kp, _ := crypto.GenerateKey()
	plaintext := []byte("syntax on\nset number\n")
	require.NoError(t, s.Write("vimrc", false, plaintext))
	require.NoError(t, s.EncryptSensitive("ssh_config", []byte("Host *"), kp.Recipient()))

	tgt := filepath.Join(t.TempDir(), "out", "vimrc")
	require.NoError(t, s.ExportToTarget("vimrc", tgt, false, nil, 0))
	got, err := os.ReadFile(tgt)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)
	info, _ := os.Stat(tgt)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())

	tgt2 := filepath.Join(t.TempDir(), "out", "ssh_config")
	dec := func(ct []byte) ([]byte, error) { return crypto.Decrypt(ct, kp.Identity) }
	require.NoError(t, s.ExportToTarget("ssh_config", tgt2, true, dec, 0))
	got2, err := os.ReadFile(tgt2)
	require.NoError(t, err)
	assert.Equal(t, []byte("Host *"), got2)
	info2, _ := os.Stat(tgt2)
	assert.Equal(t, os.FileMode(0o600), info2.Mode().Perm())
}

func TestStoreListDeduplicatesSensitiveSuffix(t *testing.T) {
	s := store.New(t.TempDir())
	require.NoError(t, s.Write("bashrc", false, []byte("a")))
	require.NoError(t, s.Write("ssh_config", true, []byte("enc")))
	list, err := s.List()
	require.NoError(t, err)
	// Should be ["bashrc", "ssh_config"] (no .age suffix).
	assert.Contains(t, list, "bashrc")
	assert.Contains(t, list, "ssh_config")
	assert.NotContains(t, list, "ssh_config.age")
}

func TestStoreRemoveIsIdempotent(t *testing.T) {
	s := store.New(t.TempDir())
	require.NoError(t, s.Write("bashrc", false, []byte("a")))
	require.NoError(t, s.Remove("bashrc", false))
	require.NoError(t, s.Remove("bashrc", false)) // missing -> no error
	_, err := s.Read("bashrc", false)
	assert.Error(t, err)
}

func TestStoreExists(t *testing.T) {
	s := store.New(t.TempDir())
	assert.False(t, s.Exists("bashrc", false))
	require.NoError(t, s.Write("bashrc", false, []byte("a")))
	assert.True(t, s.Exists("bashrc", false))
	assert.False(t, s.Exists("bashrc", true)) // sensitive path doesn't exist
}

func TestStoreIsSensitiveStored(t *testing.T) {
	s := store.New(t.TempDir())
	kp, _ := crypto.GenerateKey()
	assert.False(t, s.IsSensitiveStored("ssh_config"))
	require.NoError(t, s.EncryptSensitive("ssh_config", []byte("x"), kp.Recipient()))
	assert.True(t, s.IsSensitiveStored("ssh_config"))
}
