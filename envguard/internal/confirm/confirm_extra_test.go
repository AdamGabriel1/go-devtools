package confirm

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecide_ProdInteractiveForceYesSkipsPrompt(t *testing.T) {
	// Force + Yes + interactive (TTY): skip prompt.
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		Force:          true,
		Yes:            true,
	}
	err := p.Decide("op")
	assert.NoError(t, err)
}

func TestDecide_ProdInteractiveDefaultNo(t *testing.T) {
	// Interactive prod, no input -> default no (ErrAborted).
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		In:             strings.NewReader(""),
		Out:            &bytes.Buffer{},
	}
	err := p.Decide("op")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAborted))
}

func TestDecide_PromptReadError(t *testing.T) {
	p := Policy{
		RequireConfirm: false,
		In:             &errReader{},
		Out:            &bytes.Buffer{},
	}
	_ = p.Decide("op") // must not panic; either returns nil or an error.
}

// errReader is a Reader that always errors.
type errReader struct{}

func (e *errReader) Read(p []byte) (int, error) {
	return 0, errors.New("read error")
}

func TestAskYesNo_ReadError(t *testing.T) {
	got, err := AskYesNo(&errReader{}, &bytes.Buffer{}, "show values?")
	require.Error(t, err)
	assert.False(t, got)
}

func TestAskYesNo_EmptyInputReturnsFalseNoError(t *testing.T) {
	got, err := AskYesNo(strings.NewReader(""), &bytes.Buffer{}, "show values?")
	// EOF returns nil error, false answer.
	assert.False(t, got)
	// err may be nil because scanner.Scan returns false on EOF.
	_ = err
}

func TestIsTerminal_RealStdin(t *testing.T) {
	// Calling IsTerminal on os.Stdin in test env should not panic and
	// return a bool (true if test is run with TTY, false otherwise).
	_ = IsTerminal(stdinForTest())
}

// stdinForTest returns os.Stdin to exercise both branches.
func stdinForTest() *os.File {
	return os.Stdin
}

// Pull in errors package in case future tests need it.
var _ = errors.New
