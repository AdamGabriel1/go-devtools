// Package store manages the canonical copy of dotfiles that lives under
// ~/.devsync/store/. The store is treated as the local "source of truth":
//
//   - Plaintext files are stored as-is at store/<source>.
//   - Sensitive files (Sensitive=true in the manifest) are stored
//     encrypted at store/<source>.age using the age recipient from
//     config.yaml. The store on disk therefore always mirrors what
//     would be pushed to a remote, so a `pull` is just a sync into
//     the store directory.
//
// Decrypting sensitive files happens lazily: only `restore` and `diff`
// need to see the plaintext, and they pass through the crypto package.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
)

// SensitiveSuffix is appended to a manifest source path to form the
// store path of an encrypted sensitive file.
const SensitiveSuffix = ".age"

// Store wraps the on-disk store/ directory. All paths returned by its
// methods are absolute.
type Store struct {
	// Root is the absolute path of the store/ directory.
	Root string
}

// New returns a Store rooted at root. root should typically be
// config.Manager.StoreDir().
func New(root string) *Store { return &Store{Root: root} }

// Path returns the on-disk path of the given manifest source. If
// sensitive is true, the path is suffixed with SensitiveSuffix so the
// encrypted bytes live alongside plaintext ones.
func (s *Store) Path(source string, sensitive bool) string {
	if sensitive {
		return filepath.Join(s.Root, source+SensitiveSuffix)
	}
	return filepath.Join(s.Root, source)
}

// Exists reports whether the file for source (with its sensitivity
// taken into account) is present on disk.
func (s *Store) Exists(source string, sensitive bool) bool {
	_, err := os.Stat(s.Path(source, sensitive))
	return err == nil
}

// Write writes data to the store path for source, marking it encrypted
// when sensitive. Sensitive files are written with permission 0600 and
// the data is expected to be already-encrypted bytes (callers encrypt
// before invoking Write). Plaintext files get 0644.
//
// All writes are atomic (temp file + rename) and the parent directory
// is created on demand.
func (s *Store) Write(source string, sensitive bool, data []byte) error {
	dst := s.Path(source, sensitive)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("creating store dir for %s: %w", source, err)
	}
	mode := os.FileMode(0o644)
	if sensitive {
		mode = 0o600
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".store-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing %s: %w", source, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp %s: %w", source, err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", source, err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("renaming %s into place: %w", source, err)
	}
	return nil
}

// Read returns the raw bytes of the store entry for source. For
// sensitive files this returns the encrypted ciphertext (callers must
// decrypt via crypto.Decrypt themselves, using the local identity).
func (s *Store) Read(source string, sensitive bool) ([]byte, error) {
	return os.ReadFile(s.Path(source, sensitive))
}

// ReadPlaintext returns the decrypted bytes of a store entry. For
// non-sensitive files this is identical to Read. For sensitive files
// the ciphertext is decrypted using the provided DecryptFn; nil
// decrypt is an error in that case.
func (s *Store) ReadPlaintext(source string, sensitive bool, decrypt crypto.DecryptFn) ([]byte, error) {
	raw, err := s.Read(source, sensitive)
	if err != nil {
		return nil, err
	}
	if !sensitive {
		return raw, nil
	}
	if decrypt == nil {
		return nil, errors.New("decryptor required for sensitive file")
	}
	return decrypt(raw)
}

// Remove deletes the store entry. It is a no-op if the file is missing.
func (s *Store) Remove(source string, sensitive bool) error {
	err := os.Remove(s.Path(source, sensitive))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Hash returns the sha256 hex digest of the bytes at the store path for
// source. Used by state.json to detect drift between machines.
func (s *Store) Hash(source string, sensitive bool) (string, error) {
	f, err := os.Open(s.Path(source, sensitive))
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashBytes is a small helper used by callers that already have bytes
// in memory and want to compare against a stored hash. It is exported
// so tests in other packages don't reimplement it.
func HashBytes(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// EncryptSensitive is a one-shot convenience used by `push` and by
// commands that import a local sensitive file into the store. It
// encrypts plaintext with recipient and writes it under the .age path.
func (s *Store) EncryptSensitive(source string, plaintext []byte, recipient crypto.Recipient) error {
	enc, err := crypto.Encrypt(plaintext, recipient)
	if err != nil {
		return err
	}
	return s.Write(source, true, enc)
}

// ImportFromTarget copies (or encrypts, if sensitive) the file at
// target into the store under source. Permissions on target are
// ignored; the caller chooses the store's permissions.
func (s *Store) ImportFromTarget(source, target string, sensitive bool, recipient crypto.Recipient) error {
	data, err := os.ReadFile(target)
	if err != nil {
		return fmt.Errorf("reading target %s: %w", target, err)
	}
	if sensitive {
		enc, err := crypto.Encrypt(data, recipient)
		if err != nil {
			return err
		}
		return s.Write(source, true, enc)
	}
	return s.Write(source, false, data)
}

// ExportToTarget writes a store entry out to the filesystem target. For
// sensitive files it decrypts using the provided DecryptFn; the resulting
// file is chmod 0600. For plaintext files it is copied verbatim with
// mode 0644 unless overridePerm is non-zero.
func (s *Store) ExportToTarget(source, target string, sensitive bool, decrypt crypto.DecryptFn, overridePerm os.FileMode) error {
	data, err := s.ReadPlaintext(source, sensitive, decrypt)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("creating target dir %s: %w", filepath.Dir(target), err)
	}
	mode := os.FileMode(0o644)
	if sensitive {
		mode = 0o600
	}
	if overridePerm != 0 {
		mode = overridePerm
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".target-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp target: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing target: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp target: %w", err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return fmt.Errorf("chmod target: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("renaming target into place: %w", err)
	}
	return nil
}

// List returns the names of files present in the store. Names are
// returned without the SensitiveSuffix and deduplicated, so a store
// containing ["bashrc", "ssh_config.age"] yields ["bashrc", "ssh_config"].
func (s *Store) List() ([]string, error) {
	var out []string
	err := filepath.Walk(s.Root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.Root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		rel = strings.TrimSuffix(rel, SensitiveSuffix)
		out = append(out, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking store: %w", err)
	}
	return out, nil
}

// IsSensitiveStored reports whether the store currently holds the
// encrypted form of source (i.e. file <source>.age exists).
func (s *Store) IsSensitiveStored(source string) bool {
	_, err := os.Stat(s.Path(source, true))
	return err == nil
}
