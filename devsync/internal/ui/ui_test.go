package ui_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/ui"
)

// teaKeyMsg constructs a synthetic bubbletea KeyMsg from a key name
// string (e.g. "down", "enter", "q"). Used by tests to drive the
// pickerModel without a real TTY.
func teaKeyMsg(key string) tea.KeyMsg {
	switch key {
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	default:
		// Regular rune key (e.g. "q", "j", "k").
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	}
}

func newTestUI(opts ui.Options) (*ui.UI, *bytes.Buffer, *bytes.Buffer) {
	out := &bytes.Buffer{}
	err := &bytes.Buffer{}
	return ui.New(out, err, opts), out, err
}

func TestOKPrintsCheckmark(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false})
	u.OK("hello %s", "world")
	got := out.String()
	assert.Contains(t, got, "✓")
	assert.Contains(t, got, "hello world")
}

func TestWarnPrintsWarningGlyph(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false})
	u.Warn("be careful")
	got := out.String()
	assert.Contains(t, got, "⚠")
	assert.Contains(t, got, "be careful")
}

func TestFailWritesToStderr(t *testing.T) {
	u, _, err := newTestUI(ui.Options{Color: false})
	u.Fail("oops")
	got := err.String()
	assert.Contains(t, got, "✗")
	assert.Contains(t, got, "oops")
}

func TestArrowPrintsArrowGlyph(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false})
	u.Arrow("next step")
	assert.Contains(t, out.String(), "→")
	assert.Contains(t, out.String(), "next step")
}

func TestVerboseOnlyWhenEnabled(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false, Verbose: false})
	u.Verbosef("hidden")
	assert.Empty(t, out.String())

	u2, out2, _ := newTestUI(ui.Options{Color: false, Verbose: true})
	u2.Verbosef("shown")
	assert.Contains(t, out2.String(), "shown")
}

func TestDryRunOnlyWhenEnabled(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false, DryRun: false})
	u.DryRunf("hidden")
	assert.Empty(t, out.String())

	u2, out2, _ := newTestUI(ui.Options{Color: false, DryRun: true})
	u2.DryRunf("would do x")
	assert.Contains(t, out2.String(), "[dry-run]")
	assert.Contains(t, out2.String(), "would do x")
}

func TestColorizeDisabled(t *testing.T) {
	u, _, _ := newTestUI(ui.Options{Color: false})
	got := u.Colorize("\x1b[31m", "hello")
	assert.Equal(t, "hello", got)
}

func TestColorizeEnabled(t *testing.T) {
	// Explicitly unset NO_COLOR in case the test environment sets it
	// globally (some sandboxes do).
	t.Setenv("NO_COLOR", "")
	u, _, _ := newTestUI(ui.Options{Color: true})
	got := u.Colorize("\x1b[31m", "hello")
	assert.Equal(t, "\x1b[31mhello\x1b[0m", got)
}

func TestNOCOLORDisablesColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	out := &bytes.Buffer{}
	u := ui.New(out, &bytes.Buffer{}, ui.Options{Color: true})
	assert.False(t, u.Color, "Color should be disabled when NO_COLOR is set")
}

func TestNonTTYIsDetected(t *testing.T) {
	// Out is a *bytes.Buffer, not a *os.File, so IsTTY should be false.
	// Color is honored as-is when explicitly requested (the caller is
	// responsible for deciding). Tests can pass Color:true to render
	// colored output to a buffer.
	t.Setenv("NO_COLOR", "")
	u, _, _ := newTestUI(ui.Options{Color: true})
	assert.False(t, u.IsTTY)
	// But Color is still honored.
	assert.True(t, u.Color)
}

func TestPickPromptEmptyOptions(t *testing.T) {
	u, _, _ := newTestUI(ui.Options{Color: false})
	_, err := u.PickPrompt(nil)
	require.Error(t, err)
}

func TestPickPromptSingleOption(t *testing.T) {
	u, _, _ := newTestUI(ui.Options{Color: false})
	got, err := u.PickPrompt([]string{"only"})
	require.NoError(t, err)
	assert.Equal(t, "only", got)
}

func TestGlyphsAreSet(t *testing.T) {
	// Sanity-check the glyph constants so we don't accidentally ship
	// broken unicode.
	assert.Equal(t, "✓", ui.OK)
	assert.Equal(t, "✗", ui.FAIL)
	assert.Equal(t, "⚠", ui.WARN)
	assert.Equal(t, "→", ui.ARROW)
}

func TestInfoPrintsPlainLine(t *testing.T) {
	u, out, _ := newTestUI(ui.Options{Color: false})
	u.Info("plain %s", "text")
	got := strings.TrimSpace(out.String())
	assert.Equal(t, "plain text", got)
}

func TestNewWithRealFileOutIsTTY(t *testing.T) {
	// Just verify we can construct a UI from /dev/null (not a TTY).
	f, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer f.Close()
	u := ui.New(f, os.Stderr, ui.Options{Color: false})
	assert.False(t, u.IsTTY)
}

// TestPickerModelDirectUpdate exercises the bubbletea pickerModel logic
// without going through tea.NewProgram (which needs a real TTY). We
// drive Update() with synthetic KeyMsgs and check state transitions.
func TestPickerModelDirectUpdate(t *testing.T) {
	m := ui.NewPickerModel([]string{"alpha", "beta", "gamma"})
	assert.Equal(t, "", m.Choice())

	// Down arrow moves cursor.
	m2, _ := m.Update(teaKeyMsg("down"))
	assert.Equal(t, 1, m2.(ui.PickerModel).Cursor())

	// Down again moves to 2.
	m3, _ := m2.Update(teaKeyMsg("down"))
	assert.Equal(t, 2, m3.(ui.PickerModel).Cursor())

	// Down at the end stays at last index.
	m4, _ := m3.Update(teaKeyMsg("down"))
	assert.Equal(t, 2, m4.(ui.PickerModel).Cursor())

	// Up moves back.
	m5, _ := m4.Update(teaKeyMsg("up"))
	assert.Equal(t, 1, m5.(ui.PickerModel).Cursor())

	// Enter selects.
	m6, cmd := m5.Update(teaKeyMsg("enter"))
	assert.Equal(t, "beta", m6.(ui.PickerModel).Choice())
	assert.NotNil(t, cmd) // quit command

	// 'q' cancels.
	m7, _ := m.Update(teaKeyMsg("q"))
	assert.True(t, m7.(ui.PickerModel).Cancelled())

	// 'esc' also cancels.
	m8, _ := m.Update(teaKeyMsg("esc"))
	assert.True(t, m8.(ui.PickerModel).Cancelled())
}

func TestPickerModelViewInit(t *testing.T) {
	m := ui.NewPickerModel([]string{"x"})
	assert.Nil(t, m.Init())
	view := m.View()
	assert.Contains(t, view, "x")
	assert.Contains(t, view, "Select a profile")
}

func TestPickerModelViewHighlightsSelected(t *testing.T) {
	m := ui.NewPickerModel([]string{"a", "b", "c"})
	// Move cursor to index 1 ("b").
	m2, _ := m.Update(teaKeyMsg("down"))
	view := m2.View()
	// The selected entry should be marked with ">".
	assert.Contains(t, view, "> [b]")
}
