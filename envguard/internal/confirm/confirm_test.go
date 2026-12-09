package confirm

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecide_SafeEnvProceeds(t *testing.T) {
	// Non-require_confirm env always proceeds (no --yes needed).
	p := Policy{RequireConfirm: false}
	err := p.Decide("decrypt dev")
	assert.NoError(t, err)
}

func TestDecide_SafeEnvProceedsInCI(t *testing.T) {
	// Non-require_confirm env in CI (no TTY) still proceeds.
	p := Policy{
		RequireConfirm: false,
		NonInteractive: true,
	}
	err := p.Decide("exec dev")
	assert.NoError(t, err)
}

func TestDecide_ProdNonInteractiveWithoutForce(t *testing.T) {
	p := Policy{
		RequireConfirm: true,
		NonInteractive: true,
		Yes:            true,
	}
	err := p.Decide("decrypt prod")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNeedsForce))
}

func TestDecide_ProdNonInteractiveForceWithoutYes(t *testing.T) {
	// CI rule: prod needs BOTH --force and --yes (defense in depth).
	p := Policy{
		RequireConfirm: true,
		NonInteractive: true,
		Force:          true,
	}
	err := p.Decide("exec prod")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNeedsForce))
}

func TestDecide_ProdNonInteractiveWithForceAndYes(t *testing.T) {
	p := Policy{
		RequireConfirm: true,
		NonInteractive: true,
		Force:          true,
		Yes:            true,
	}
	err := p.Decide("exec prod")
	assert.NoError(t, err)
}

func TestDecide_ProdInteractivePromptYes(t *testing.T) {
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		In:             strings.NewReader("yes\n"),
		Out:            &bytes.Buffer{},
	}
	err := p.Decide("decrypt prod")
	assert.NoError(t, err)
}

func TestDecide_ProdInteractivePromptNo(t *testing.T) {
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		In:             strings.NewReader("n\n"),
		Out:            &bytes.Buffer{},
	}
	err := p.Decide("decrypt prod")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAborted))
}

func TestDecide_ProdInteractiveYesAloneNotEnough(t *testing.T) {
	// --yes without --force on prod (interactive): still prompts.
	// Spec: "--yes proibido para prod sem --force".
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		Yes:            true,
		In:             strings.NewReader("n\n"),
		Out:            &bytes.Buffer{},
	}
	err := p.Decide("decrypt prod")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAborted))
}

func TestDecide_ProdInteractiveForceSkipsPrompt(t *testing.T) {
	// --force on prod (interactive): proceed without prompt.
	p := Policy{
		RequireConfirm: true,
		NonInteractive: false,
		Force:          true,
	}
	err := p.Decide("decrypt prod")
	assert.NoError(t, err)
}

func TestDecide_CaseInsensitive(t *testing.T) {
	for _, ans := range []string{"Y", "YES", "y", "yes", "Yes"} {
		t.Run(ans, func(t *testing.T) {
			p := Policy{
				RequireConfirm: true,
				In:             strings.NewReader(ans + "\n"),
				Out:            &bytes.Buffer{},
			}
			err := p.Decide("op")
			assert.NoError(t, err)
		})
	}
}

func TestAskYesNo(t *testing.T) {
	got, err := AskYesNo(strings.NewReader("y\n"), &bytes.Buffer{}, "show values?")
	require.NoError(t, err)
	assert.True(t, got)

	got, err = AskYesNo(strings.NewReader("n\n"), &bytes.Buffer{}, "show values?")
	require.NoError(t, err)
	assert.False(t, got)
}

func TestIsTerminal_NonFile(t *testing.T) {
	assert.False(t, IsTerminal(nil))
}
