package crypto_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/crypto"
)

func TestGenerateKeyProducesValidPair(t *testing.T) {
	kp, err := crypto.GenerateKey()
	require.NoError(t, err)
	require.NotNil(t, kp.Identity)
	assert.True(t, strings.HasPrefix(kp.Public, "age1"), "recipient should start with age1, got %q", kp.Public)
	assert.True(t, strings.HasPrefix(kp.Secret, "AGE-SECRET-KEY-1"), "secret should start with AGE-SECRET-KEY-1, got %q", kp.Secret)

	// The recipient derived from the identity must match Public.
	assert.Equal(t, kp.Public, kp.Identity.Recipient().String())
}

func TestWriteAndLoadIdentityRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys", "age.key")

	kp, err := crypto.GenerateKey()
	require.NoError(t, err)
	require.NoError(t, crypto.WriteIdentity(path, kp))

	// File mode must be 0600.
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Header should include the public key.
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), kp.Public)
	assert.Contains(t, string(data), kp.Secret)

	// LoadIdentity must reproduce the same secret.
	loaded, err := crypto.LoadIdentity(path)
	require.NoError(t, err)
	assert.Equal(t, kp.Secret, loaded.String())
}

func TestLoadIdentityMissingFile(t *testing.T) {
	_, err := crypto.LoadIdentity(filepath.Join(t.TempDir(), "missing.key"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestLoadIdentityNoSecretLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "age.key")
	require.NoError(t, os.WriteFile(path, []byte("# just a comment\n"), 0o600))
	_, err := crypto.LoadIdentity(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no AGE-SECRET-KEY")
}

func TestEncryptDecryptRoundtrip(t *testing.T) {
	kp, err := crypto.GenerateKey()
	require.NoError(t, err)
	plaintext := []byte("# my bashrc\nexport PATH=/usr/local/bin:$PATH\n")
	ct, err := crypto.Encrypt(plaintext, kp.Recipient())
	require.NoError(t, err)
	// Ciphertext must be armored (starts with "-----BEGIN AGE ENCRYPTED FILE-----").
	assert.Contains(t, string(ct), "AGE ENCRYPTED FILE")
	// And must not contain plaintext.
	assert.NotContains(t, string(ct), "PATH=/usr/local/bin")

	pt, err := crypto.Decrypt(ct, kp.Identity)
	require.NoError(t, err)
	assert.Equal(t, plaintext, pt)
}

func TestDecryptWithWrongIdentityFails(t *testing.T) {
	kp1, _ := crypto.GenerateKey()
	kp2, _ := crypto.GenerateKey()
	ct, err := crypto.Encrypt([]byte("secret"), kp1.Recipient())
	require.NoError(t, err)
	_, err = crypto.Decrypt(ct, kp2.Identity)
	require.Error(t, err)
}

func TestEncryptNilRecipient(t *testing.T) {
	_, err := crypto.Encrypt([]byte("x"), nil)
	require.Error(t, err)
}

func TestLoadRecipient(t *testing.T) {
	kp, _ := crypto.GenerateKey()
	r, err := crypto.LoadRecipient(kp.Public)
	require.NoError(t, err)
	assert.NotNil(t, r)

	_, err = crypto.LoadRecipient("not-a-key")
	require.Error(t, err)
}

func TestEncryptFileAndDecryptFile(t *testing.T) {
	dir := t.TempDir()
	srcPlain := filepath.Join(dir, "plain.txt")
	srcEnc := filepath.Join(dir, "plain.age")
	dstPlain := filepath.Join(dir, "plain.dec.txt")
	plaintext := []byte("line1\nline2\nsecret token: abc123\n")
	require.NoError(t, os.WriteFile(srcPlain, plaintext, 0o600))

	kp, _ := crypto.GenerateKey()
	require.NoError(t, crypto.EncryptFile(srcPlain, srcEnc, kp.Recipient()))
	// Ciphertext file must be 0600.
	info, err := os.Stat(srcEnc)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	// And different from plaintext.
	ct, _ := os.ReadFile(srcEnc)
	assert.NotEqual(t, plaintext, ct)

	require.NoError(t, crypto.DecryptFile(srcEnc, dstPlain, kp.Identity))
	pt, err := os.ReadFile(dstPlain)
	require.NoError(t, err)
	assert.Equal(t, plaintext, pt)
	// Decrypted file mode must be 0600.
	info, err = os.Stat(dstPlain)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestExtractRecipientFromIdentityFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "age.key")
	kp, _ := crypto.GenerateKey()
	require.NoError(t, crypto.WriteIdentity(path, kp))

	pub, err := crypto.ExtractRecipientFromIdentityFile(path)
	require.NoError(t, err)
	assert.Equal(t, kp.Public, pub)
}
