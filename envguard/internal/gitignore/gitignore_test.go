package gitignore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsure_CreatesNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	modified, err := Ensure(path)
	require.NoError(t, err)
	assert.True(t, modified)
	for _, e := range DefaultEntries {
		ok, _ := Contains(path, e)
		assert.True(t, ok, "missing entry %q", e)
	}
}

func TestEnsure_Idempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	m1, err := Ensure(path)
	require.NoError(t, err)
	assert.True(t, m1)
	// Read size; second call must not change file.
	info1, _ := os.Stat(path)
	size1 := info1.Size()
	m2, err := Ensure(path)
	require.NoError(t, err)
	assert.False(t, m2)
	info2, _ := os.Stat(path)
	assert.Equal(t, size1, info2.Size(), "file grew on idempotent call")
}

func TestEnsure_PreservesExistingLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	require.NoError(t, os.WriteFile(path, []byte("node_modules/\n*.log\n# my comment\n"), 0o644))
	modified, err := Ensure(path)
	require.NoError(t, err)
	assert.True(t, modified)
	data, _ := os.ReadFile(path)
	content := string(data)
	assert.Contains(t, content, "node_modules/")
	assert.Contains(t, content, "*.log")
	assert.Contains(t, content, "# my comment")
	assert.Contains(t, content, ".env")
}

func TestEnsure_DoesNotDuplicate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	// Pre-seed with some entries (not all).
	require.NoError(t, os.WriteFile(path, []byte(".env\n.envguard/keys/*.key\n"), 0o644))
	modified, err := Ensure(path)
	require.NoError(t, err)
	assert.True(t, modified)
	data, _ := os.ReadFile(path)
	content := string(data)
	// Count occurrences of `.env` line.
	count := 0
	for _, line := range splitLines(content) {
		if line == ".env" {
			count++
		}
	}
	assert.Equal(t, 1, count, "duplicate .env entry")
}

func TestEnsure_HandlesNoTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	// File ends without newline.
	require.NoError(t, os.WriteFile(path, []byte("foo"), 0o644))
	modified, err := Ensure(path)
	require.NoError(t, err)
	assert.True(t, modified)
	data, _ := os.ReadFile(path)
	// Ensure entries are on their own line.
	content := string(data)
	assert.Contains(t, content, "foo\n")
	assert.Contains(t, content, ".env\n")
}

func TestContains(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	require.NoError(t, os.WriteFile(path, []byte("foo\nbar  \nbaz\n"), 0o644))
	cases := []struct {
		entry string
		want  bool
	}{
		{"foo", true},
		{"bar", true}, // trailing spaces ignored by Contains
		{"baz", true},
		{"qux", false},
	}
	for _, c := range cases {
		got, _ := Contains(path, c.entry)
		assert.Equal(t, c.want, got, "entry %q", c.entry)
	}
}

func TestContains_MissingFile(t *testing.T) {
	c, err := Contains("/nonexistent/.gitignore", "foo")
	require.NoError(t, err)
	assert.False(t, c)
}

func TestDefaultEntries_Complete(t *testing.T) {
	// Sanity check the entries match the spec.
	expected := []string{
		".env",
		".env.*",
		"!.env.*.enc",
		"!.envguard/envs/*.enc",
		".envguard/keys/*.key",
	}
	assert.Equal(t, expected, DefaultEntries)
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}
