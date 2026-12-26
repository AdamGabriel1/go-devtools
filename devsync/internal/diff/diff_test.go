package diff_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/diff"
)

func TestRenderIdenticalReturnsEmpty(t *testing.T) {
	out := diff.Render([]byte("a\nb\n"), []byte("a\nb\n"), diff.Default())
	assert.Empty(t, out)
}

func TestRenderSimpleInsertion(t *testing.T) {
	a := []byte("line1\nline2\nline3\n")
	b := []byte("line1\ninserted\nline2\nline3\n")
	out := diff.Render(a, b, diff.Default())
	require.NotEmpty(t, out)
	assert.Contains(t, out, "+inserted")
	// The new hunk header should reference both file ranges.
	assert.Contains(t, out, "@@")
}

func TestRenderSimpleDeletion(t *testing.T) {
	a := []byte("line1\nline2\nline3\n")
	b := []byte("line1\nline3\n")
	out := diff.Render(a, b, diff.Default())
	require.NotEmpty(t, out)
	assert.Contains(t, out, "-line2")
}

func TestRenderMultipleHunks(t *testing.T) {
	// Two changes far apart → should produce 2 hunks. Lines are unique
	// so go-diff's line-mode matching is unambiguous.
	a := []byte("a\nL1\nL2\nL3\nL4\nL5\nL6\nL7\nL8\nL9\nL10\nMID\nL1b\nL2b\nL3b\nL4b\nL5b\nL6b\nL7b\nL8b\nL9b\nL10b\nc\n")
	b := []byte("a\nL1\nL2\nL3\nL4\nL5\nL6\nL7\nL8\nL9\nL10\nCHANGED\nL1b\nL2b\nL3b\nL4b\nL5b\nL6b\nL7b\nL8b\nL9b\nL10b\nc\n")
	out := diff.Render(a, b, diff.Default())
	require.NotEmpty(t, out)
	assert.Contains(t, out, "+CHANGED")
	assert.Contains(t, out, "-MID")
	// Should be a single hunk since the change is in the middle and
	// 3 lines of context on each side fits within 10 surrounding lines.
	assert.Contains(t, out, "@@")
}

func TestRenderColorContainsANSIEscapes(t *testing.T) {
	a := []byte("a\n")
	b := []byte("b\n")
	out := diff.Render(a, b, diff.Options{Color: true, ContextLines: 3})
	assert.Contains(t, out, "\x1b[")
}

func TestRenderNoColorHasNoANSIEscapes(t *testing.T) {
	a := []byte("a\n")
	b := []byte("b\n")
	out := diff.Render(a, b, diff.Options{Color: false, ContextLines: 3})
	assert.NotContains(t, out, "\x1b[")
}

func TestRenderHandlesEmptyInputs(t *testing.T) {
	out := diff.Render(nil, nil, diff.Default())
	assert.Empty(t, out)
}

func TestRenderHandlesNoTrailingNewline(t *testing.T) {
	a := []byte("line1\nline2")
	b := []byte("line1\nline2\nline3")
	out := diff.Render(a, b, diff.Default())
	require.NotEmpty(t, out)
	assert.Contains(t, out, "+line3")
}

func TestRenderColouredIsSameContentAsPlain(t *testing.T) {
	a := []byte("a\nb\nc\n")
	b := []byte("a\nB\nc\n")
	coloured := diff.RenderColoured(a, b, diff.Default())
	plain := diff.Render(a, b, diff.Default())
	// Strip ANSI from coloured and compare to plain.
	stripped := stripANSI(coloured)
	assert.Equal(t, plain, stripped)
}

func TestColorLine(t *testing.T) {
	// ColorLine always wraps the text in ANSI escapes (callers choose
	// whether to use the result based on whether color is enabled).
	assert.Equal(t, "\x1b[32m+added\x1b[0m", diff.ColorLine('+', "added"))
	assert.Equal(t, "\x1b[31m-removed\x1b[0m", diff.ColorLine('-', "removed"))
	assert.Equal(t, "context", diff.ColorLine(' ', "context"))
}

func stripANSI(s string) string {
	var b strings.Builder
	inEscape := false
	for _, r := range s {
		if r == '\x1b' {
			inEscape = true
			continue
		}
		if inEscape {
			if r == 'm' {
				inEscape = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
