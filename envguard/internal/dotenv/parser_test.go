package dotenv

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_Basic(t *testing.T) {
	in := []byte("FOO=bar\nBAZ=qux\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "FOO", out[0].Key)
	assert.Equal(t, "bar", out[0].Value)
	assert.Equal(t, "BAZ", out[1].Key)
	assert.Equal(t, "qux", out[1].Value)
}

func TestParse_Comments(t *testing.T) {
	in := []byte("# top comment\nFOO=bar  # trailing\n# another\nBAZ=qux\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "bar", out[0].Value)
	assert.Equal(t, "qux", out[1].Value)
}

func TestParse_Export(t *testing.T) {
	in := []byte("export FOO=bar\nexport BAZ=qux\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.True(t, out[0].Exported)
	assert.Equal(t, "FOO", out[0].Key)
	assert.Equal(t, "bar", out[0].Value)
}

func TestParse_SingleQuotes(t *testing.T) {
	in := []byte(`FOO='hello world'
BAR='with "double" quotes'
`)
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "hello world", out[0].Value)
	assert.True(t, out[0].Quoted)
	assert.Equal(t, byte('\''), out[0].QuoteChar)
	assert.Equal(t, `with "double" quotes`, out[1].Value)
}

func TestParse_DoubleQuotes(t *testing.T) {
	in := []byte(`FOO="hello world"
TAB="\t"
NEWLINE="line1\nline2"
ESCAPE="a\\b"
`)
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 4)
	assert.Equal(t, "hello world", out[0].Value)
	assert.Equal(t, "\t", out[1].Value)
	assert.Equal(t, "line1\nline2", out[2].Value)
	assert.Equal(t, "a\\b", out[3].Value)
}

func TestParse_MultilineSingleQuote(t *testing.T) {
	in := []byte("PRIVATE_KEY='-----BEGIN KEY-----\nabc\ndef\n-----END KEY-----'\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "-----BEGIN KEY-----\nabc\ndef\n-----END KEY-----", out[0].Value)
}

func TestParse_MultilineDoubleQuote(t *testing.T) {
	in := []byte(`MULTI="line1
line2
line3"
`)
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "line1\nline2\nline3", out[0].Value)
}

func TestParse_EmptyKey(t *testing.T) {
	in := []byte("=nokey\n")
	_, err := Parse(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty key")
}

func TestParse_InvalidKey(t *testing.T) {
	cases := [][]byte{
		[]byte("123ABC=val\n"),
		[]byte("FOO-BAR=val\n"),
		[]byte("FOO BAR=val\n"),
	}
	for _, in := range cases {
		_, err := Parse(in)
		require.Error(t, err, "input: %q", in)
		assert.Contains(t, err.Error(), "invalid key")
	}
}

func TestParse_MissingEquals(t *testing.T) {
	_, err := Parse([]byte("FOOBAR\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing '='")
}

func TestParse_InlineCommentPreservesURL(t *testing.T) {
	// URL with `#` (no whitespace before) should NOT be stripped.
	in := []byte("URL=http://example.com/path#fragment\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "http://example.com/path#fragment", out[0].Value)
}

func TestParse_InlineCommentWhitespaceStripped(t *testing.T) {
	in := []byte("URL=http://example.com  # comment\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "http://example.com", out[0].Value)
}

func TestParse_TrailingDataAfterQuote(t *testing.T) {
	in := []byte(`FOO="bar" baz`)
	_, err := Parse(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "trailing data after quoted value")
}

func TestParse_UnterminatedQuote(t *testing.T) {
	in := []byte(`FOO="never closes`)
	_, err := Parse(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unterminated")
}

func TestParse_CRLF(t *testing.T) {
	in := []byte("FOO=bar\r\nBAZ=qux\r\n")
	out, err := Parse(in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "bar", out[0].Value)
	assert.Equal(t, "qux", out[1].Value)
}

func TestParse_KeySet(t *testing.T) {
	out, err := Parse([]byte("A=1\nB=2\nC=3\n"))
	require.NoError(t, err)
	ks := KeySet(out)
	_, okA := ks["A"]
	_, okB := ks["B"]
	_, okZ := ks["Z"]
	assert.True(t, okA)
	assert.True(t, okB)
	assert.False(t, okZ)
}

func TestParse_Lookup(t *testing.T) {
	out, err := Parse([]byte("A=1\nB=2\n"))
	require.NoError(t, err)
	v, ok := Lookup(out, "B")
	assert.True(t, ok)
	assert.Equal(t, "2", v)
	_, ok = Lookup(out, "Z")
	assert.False(t, ok)
}

// Golden file tests: parse a fixture, normalize via Encode, and compare to a
// `.golden` file in testdata/. Run `UPDATE_GOLDEN=1 go test ./...` to refresh.
func TestParse_GoldenFiles(t *testing.T) {
	fixtures, err := filepath.Glob(filepath.Join("testdata", "*.env"))
	require.NoError(t, err)
	require.NotEmpty(t, fixtures)
	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			in, err := os.ReadFile(fixture)
			require.NoError(t, err)
			out, err := Parse(in)
			require.NoError(t, err)
			got := Encode(out)
			goldenPath := fixture + ".golden"
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				require.NoError(t, os.WriteFile(goldenPath, got, 0o644))
				return
			}
			want, rerr := os.ReadFile(goldenPath)
			if os.IsNotExist(rerr) {
				// First run; create.
				require.NoError(t, os.WriteFile(goldenPath, got, 0o644))
				want = got
			} else {
				require.NoError(t, rerr)
			}
			if !bytes.Equal(want, got) {
				t.Errorf("golden mismatch for %s\n--- want ---\n%s\n--- got ---\n%s",
					fixture, want, got)
			}
		})
	}
}
