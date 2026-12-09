// Package log wraps zap with a size-based rotating writer so that
// every mutating command's actions are auditable in
// ~/.devsync/devsync.log. Rotation keeps at most MaxBackups files, each
// at most MaxSize bytes.
package log

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const (
	// MaxSize is the maximum size in bytes of a single log file before
	// it is rotated.
	MaxSize = 1 << 20 // 1 MiB
	// MaxBackups is how many rotated files to keep alongside the
	// active one.
	MaxBackups = 3
)

// rotatingWriter is a minimal size-based rotator. We deliberately do
// not depend on lumberjack to keep the dependency closure small.
type rotatingWriter struct {
	mu      sync.Mutex
	path    string
	maxSize int64
	maxBk   int
	current *os.File
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	// Check size; rotate if needed.
	if info, err := w.current.Stat(); err == nil && info.Size()+int64(len(p)) > w.maxSize {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	return w.current.Write(p)
}

// Sync implements zapcore.WriteSyncer. We are unbuffered (Write goes
// directly to the underlying *os.File), so Sync is just an fsync on the
// current file to flush kernel buffers.
func (w *rotatingWriter) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current == nil {
		return nil
	}
	return w.current.Sync()
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current != nil {
		err := w.current.Close()
		w.current = nil
		return err
	}
	return nil
}

func (w *rotatingWriter) openLocked() error {
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	w.current = f
	return nil
}

func (w *rotatingWriter) rotateLocked() error {
	if err := w.current.Close(); err != nil {
		return err
	}
	w.current = nil
	// Shift backups: devsync.log.2 -> devsync.log.3, etc.
	for i := w.maxBk - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", w.path, i)
		dst := fmt.Sprintf("%s.%d", w.path, i+1)
		_ = os.Rename(src, dst)
	}
	_ = os.Rename(w.path, w.path+".1")
	return w.openLocked()
}

// Logger bundles a zap.Logger with its rotating writer so callers can
// Close() it at shutdown.
type Logger struct {
	*zap.SugaredLogger
	w io.Closer
}

// New opens (or creates) the log file at path and returns a Logger
// writing INFO-and-above lines as JSON. The level can be tightened by
// passing DebugLevel. If path is empty, the logger writes to stderr
// (useful in tests).
func New(path string, level zapcore.Level) (*Logger, error) {
	encoderCfg := zap.NewProductionEncoderConfig()
	encoderCfg.TimeKey = "ts"
	encoderCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	encoderCfg.EncodeLevel = zapcore.CapitalLevelEncoder
	enc := zapcore.NewJSONEncoder(encoderCfg)

	var ws zapcore.WriteSyncer
	var closer io.Closer
	if path == "" {
		ws = zapcore.Lock(os.Stderr)
	} else {
		w := &rotatingWriter{path: path, maxSize: MaxSize, maxBk: MaxBackups}
		ws = zapcore.Lock(w)
		closer = w
	}
	core := zapcore.NewCore(enc, ws, level)
	zl := zap.New(core).Sugar()
	return &Logger{SugaredLogger: zl, w: closer}, nil
}

// Close flushes the logger and closes the underlying writer.
func (l *Logger) Close() error {
	_ = l.Sync()
	if l.w != nil {
		return l.w.Close()
	}
	return nil
}
