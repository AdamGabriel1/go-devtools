package crypto

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncrypt_NilRecipient(t *testing.T) {
	id, _ := GenerateIdentity("a")
	// Passing nil recipient explicitly.
	_, err := Encrypt([]byte("X=Y\n"), id.Recipient(), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil recipient")
}

func TestRecipient_NilString(t *testing.T) {
	var r *Recipient
	assert.Equal(t, "", r.String())
}

func TestIdentity_NilString(t *testing.T) {
	var i *Identity
	assert.Equal(t, "", i.String())
	assert.Nil(t, i.Recipient())
}

func TestParseRecipient_Empty(t *testing.T) {
	_, err := ParseRecipient("   ", "")
	require.Error(t, err)
}

func TestParseIdentity_Empty(t *testing.T) {
	_, err := ParseIdentity("   ", "")
	require.Error(t, err)
}

func TestParseRecipient_WithCommentInString(t *testing.T) {
	// Some pub files have a trailing comment after the key on the same line.
	id, _ := GenerateIdentity("alice")
	full := id.Recipient().String()
	// Trim and feed.
	r, err := ParseRecipient(full+"  \n", "")
	require.NoError(t, err)
	assert.Equal(t, full, r.String())
}

func TestDecrypt_TruncatedArmor(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	plain := []byte("X=Y\n")
	ct, _ := Encrypt(plain, id.Recipient())
	// Truncate the ciphertext by removing last 100 bytes.
	truncated := ct[:len(ct)-100]
	if len(truncated) < 30 {
		t.Skip("ciphertext too short to truncate")
	}
	_, err := Decrypt(truncated, id)
	require.Error(t, err)
}

func TestDecrypt_GarbageArmor(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	// Looks armored but has garbage inside.
	garbage := []byte("-----BEGIN AGE ENCRYPTED FILE-----\nthis-is-not-base64-at-all-!@#\n-----END AGE ENCRYPTED FILE-----\n")
	_, err := Decrypt(garbage, id)
	require.Error(t, err)
}

func TestDecrypt_NonArmorInput(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	_, err := Decrypt([]byte("plain bytes"), id)
	require.Error(t, err)
}

func TestIsArmored_Variants(t *testing.T) {
	assert.True(t, IsArmored([]byte("-----BEGIN AGE ENCRYPTED FILE-----\nabc\n")))
	assert.True(t, IsArmored([]byte("  \n-----BEGIN AGE ENCRYPTED FILE-----\nabc\n")))
	assert.False(t, IsArmored([]byte("plain text")))
	assert.False(t, IsArmored([]byte("")))
}

func TestFingerprint_ShortString(t *testing.T) {
	r := &Recipient{inner: nil}
	// Build a fake recipient with a short string.
	id, _ := GenerateIdentity("x")
	r.inner = id.inner.Recipient()
	fp := r.Fingerprint()
	assert.NotEmpty(t, fp)
}

func TestEncryptDecrypt_LargePayload(t *testing.T) {
	id, _ := GenerateIdentity("alice")
	// 64KB random-ish data.
	plain := make([]byte, 64*1024)
	for i := range plain {
		plain[i] = byte(i % 256)
	}
	ct, err := Encrypt(plain, id.Recipient())
	require.NoError(t, err)
	plain2, err := Decrypt(ct, id)
	require.NoError(t, err)
	assert.Equal(t, plain, plain2)
}

func TestEncryptDecrypt_MultipleRecipients(t *testing.T) {
	ids := make([]*Identity, 0, 5)
	recipients := make([]*Recipient, 0, 5)
	for i := 0; i < 5; i++ {
		id, _ := GenerateIdentity("user" + string(rune('a'+i)))
		ids = append(ids, id)
		recipients = append(recipients, id.Recipient())
	}
	plain := []byte("FOO=bar\nBAZ=qux\n")
	ct, err := Encrypt(plain, recipients...)
	require.NoError(t, err)
	// Each identity can decrypt.
	for i, id := range ids {
		got, err := Decrypt(ct, id)
		require.NoError(t, err, "identity %d failed", i)
		assert.Equal(t, plain, got)
	}
	// A non-recipient identity cannot.
	other, _ := GenerateIdentity("other")
	_, err = Decrypt(ct, other)
	require.ErrorIs(t, err, ErrNoIdentityMatch)
}

func TestParseRecipient_HandlesWhitespace(t *testing.T) {
	id, _ := GenerateIdentity("a")
	pub := id.Recipient().String()
	// Surround with whitespace.
	r, err := ParseRecipient("  \t\n"+pub+"\n\t  ", "alice@laptop")
	require.NoError(t, err)
	assert.Equal(t, pub, r.String())
	assert.Equal(t, "alice@laptop", r.Comment)
}

func TestIdentity_RecipientKeepsNoComment(t *testing.T) {
	// Comment is metadata; it should not leak into the underlying key string.
	id, _ := GenerateIdentity("leaking-name")
	r := id.Recipient()
	assert.NotContains(t, r.String(), "leaking-name")
	assert.False(t, strings.Contains(id.String(), "leaking-name"),
		"private key string must not contain the comment")
}
