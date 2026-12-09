// Package gitignore manages .gitignore entries for envguard. The updater is
// idempotent: running `envguard init` twice must NOT duplicate lines.
//
// SECURITY POLICY:
//   - We ADD entries that keep secrets OUT of git.
//   - We NEVER remove existing user lines.
//   - We explicitly opt-IN to tracking the encrypted files via `!path`
//     negation entries.
package gitignore

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"
)

// DefaultEntries are the entries added by `envguard init`. The order is
// significant for deterministic output.
var DefaultEntries = []string{
	".env",
	".env.*",
	"!.env.*.enc",
	"!.envguard/envs/*.enc",
	".envguard/keys/*.key",
}

// Ensure updates (or creates) the .gitignore file at path, adding any missing
// entries from DefaultEntries. The file is rewritten atomically. Existing
// entries are preserved and their relative order is kept.
//
// Returns true if the file was modified (entries added), false if no change.
func Ensure(path string) (bool, error) {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("gitignore: read %s: %w", path, err)
	}

	// Collect existing non-empty lines (preserve order, preserve blank lines
	// and comments as-is).
	var existingLines []string
	scanner := bufio.NewScanner(bytes.NewReader(existing))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		existingLines = append(existingLines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("gitignore: scan: %w", err)
	}

	// Build a set of already-present entries (trimmed of trailing whitespace)
	// for fast lookup.
	present := map[string]struct{}{}
	for _, line := range existingLines {
		present[strings.TrimRight(line, " \t")] = struct{}{}
	}

	// Decide what to append.
	var toAdd []string
	for _, e := range DefaultEntries {
		if _, ok := present[e]; !ok {
			toAdd = append(toAdd, e)
		}
	}
	if len(toAdd) == 0 {
		// Idempotent: nothing to do.
		return false, nil
	}

	// Build the new content: original + new entries appended. If the
	// original didn't end with a newline, add one before appending.
	var buf bytes.Buffer
	if len(existing) > 0 {
		buf.Write(existing)
		if !bytes.HasSuffix(existing, []byte("\n")) {
			buf.WriteByte('\n')
		}
	}
	// Comment header (only when creating from scratch or appending).
	if len(existing) == 0 {
		buf.WriteString("# Managed by envguard — keeps secrets out of git,\n")
		buf.WriteString("# but allows the encrypted .env.<env>.enc files to be tracked.\n")
	}
	for _, e := range toAdd {
		buf.WriteString(e)
		buf.WriteByte('\n')
	}

	if err := atomicWrite(path, buf.Bytes(), 0o644); err != nil {
		return false, fmt.Errorf("gitignore: write %s: %w", path, err)
	}
	return true, nil
}

// atomicWrite writes data to a temp file in the same dir and renames it
// over the target. Avoids partial writes if the process is killed.
func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := dirOf(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".gitignore.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func dirOf(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i]
}

// Contains reports whether path has the given entry (exact line match, after
// trimming whitespace).
func Contains(path, entry string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		if strings.TrimRight(scanner.Text(), " \t") == entry {
			return true, nil
		}
	}
	return false, scanner.Err()
}
