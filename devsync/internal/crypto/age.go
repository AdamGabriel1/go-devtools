// Package crypto wraps the age library (filippo.io/age) for devsync's
// two use cases:
//
//   - GenerateKey: produce an X25519 identity + matching recipient at
//     `devsync init` time and persist the identity at 0600.
//   - Encrypt/Decrypt: stream-based, ASCII-armored so sensitive files
//     can survive git's line-ending normalisation and remain diffable.
//
// The wrapper deliberately does NOT support passphrase-based encryption
// (ScryptRecipient) so that a machine with the right identity file can
// always decrypt without prompting. Passphrase mode is a separate
// deployment story.
package crypto

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// Recipient is the age Recipient interface, re-exported so callers don't
// have to import age directly.
type Recipient = age.Recipient

// Identity is the age Identity interface, re-exported for the same
// reason.
type Identity = age.Identity

// DecryptFn is the signature of a function that decrypts ciphertext
// bytes (armored) into plaintext. It is used by the store package to
// avoid a hard import cycle between store and crypto — store takes a
// DecryptFn and crypto supplies it.
type DecryptFn func(ciphertext []byte) ([]byte, error)

// IdentityFileFormat is the textual format of an age identity file as
// written by age-keygen: a header comment, then the AGE-SECRET-KEY-...
// line, then a trailing newline. We replicate it here so callers don't
// have to.
const identityHeader = "# created: devsync\n# public key: %s\n"

// KeyPair bundles a freshly generated identity and its public recipient
// form, plus the rendered strings suitable for storage on disk.
type KeyPair struct {
	Identity *age.X25519Identity
	Public   string // "age1..."
	Secret   string // "AGE-SECRET-KEY-..."
}

// Recipient returns the public recipient associated with the identity,
// re-typed as the age.Recipient interface so callers can use it
// directly with Encrypt.
func (kp *KeyPair) Recipient() age.Recipient { return kp.Identity.Recipient() }

// GenerateKey returns a new random X25519 key pair. It does not write
// to disk; use WriteIdentity for that.
func GenerateKey() (*KeyPair, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, fmt.Errorf("generating x25519 identity: %w", err)
	}
	return &KeyPair{
		Identity: id,
		Public:   id.Recipient().String(),
		Secret:   id.String(),
	}, nil
}

// WriteIdentity persists the age identity at path with permission 0600.
// The accompanying public recipient string is written as a comment so
// operators can grep for it.
func WriteIdentity(path string, kp *KeyPair) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating keys dir: %w", err)
	}
	body := fmt.Sprintf(identityHeader, kp.Public) + kp.Secret + "\n"
	tmp, err := os.CreateTemp(filepath.Dir(path), ".age-key-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp identity file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.WriteString(tmp, body); err != nil {
		tmp.Close()
		return fmt.Errorf("writing identity: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp identity: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod identity: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("renaming identity into place: %w", err)
	}
	return nil
}

// LoadIdentity reads an age identity file (one AGE-SECRET-KEY-1... line,
// possibly with comment lines starting with "#") and returns the parsed
// identity. It errors out if the file is missing or does not contain a
// recognizable identity line.
func LoadIdentity(path string) (*age.X25519Identity, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("identity file %s not found — run `devsync init` first", path)
		}
		return nil, fmt.Errorf("reading identity file %s: %w", path, err)
	}
	secret, err := findSecretLine(data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	id, err := age.ParseX25519Identity(secret)
	if err != nil {
		return nil, fmt.Errorf("parsing identity in %s: %w", path, err)
	}
	return id, nil
}

func findSecretLine(data []byte) (string, error) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "AGE-SECRET-KEY-") {
			return line, nil
		}
	}
	return "", errors.New("no AGE-SECRET-KEY- line found")
}

// LoadRecipient parses a public recipient string ("age1...") and returns
// it as an age Recipient suitable for Encrypt.
func LoadRecipient(s string) (age.Recipient, error) {
	r, err := age.ParseX25519Recipient(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("parsing recipient %q: %w", s, err)
	}
	return r, nil
}

// Encrypt encrypts plaintext for recipient and returns ASCII-armored
// ciphertext. Armor keeps the file text-friendly for git diffs.
func Encrypt(plaintext []byte, recipient age.Recipient) ([]byte, error) {
	if recipient == nil {
		return nil, errors.New("recipient is nil")
	}
	var buf bytes.Buffer
	aw := armor.NewWriter(&buf)
	w, err := age.Encrypt(aw, recipient)
	if err != nil {
		return nil, fmt.Errorf("opening age encrypt writer: %w", err)
	}
	if _, err := w.Write(plaintext); err != nil {
		w.Close()
		return nil, fmt.Errorf("writing ciphertext: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("closing age encrypt writer: %w", err)
	}
	if err := aw.Close(); err != nil {
		return nil, fmt.Errorf("closing armor writer: %w", err)
	}
	return buf.Bytes(), nil
}

// Decrypt reverses Encrypt: it expects armored ciphertext and produces
// the original plaintext. The identity must be the one matching the
// recipient used at encryption time.
func Decrypt(ciphertext []byte, identity age.Identity) ([]byte, error) {
	if identity == nil {
		return nil, errors.New("identity is nil")
	}
	ar := armor.NewReader(bytes.NewReader(ciphertext))
	r, err := age.Decrypt(ar, identity)
	if err != nil {
		return nil, fmt.Errorf("opening age decrypt reader: %w", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading plaintext: %w", err)
	}
	return out, nil
}

// EncryptFile is the file-system convenience: it reads inPath, encrypts
// it, and writes the armored ciphertext to outPath (mode 0600).
func EncryptFile(inPath, outPath string, recipient age.Recipient) error {
	plaintext, err := os.ReadFile(inPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", inPath, err)
	}
	ciphertext, err := Encrypt(plaintext, recipient)
	if err != nil {
		return err
	}
	return writeFile0600(outPath, ciphertext)
}

// DecryptFile reads armored ciphertext from inPath, decrypts it using
// identity, and writes the plaintext to outPath (mode 0600).
func DecryptFile(inPath, outPath string, identity age.Identity) error {
	ciphertext, err := os.ReadFile(inPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", inPath, err)
	}
	plaintext, err := Decrypt(ciphertext, identity)
	if err != nil {
		return err
	}
	return writeFile0600(outPath, plaintext)
}

// writeFile0600 writes data to path atomically (temp + rename) with
// permission 0600. Atomic writes matter here because the decrypted
// plaintext is by definition sensitive.
func writeFile0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("renaming into place: %w", err)
	}
	return nil
}

// ExtractRecipientFromIdentityFile is a convenience used at `init` time
// to populate config.yaml's age.recipient without keeping the secret
// material in memory beyond the necessary parse.
func ExtractRecipientFromIdentityFile(path string) (string, error) {
	id, err := LoadIdentity(path)
	if err != nil {
		return "", err
	}
	return id.Recipient().String(), nil
}
