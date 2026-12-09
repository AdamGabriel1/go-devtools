package crypto

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentity_RoundTrip(t *testing.T) {
	id, err := GenerateIdentity("alice@laptop")
	require.NoError(t, err)
	require.NotNil(t, id)
	require.Equal(t, "alice@laptop", id.Comment)

	// Parse the private key back.
	id2, err := ParseIdentity(id.String(), "alice@laptop")
	require.NoError(t, err)
	require.Equal(t, id.String(), id2.String())

	// The recipient string must be the same for both identities.
	r1 := id.Recipient()
	r2 := id2.Recipient()
	assert.Equal(t, r1.String(), r2.String())
	assert.True(t, len(r1.String()) > 20, "recipient string too short: %q", r1.String())
}

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	id1, err := GenerateIdentity("alice")
	require.NoError(t, err)
	id2, err := GenerateIdentity("bob")
	require.NoError(t, err)

	plaintext := []byte("DATABASE_URL=postgres://localhost:5432/myapp\nAPI_KEY=sk_live_abc123\n")
	recipients := []*Recipient{id1.Recipient(), id2.Recipient()}

	ciphertext, err := Encrypt(plaintext, recipients...)
	require.NoError(t, err)
	require.NotEmpty(t, ciphertext)
	require.True(t, IsArmored(ciphertext), "ciphertext should be armored")
	require.NotContains(t, string(ciphertext), "sk_live", "values must not appear in ciphertext")

	// Either identity can decrypt.
	plain1, err := Decrypt(ciphertext, id1)
	require.NoError(t, err)
	require.Equal(t, plaintext, plain1, "round-trip must be byte-identical via id1")

	plain2, err := Decrypt(ciphertext, id2)
	require.NoError(t, err)
	require.Equal(t, plaintext, plain2, "round-trip must be byte-identical via id2")
}

func TestEncrypt_NoRecipients(t *testing.T) {
	_, err := Encrypt([]byte("X=Y\n"))
	require.Error(t, err)
}

func TestDecrypt_NoIdentity(t *testing.T) {
	_, err := Decrypt([]byte("X=Y\n"))
	require.Error(t, err)
}

func TestDecrypt_NoMatchingIdentity(t *testing.T) {
	id1, _ := GenerateIdentity("alice")
	id2, _ := GenerateIdentity("bob")
	plain := []byte("SECRET=foo\n")
	ct, err := Encrypt(plain, id1.Recipient())
	require.NoError(t, err)

	_, err = Decrypt(ct, id2)
	require.ErrorIs(t, err, ErrNoIdentityMatch)
}

func TestDecrypt_CorruptedCiphertext(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	// Random garbage.
	_, err := Decrypt([]byte("not armored at all"), id)
	require.Error(t, err)
}

func TestFingerprint(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	r := id.Recipient()
	fp := r.Fingerprint()
	require.NotEmpty(t, fp)
	assert.Contains(t, fp, "…")
}

func TestParseRecipient_Invalid(t *testing.T) {
	_, err := ParseRecipient("not-an-age-key", "")
	require.Error(t, err)
}

func TestParseIdentity_Invalid(t *testing.T) {
	_, err := ParseIdentity("AGE-SECRET-KEY-not-valid", "")
	require.Error(t, err)
}

func TestWipe(t *testing.T) {
	b := []byte("sensitive")
	Wipe(b)
	for _, c := range b {
		assert.Equal(t, byte(0), c)
	}
}

// Golden file round-trip: encrypt the dev.env fixture with a fixed identity
// and verify the encrypted file is parseable + decodes back byte-identical.
// We can't compare ciphertext bytes (age uses random file keys) but we can
// compare the decrypted output to the original.
func TestGolden_RoundTrip(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "dev.env"))
	require.NoError(t, err)
	id, err := GenerateIdentity("alice")
	require.NoError(t, err)
	ct, err := Encrypt(src, id.Recipient())
	require.NoError(t, err)
	require.True(t, IsArmored(ct))
	// Save .env.enc for inspection (golden test).
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		_ = os.WriteFile(filepath.Join("testdata", "dev.env.enc"), ct, 0o644)
	}
	plain, err := Decrypt(ct, id)
	require.NoError(t, err)
	if !bytes.Equal(plain, src) {
		t.Fatalf("round-trip mismatch: want %q got %q", src, plain)
	}
}
