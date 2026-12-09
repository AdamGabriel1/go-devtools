// Package ui centralises terminal output: colours (with NO_COLOR /
// --no-color support), the four-state glyph set used across commands,
// and a small bubbletea-based picker for `profile use` without args.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

// UI is the entry point for all user-facing output. Construct one with
// New(out, err, opts) and pass it around; tests can substitute buffers
// for out/err and disable colour.
type UI struct {
	Out     io.Writer
	Err     io.Writer
	Color   bool
	Verbose bool
	DryRun  bool
	IsTTY   bool
	width   int
}

// Options is a small option struct so callers don't have to spell out
// every field. New() applies sensible defaults.
type Options struct {
	Color   bool
	Verbose bool
	DryRun  bool
}

// New constructs a UI writing to the given writers. It detects whether
// out is a TTY and respects NO_COLOR even when Color=true is requested.
// Tests can force color on by passing Color=true directly — they're
// responsible for stripping the TTY check via passing a *bytes.Buffer
// when they want to assert on the rendered string.
func New(out, err io.Writer, opts Options) *UI {
	isTTY := false
	if f, ok := out.(*os.File); ok {
		isTTY = term.IsTerminal(int(f.Fd()))
	}
	color := opts.Color
	if os.Getenv("NO_COLOR") != "" {
		color = false
	}
	width := 80
	if isTTY {
		if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
			width = w
		}
	}
	return &UI{
		Out: out, Err: err,
		Color: color, Verbose: opts.Verbose, DryRun: opts.DryRun,
		IsTTY: isTTY, width: width,
	}
}

// ANSI colour codes. Same palette as git for familiarity.
const (
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	cyan   = "\x1b[36m"
	dim    = "\x1b[2m"
	bold   = "\x1b[1m"
	reset  = "\x1b[0m"
)

// Glyphs are the four-state pictograms used across commands.
const (
	OK    = "✓"
	FAIL  = "✗"
	WARN  = "⚠"
	ARROW = "→"
	DIFF  = "∓"
	SYNC  = "⟳"
)

// Colorize wraps s in colour c if colour is enabled, otherwise returns
// s unchanged.
func (u *UI) Colorize(c, s string) string {
	if !u.Color {
		return s
	}
	return c + s + reset
}

// OK prints a green ✓ message.
func (u *UI) OK(format string, args ...any) {
	fmt.Fprintf(u.Out, "%s %s\n", u.Colorize(green, OK), fmt.Sprintf(format, args...))
}

// Warn prints a yellow ⚠ message.
func (u *UI) Warn(format string, args ...any) {
	fmt.Fprintf(u.Out, "%s %s\n", u.Colorize(yellow, WARN), fmt.Sprintf(format, args...))
}

// Fail prints a red ✗ message to stderr.
func (u *UI) Fail(format string, args ...any) {
	fmt.Fprintf(u.Err, "%s %s\n", u.Colorize(red, FAIL), fmt.Sprintf(format, args...))
}

// Arrow prints a → message — used for informational "next step" lines.
func (u *UI) Arrow(format string, args ...any) {
	fmt.Fprintf(u.Out, "%s %s\n", u.Colorize(cyan, ARROW), fmt.Sprintf(format, args...))
}

// Info prints a plain line, no glyph.
func (u *UI) Info(format string, args ...any) {
	fmt.Fprintf(u.Out, "%s\n", fmt.Sprintf(format, args...))
}

// Verbose prints only when Verbose is true.
func (u *UI) Verbosef(format string, args ...any) {
	if u.Verbose {
		fmt.Fprintf(u.Out, "%s %s\n", u.Colorize(dim, "›"), fmt.Sprintf(format, args...))
	}
}

// DryRunf prints a would-do line, only when DryRun is true.
func (u *UI) DryRunf(format string, args ...any) {
	if u.DryRun {
		fmt.Fprintf(u.Out, "%s %s\n", u.Colorize(yellow, "[dry-run]"), fmt.Sprintf(format, args...))
	}
}

// Confirm prints "prompt [y/N]" and reads a single line from stdin.
// Default is No (anything not in {y, Y, yes} returns false).
func (u *UI) Confirm(prompt string) (bool, error) {
	fmt.Fprintf(u.Out, "%s ", prompt)
	var resp string
	if _, err := fmt.Fscanln(os.Stdin, &resp); err != nil {
		// EOF or read error: default to "no" so non-interactive shells
		// don't accidentally confirm destructive operations.
		return false, nil
	}
	resp = strings.ToLower(strings.TrimSpace(resp))
	return resp == "y" || resp == "yes", nil
}

// Style is a small wrapper around lipgloss.Style so callers can build
// styled strings without importing lipgloss directly.
type Style = lipgloss.Style

// NewStyle returns a lipgloss style. When colour is disabled, applying
// it is a no-op (lipgloss honors NO_COLOR via os.Getenv).
func NewStyle() Style { return lipgloss.NewStyle() }

// PickPrompt runs the interactive profile picker. Returns the chosen
// profile name or an error. If only one option is given, returns it
// without showing the TUI.
func (u *UI) PickPrompt(options []string) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("no profiles available to pick from")
	}
	if len(options) == 1 {
		return options[0], nil
	}
	p := newPickerModel(options)
	prog := tea.NewProgram(p, tea.WithOutput(u.Err))
	final, err := prog.Run()
	if err != nil {
		return "", fmt.Errorf("running picker: %w", err)
	}
	m := final.(pickerModel)
	if m.cancelled {
		return "", fmt.Errorf("profile selection cancelled")
	}
	if m.choice == "" {
		return "", fmt.Errorf("no profile selected")
	}
	return m.choice, nil
}

// --- bubbletea picker ---

// PickerModel is the bubbletea model for the interactive profile picker.
// Exported so tests can drive its Update/View methods directly without
// going through tea.NewProgram (which requires a real TTY).
type PickerModel = pickerModel

// NewPickerModel returns a new picker model for the given options.
// Exported for testing.
func NewPickerModel(options []string) PickerModel { return newPickerModel(options) }

type pickerModel struct {
	options   []string
	cursor    int
	choice    string
	cancelled bool
}

func newPickerModel(options []string) pickerModel {
	return pickerModel{options: options}
}

func (m pickerModel) Init() tea.Cmd { return nil }

func (m pickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch keyMsg.String() {
	case "ctrl+c", "q", "esc":
		m.cancelled = true
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.options)-1 {
			m.cursor++
		}
	case "enter", " ":
		m.choice = m.options[m.cursor]
		return m, tea.Quit
	}
	return m, nil
}

func (m pickerModel) View() string {
	var b strings.Builder
	b.WriteString("Select a profile (↑/↓ to move, Enter to select, q to cancel):\n\n")
	for i, opt := range m.options {
		cursor := " "
		if i == m.cursor {
			cursor = ">"
		}
		// Highlight the selected entry.
		if i == m.cursor {
			b.WriteString(fmt.Sprintf(" %s [%s]\n", cursor, opt))
		} else {
			b.WriteString(fmt.Sprintf(" %s  %s \n", cursor, opt))
		}
	}
	return b.String()
}

// Cursor returns the current cursor position. Used by tests.
func (m pickerModel) Cursor() int { return m.cursor }

// Choice returns the user's selection (empty until Enter is pressed).
// Used by tests.
func (m pickerModel) Choice() string { return m.choice }

// Cancelled reports whether the user pressed q/Esc. Used by tests.
func (m pickerModel) Cancelled() bool { return m.cancelled }
