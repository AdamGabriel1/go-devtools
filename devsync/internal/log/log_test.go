package log_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/log"
)

func TestNewCreatesLogFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devsync.log")
	lg, err := log.New(path, zapcore.InfoLevel)
	require.NoError(t, err)
	defer lg.Close()

	lg.Info("hello world")
	lg.Sync()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "hello world")
	// Should be JSON formatted: ts is the JSON time key.
	assert.Contains(t, string(data), `"ts"`)
}

func TestLoggerRotatesBySize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devsync.log")
	lg, err := log.New(path, zapcore.InfoLevel)
	require.NoError(t, err)
	defer lg.Close()

	// Force the constants to a smaller size for testing by writing
	// enough data to exceed MaxSize (1 MiB). We write ~1.2 MiB worth
	// of messages; each line is ~200 bytes so we need ~6000 writes.
	big := strings.Repeat("x", 200)
	for i := 0; i < 6000; i++ {
		lg.Info(big)
	}
	lg.Sync()

	// After rotation, there should be at least one backup file
	// (devsync.log.1) plus the active devsync.log.
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Contains(t, names, "devsync.log")
	assert.Contains(t, names, "devsync.log.1")
}

func TestNewWithEmptyPathWritesToStderr(t *testing.T) {
	// Empty path should not panic — the logger writes to stderr.
	lg, err := log.New("", zapcore.InfoLevel)
	require.NoError(t, err)
	defer lg.Close()
	lg.Info("won't crash")
}

func TestLoggerLevels(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devsync.log")
	lg, err := log.New(path, zapcore.ErrorLevel) // ERROR only
	require.NoError(t, err)
	defer lg.Close()

	lg.Info("should be filtered out")
	lg.Error("should appear")
	lg.Sync()

	data, _ := os.ReadFile(path)
	assert.NotContains(t, string(data), "should be filtered out")
	assert.Contains(t, string(data), "should appear")
}
