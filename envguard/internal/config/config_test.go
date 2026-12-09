package config

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewDefault(t *testing.T) {
	c := NewDefault("dev")
	assert.Equal(t, SchemaVersion, c.Version)
	assert.Equal(t, "dev", c.DefaultEnv)
	require.Contains(t, c.Envs, "dev")
	assert.True(t, c.Audit.Enabled)
	assert.True(t, c.Audit.Redact)
}

func TestSaveAndLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	c := NewDefault("dev")
	c.AddRecipient("dev", "age1alice")
	c.AddRecipient("dev", "age1bob")
	c.AddEnv("staging", "")
	c.AddRecipient("staging", "age1alice")
	require.NoError(t, c.SaveAs(path))

	c2, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, c.Version, c2.Version)
	assert.Equal(t, c.DefaultEnv, c2.DefaultEnv)
	require.Contains(t, c2.Envs, "dev")
	require.Contains(t, c2.Envs, "staging")
	assert.ElementsMatch(t, []string{"age1alice", "age1bob"}, c2.Envs["dev"].Recipients)
	assert.ElementsMatch(t, []string{"age1alice"}, c2.Envs["staging"].Recipients)
}

func TestAddRecipient_Idempotent(t *testing.T) {
	c := NewDefault("dev")
	require.NoError(t, c.AddRecipient("dev", "age1alice"))
	require.NoError(t, c.AddRecipient("dev", "age1alice"))
	require.NoError(t, c.AddRecipient("dev", "age1alice"))
	assert.Len(t, c.Envs["dev"].Recipients, 1)
}

func TestAddRecipient_AllEnvs(t *testing.T) {
	c := NewDefault("dev")
	c.AddEnv("staging", "")
	c.AddEnv("prod", "")
	require.NoError(t, c.AddRecipient("", "age1alice"))
	for _, e := range c.Envs {
		assert.Contains(t, e.Recipients, "age1alice")
	}
}

func TestAddRecipient_UnknownEnv(t *testing.T) {
	c := NewDefault("dev")
	err := c.AddRecipient("nope", "age1alice")
	require.Error(t, err)
}

func TestAddRecipient_EmptyRecipient(t *testing.T) {
	c := NewDefault("dev")
	err := c.AddRecipient("dev", "   ")
	require.Error(t, err)
}

func TestRemoveRecipient(t *testing.T) {
	c := NewDefault("dev")
	c.AddRecipient("dev", "age1alice")
	c.AddRecipient("dev", "age1bob")
	assert.True(t, c.RemoveRecipient("dev", "age1alice"))
	assert.Len(t, c.Envs["dev"].Recipients, 1)
	assert.False(t, c.RemoveRecipient("dev", "age1nobody"))
	assert.False(t, c.RemoveRecipient("nope", "age1alice"))
}

func TestRemoveRecipient_AllEnvs(t *testing.T) {
	c := NewDefault("dev")
	c.AddEnv("staging", "")
	c.AddRecipient("", "age1alice")
	assert.True(t, c.RemoveRecipient("", "age1alice"))
	for _, e := range c.Envs {
		assert.NotContains(t, e.Recipients, "age1alice")
	}
}

func TestRevokedRecipients(t *testing.T) {
	c := NewDefault("dev")
	c.MarkRevoked("age1alice")
	c.MarkRevoked("age1alice") // idempotent
	c.MarkRevoked("age1bob")
	assert.True(t, c.IsRevoked("age1alice"))
	assert.True(t, c.IsRevoked("age1bob"))
	assert.False(t, c.IsRevoked("age1charlie"))
	assert.Len(t, c.RevokedRecipients, 2)
}

func TestEnvNames_Sorted(t *testing.T) {
	c := NewDefault("dev")
	c.AddEnv("prod", "")
	c.AddEnv("staging", "")
	names := c.EnvNames()
	expected := []string{"dev", "prod", "staging"}
	assert.True(t, sort.StringsAreSorted(names))
	assert.Equal(t, expected, names)
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/nonexistent/path/config.yaml")
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err))
}

func TestLoad_NewerVersionRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("version: 999\ndefault_env: dev\n"), 0o600))
	_, err := Load(path)
	require.Error(t, err)
}

func TestLoad_EmptyFileGetsDefaultVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(""), 0o600))
	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, SchemaVersion, c.Version)
}

func TestSave_CreatesDir(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "sub", "deep", "config.yaml")
	c := NewDefault("dev")
	require.NoError(t, c.SaveAs(nested))
	_, err := os.Stat(nested)
	require.NoError(t, err)
}

func TestSave_Is0600(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	c := NewDefault("dev")
	require.NoError(t, c.SaveAs(path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestRecipients_SortedOnSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	c := NewDefault("dev")
	c.AddRecipient("dev", "age1zzz")
	c.AddRecipient("dev", "age1aaa")
	c.AddRecipient("dev", "age1mmm")
	require.NoError(t, c.SaveAs(path))
	c2, err := Load(path)
	require.NoError(t, err)
	expected := []string{"age1aaa", "age1mmm", "age1zzz"}
	assert.Equal(t, expected, c2.Envs["dev"].Recipients)
}
