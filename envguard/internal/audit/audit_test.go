package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLogger(t *testing.T) (*Logger, string) {
	t.Helper()
	dir := t.TempDir()
	l, err := Open(dir)
	require.NoError(t, err)
	l.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	l.user = func() string { return "alice" }
	t.Cleanup(func() { _ = l.Close() })
	return l, filepath.Join(dir, "audit.log")
}

func TestLogger_AppendsJSONL(t *testing.T) {
	l, path := newTestLogger(t)
	require.NoError(t, l.Log(Event{Kind: KindEncrypt, Env: "dev", KeyCount: 3}))
	require.NoError(t, l.Log(Event{Kind: KindDecrypt, Env: "prod", KeyCount: 5, Exit: 0}))
	require.NoError(t, l.Close())

	// Verify file mode.
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Verify each line is valid JSON.
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	require.Len(t, lines, 2)

	var e1, e2 Event
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &e1))
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &e2))
	assert.Equal(t, KindEncrypt, e1.Kind)
	assert.Equal(t, "dev", e1.Env)
	assert.Equal(t, 3, e1.KeyCount)
	assert.Equal(t, "2026-01-02T03:04:05Z", e1.TS)
	assert.Equal(t, "alice", e1.User)
	assert.Equal(t, KindDecrypt, e2.Kind)
	assert.Equal(t, "prod", e2.Env)
}

func TestLogger_RedactsKeyNamesNotValues(t *testing.T) {
	l, path := newTestLogger(t)
	// Even if caller tries to pass a value-looking string, the field name
	// is KeyNames. The schema enforces no value field exists.
	require.NoError(t, l.Log(Event{
		Kind:     KindExec,
		Env:      "prod",
		Cmd:      "npm start",
		KeyNames: []string{"DATABASE_URL", "API_KEY"},
		KeyCount: 2,
		Exit:     0,
	}))
	require.NoError(t, l.Close())

	data, _ := os.ReadFile(path)
	// Field for values must not exist.
	assert.NotContains(t, string(data), "value", "audit schema must not have a value field")
	// Cmd is allowed (it's a shell command).
	assert.Contains(t, string(data), "npm start")
	// Key names are allowed.
	assert.Contains(t, string(data), "DATABASE_URL")
	assert.Contains(t, string(data), "API_KEY")
}

func TestLogger_DedupesKeyNames(t *testing.T) {
	l, path := newTestLogger(t)
	require.NoError(t, l.Log(Event{
		Kind:     KindDecrypt,
		Env:      "dev",
		KeyNames: []string{"A", "A", "B", "", "B", "C"},
	}))
	require.NoError(t, l.Close())

	events, err := ReadAll(path)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, []string{"A", "B", "C"}, events[0].KeyNames)
}

func TestLogger_NilSafe(t *testing.T) {
	var l *Logger
	// Must not panic.
	err := l.Log(Event{Kind: KindEncrypt, Env: "dev"})
	assert.NoError(t, err)
	assert.NoError(t, l.Close())
}

func TestLogger_TruncatesNever(t *testing.T) {
	// Open must append, never truncate.
	l, path := newTestLogger(t)
	require.NoError(t, l.Log(Event{Kind: KindEncrypt, Env: "dev"}))
	require.NoError(t, l.Close())

	l2, err := Open(filepath.Dir(path))
	require.NoError(t, err)
	l2.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	l2.user = func() string { return "alice" }
	require.NoError(t, l2.Log(Event{Kind: KindDecrypt, Env: "prod"}))
	require.NoError(t, l2.Close())

	events, err := ReadAll(path)
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, KindEncrypt, events[0].Kind)
	assert.Equal(t, KindDecrypt, events[1].Kind)
}

func TestReadAll_Empty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	require.NoError(t, os.WriteFile(path, []byte(""), 0o600))
	events, err := ReadAll(path)
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestReadAll_MalformedReturnsPartial(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	content := `{"kind":"encrypt","env":"dev","ts":"2026-01-01T00:00:00Z"}
not json
{"kind":"decrypt","env":"prod","ts":"2026-01-02T00:00:00Z"}`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	events, err := ReadAll(path)
	require.Error(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, "encrypt", string(events[0].Kind))
}

func TestRedact(t *testing.T) {
	short := "DATABASE_URL"
	long := strings.Repeat("x", 100)
	r := Redact(short)
	assert.Equal(t, short, r)
	r2 := Redact(long)
	assert.True(t, strings.HasSuffix(r2, "...(redacted)"))
}

func TestCurrentUser_NonEmpty(t *testing.T) {
	u := currentUser()
	assert.NotEmpty(t, u)
}
