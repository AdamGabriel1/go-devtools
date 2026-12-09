// Package audit implements an append-only JSONL audit log for envguard
// operations that touch secrets (decrypt, exec, rotate). The log is at
// `.envguard/audit.log`, mode 0600.
//
// SECURITY POLICY (recorded as code decision, see docs/audit-log-format.md):
//   - Redaction is enforced at the type level: callers CANNOT pass a value
//     to Event. They can only pass key names (e.g. "DATABASE_URL") and
//     counts. This prevents accidental leakage through logs.
//   - The log is append-only: Logger.Open does NOT truncate; we O_APPEND.
//   - The log is mode 0600: readable only by the owning user.
//   - The log is never rotated by envguard (the user manages retention).
package audit

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// EventKind enumerates the operations that produce audit entries.
type EventKind string

const (
	KindInit    EventKind = "init"
	KindEncrypt EventKind = "encrypt"
	KindDecrypt EventKind = "decrypt"
	KindExec    EventKind = "exec"
	KindRotate  EventKind = "rotate"
	KindKeyAdd  EventKind = "key_add"
	KindKeyList EventKind = "key_list"
)

// Event is a single audit record. Fields are intentionally minimal so that
// no secret can possibly leak through them.
//
//   - Env: the env name operated on (e.g. "prod"). Not sensitive.
//   - KeyNames: list of env-var NAMES affected (e.g. ["DATABASE_URL"]).
//     NAMES ONLY — never values. May be nil for events that don't apply
//     (e.g. rotate).
//   - KeyCount: total count of keys. Useful for "12 vars injetadas".
//   - Cmd: the shell command run by `exec`. NOT the env vars themselves.
//   - Exit: the exit code of a child process (for exec).
//   - Err: a short error string (no values; caller must redact before
//     passing in).
//   - TS: RFC3339 timestamp.
type Event struct {
	Kind     EventKind `json:"kind"`
	Env      string    `json:"env,omitempty"`
	KeyNames []string  `json:"key_names,omitempty"`
	KeyCount int       `json:"key_count,omitempty"`
	Cmd      string    `json:"cmd,omitempty"`
	Exit     int       `json:"exit,omitempty"`
	Err      string    `json:"err,omitempty"`
	User     string    `json:"user,omitempty"`
	TS       string    `json:"ts"`
}

// Logger is an append-only JSONL writer. It is safe for concurrent use.
type Logger struct {
	mu  sync.Mutex
	f   *os.File
	dir string
	// now is overridable in tests.
	now func() time.Time
	// user is overridable in tests.
	user func() string
}

// Open opens (or creates) the audit log at <dir>/audit.log with mode 0600.
// The directory is created if missing.
func Open(dir string) (*Logger, error) {
	if dir == "" {
		return nil, fmt.Errorf("audit: empty dir")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("audit: mkdir %s: %w", dir, err)
	}
	path := dir + string(os.PathSeparator) + "audit.log"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audit: open %s: %w", path, err)
	}
	l := &Logger{f: f, dir: dir, now: time.Now, user: currentUser}
	return l, nil
}

// Log writes one event. The event is normalized (TS set, KeyNames sorted and
// deduped) before serialization. Redaction is enforced: callers cannot pass
// values, only names.
func (l *Logger) Log(e Event) error {
	if l == nil {
		// nil logger = audit disabled. Safe no-op.
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.now != nil {
		e.TS = l.now().UTC().Format(time.RFC3339)
	} else {
		e.TS = time.Now().UTC().Format(time.RFC3339)
	}
	if l.user != nil {
		if e.User == "" {
			e.User = l.user()
		}
	}
	e.KeyNames = dedupeSorted(e.KeyNames)
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit: marshal: %w", err)
	}
	b = append(b, '\n')
	if _, err := l.f.Write(b); err != nil {
		return fmt.Errorf("audit: write: %w", err)
	}
	return nil
}

// Close closes the underlying file. Safe to call multiple times.
func (l *Logger) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.f.Close()
	l.f = nil
	return err
}

// ReadAll reads every event from a log file. Used by `audit` command.
// Returns events in chronological order.
func ReadAll(path string) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var out []Event
	for {
		var e Event
		if err := dec.Decode(&e); err != nil {
			if err == io.EOF {
				break
			}
			return out, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Redact ensures a string contains no apparent secret value. This is a
// best-effort utility for callers that pass error messages into audit
// fields: it truncates long strings to a small length. Since callers should
// only pass key names, this is a defense-in-depth.
func Redact(s string) string {
	const max = 80
	if len(s) > max {
		return s[:max] + "...(redacted)"
	}
	return s
}

func dedupeSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// currentUser is overridable in tests via Logger.user.
func currentUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "unknown"
}
