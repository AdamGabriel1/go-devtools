// Package state persists the per-machine state needed to detect drift
// across machines: the sha256 of each target file at the moment it was
// last restored (or pushed), the timestamp of that operation, and the
// machine-id that performed it.
//
// state.json is the bridge between the local filesystem and the store.
// A file is considered:
//
//   - "up-to-date": local hash == state hash == store hash
//   - "modified":   local hash != state hash (the user edited the file)
//   - "out-of-sync": state hash != store hash (someone else pushed)
//   - "missing":    the local file is absent
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// FileState is one entry in state.json, keyed by the manifest source
// (relative path inside store/, e.g. "ssh_config").
type FileState struct {
	// Hash is the sha256 hex of the plaintext bytes last written to
	// Target. The plaintext hash is what we compare against the local
	// file; comparing against the store hash for sensitive files would
	// always disagree (the store holds ciphertext).
	Hash string `json:"hash"`

	// Target is the absolute path of the file on the local machine.
	Target string `json:"target"`

	// Source is the manifest source path (relative to store/).
	Source string `json:"source"`

	// Sensitive is true if the manifest entry is marked sensitive.
	Sensitive bool `json:"sensitive"`

	// UpdatedAt is the RFC 3339 timestamp of the last restore/push.
	UpdatedAt string `json:"updated_at"`

	// MachineID is the devsync machine-id that performed the last
	// write. Useful for debugging "who changed what".
	MachineID string `json:"machine_id"`
}

// State is the entire state.json document.
type State struct {
	// Files maps source -> FileState.
	Files map[string]FileState `json:"files"`

	// LastSync is the RFC 3339 timestamp of the last successful sync,
	// or empty if no sync has happened yet.
	LastSync string `json:"last_sync,omitempty"`

	// path is the on-disk location of state.json, kept for Save().
	path string
}

// Load reads state.json from path. If the file does not exist, an empty
// State is returned (no error) — callers can then call Save to create
// it. A corrupt file is an error.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{Files: map[string]FileState{}, path: path}, nil
		}
		return nil, fmt.Errorf("reading state %s: %w", path, err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parsing state %s: %w", path, err)
	}
	if s.Files == nil {
		s.Files = map[string]FileState{}
	}
	s.path = path
	return &s, nil
}

// Save writes state.json atomically. path is taken from the receiver's
// path field, which is set by Load. If you constructed a State manually
// (e.g. in tests), call WithPath first.
func (s *State) Save() error {
	if s.path == "" {
		return errors.New("state: cannot Save without a path (use WithPath)")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("creating state dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshalling state: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.json")
	if err != nil {
		return fmt.Errorf("creating temp state: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp state: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod state: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("renaming state: %w", err)
	}
	return nil
}

// WithPath returns a copy of s with the on-disk path set, so callers can
// do `state.New().WithPath(p).Save()`. The original s is left untouched.
func (s *State) WithPath(path string) *State {
	cp := *s
	cp.path = path
	if cp.Files == nil {
		cp.Files = map[string]FileState{}
	}
	return &cp
}

// New returns an empty State suitable for further mutation.
func New() *State { return &State{Files: map[string]FileState{}} }

// Set records (or overwrites) the state for a source.
func (s *State) Set(fs FileState) {
	if fs.UpdatedAt == "" {
		fs.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	s.Files[fs.Source] = fs
}

// Get returns the FileState for source and a boolean indicating presence.
func (s *State) Get(source string) (FileState, bool) {
	fs, ok := s.Files[source]
	return fs, ok
}

// Delete removes the entry for source, returning whether it existed.
func (s *State) Delete(source string) bool {
	_, ok := s.Files[source]
	delete(s.Files, source)
	return ok
}

// Sources returns the sorted list of sources recorded in state.json.
func (s *State) Sources() []string {
	out := make([]string, 0, len(s.Files))
	for k := range s.Files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MarkSync records that a sync completed at the given time.
func (s *State) MarkSync(t time.Time) {
	s.LastSync = t.UTC().Format(time.RFC3339)
}

// HashFile computes the sha256 hex digest of the file at path. Returns
// an empty string and no error if the file does not exist — callers can
// use that to detect "missing" files without a separate stat call.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashBytes returns the sha256 hex digest of an in-memory byte slice.
// Useful when computing the "store hash" of a plaintext after decrypting
// it, without writing a temp file.
func HashBytes(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
