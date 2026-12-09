// Package crypto wraps filippo.io/age to provide the small surface used by
// envguard: key generation, recipient parsing, encrypt/decrypt (armored) and
// short fingerprints for display.
//
// Security notes (recorded as in-code decisions, see docs/threat-model.md):
//   - age is the only supported crypto primitive. No GPG/PGP.
//   - The encrypted file format is the age armored format
//     (`-----BEGIN AGE ENCRYPTED FILE-----`). This is intentional: armored
//     text plays well with git diff and merges.
//   - The decrypted payload is the original .env bytes verbatim. The header
//     of envguard (env name, timestamp) is kept OUT of the ciphertext and
//     tracked in config.yaml only. This means round-trip is byte-identical.
//   - The private key (envguard.key) is on disk at 0600 and never written
//     to stdout, logs, or audit entries.
//   - Secrets in memory are best-effort zeroed via Wipe() before GC.
package crypto

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// ErrNoIdentityMatch is returned by Decrypt when none of the supplied
// identities can decrypt the ciphertext. This is a hard crypto failure and
// maps to exit code 3.
var ErrNoIdentityMatch = errors.New("no age identity matched the ciphertext")

// ErrCorruptedCiphertext indicates malformed input (bad armor, truncated).
var ErrCorruptedCiphertext = errors.New("ciphertext is corrupted or not armored age")

// Identity wraps age.X25519Identity with a friendly comment field. The
// underlying private key string is NEVER logged.
type Identity struct {
	inner *age.X25519Identity
	// Comment is an optional human label (e.g. "alice@laptop"). It is the
	// only thing that may appear in user-facing output. It is NOT stored in
	// the encrypted file.
	Comment string
}

// Recipient is a parsed age public key (the only thing needed to encrypt).
type Recipient struct {
	inner   *age.X25519Recipient
	Comment string
}

// String returns the canonical `age1...` public key string.
func (r *Recipient) String() string {
	if r == nil || r.inner == nil {
		return ""
	}
	return r.inner.String()
}

// String returns the canonical `AGE-SECRET-KEY-1...` private key string.
//
// SECURITY: callers MUST NOT log this. It is exposed only because envguard
// needs to write it to envguard.key (0600) during `init` and `rotate`.
func (i *Identity) String() string {
	if i == nil || i.inner == nil {
		return ""
	}
	return i.inner.String()
}

// Recipient returns the public recipient corresponding to this identity.
func (i *Identity) Recipient() *Recipient {
	if i == nil || i.inner == nil {
		return nil
	}
	return &Recipient{inner: i.inner.Recipient(), Comment: i.Comment}
}

// GenerateIdentity generates a new X25519 age identity (the algorithm is
// Curve25519; randomness comes from crypto/rand inside age).
func GenerateIdentity(comment string) (*Identity, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, fmt.Errorf("generate age identity: %w", err)
	}
	return &Identity{inner: id, Comment: comment}, nil
}

// ParseIdentity parses an `AGE-SECRET-KEY-1...` string. The comment is
// metadata only; it is NOT encoded in the string.
func ParseIdentity(s, comment string) (*Identity, error) {
	id, err := age.ParseX25519Identity(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("parse age identity: %w", err)
	}
	return &Identity{inner: id, Comment: comment}, nil
}

// ParseRecipient parses an `age1...` string.
func ParseRecipient(s, comment string) (*Recipient, error) {
	r, err := age.ParseX25519Recipient(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("parse age recipient: %w", err)
	}
	return &Recipient{inner: r, Comment: comment}, nil
}

// Fingerprint returns a short identifier for a recipient. We use the first
// 4 and last 4 chars of the public key string, lowercased. This is NOT a
// cryptographic fingerprint — it exists only to give humans something to
// eyeball in `key list` output. age keys are self-authenticating.
func (r *Recipient) Fingerprint() string {
	s := r.String()
	if len(s) < 12 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}

// Encrypt armored-encrypts plaintext for ALL recipients. Returns the
// ciphertext as a byte slice (no transformation of plaintext happens).
//
// If recipients is empty, the function returns an error: encrypting without
// recipients would produce an unrecoverable file.
func Encrypt(plaintext []byte, recipients ...*Recipient) ([]byte, error) {
	if len(recipients) == 0 {
		return nil, errors.New("encrypt: at least one recipient is required")
	}
	ageRecipients := make([]age.Recipient, 0, len(recipients))
	for _, r := range recipients {
		if r == nil || r.inner == nil {
			return nil, errors.New("encrypt: nil recipient")
		}
		ageRecipients = append(ageRecipients, r.inner)
	}
	var buf bytes.Buffer
	// Armored writer wraps the age encrypt writer. The order matters:
	// armor -> age.Encrypt -> writes. We close in reverse.
	aw := armor.NewWriter(&buf)
	ew, err := age.Encrypt(aw, ageRecipients...)
	if err != nil {
		return nil, fmt.Errorf("age encrypt: %w", err)
	}
	if _, err := ew.Write(plaintext); err != nil {
		_ = ew.Close()
		return nil, fmt.Errorf("age write: %w", err)
	}
	if err := ew.Close(); err != nil {
		return nil, fmt.Errorf("age close: %w", err)
	}
	if err := aw.Close(); err != nil {
		return nil, fmt.Errorf("armor close: %w", err)
	}
	return buf.Bytes(), nil
}

// Decrypt armored-decrypts ciphertext using one of the provided identities.
// Returns the plaintext bytes verbatim (no header / metadata).
//
// If none of the identities can decrypt the ciphertext, returns
// ErrNoIdentityMatch. If the input is not valid armored age, returns
// ErrCorruptedCiphertext.
func Decrypt(ciphertext []byte, identities ...*Identity) ([]byte, error) {
	if len(identities) == 0 {
		return nil, errors.New("decrypt: at least one identity is required")
	}
	ageIdentities := make([]age.Identity, 0, len(identities))
	for _, id := range identities {
		if id == nil || id.inner == nil {
			return nil, errors.New("decrypt: nil identity")
		}
		ageIdentities = append(ageIdentities, id.inner)
	}
	ar := armor.NewReader(bytes.NewReader(ciphertext))
	r, err := age.Decrypt(ar, ageIdentities...)
	if err != nil {
		// age returns *NoIdentityMatchError when no identity matched.
		var nim *age.NoIdentityMatchError
		if errors.As(err, &nim) {
			return nil, ErrNoIdentityMatch
		}
		// Heuristic: if the error message hints at armor, treat as corrupted.
		msg := err.Error()
		if strings.Contains(msg, "armor") || strings.Contains(msg, "invalid") || strings.Contains(msg, "EOF") {
			return nil, fmt.Errorf("%w: %v", ErrCorruptedCiphertext, err)
		}
		return nil, fmt.Errorf("age decrypt: %w", err)
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		return nil, fmt.Errorf("age read: %w", err)
	}
	return buf.Bytes(), nil
}

// IsArmored returns true if the bytes look like an armored age file. We use
// this to give friendlier errors when a user passes a plain (non-armored)
// age file or random bytes.
func IsArmored(b []byte) bool {
	// Use the standard armor begin marker.
	return bytes.HasPrefix(bytes.TrimLeft(b, " \t\r\n"), []byte("-----BEGIN AGE ENCRYPTED FILE-----"))
}

// Wipe best-effort zeroes a byte slice. Go does not guarantee the memory is
// not copied by the GC, but for short-lived secrets this reduces the chance
// of secret leakage in core dumps or heap inspection. Callers should pass
// the decrypted .env bytes after use (e.g. after exec.Cmd.Wait).
func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
