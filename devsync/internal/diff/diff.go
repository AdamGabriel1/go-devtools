// Package diff renders unified diffs between two byte buffers and
// optionally colourises them for terminal output.
//
// The underlying diff engine is github.com/sergi/go-diff/diffmatchpatch,
// which produces a fine-grained edit script. We post-process it into the
// familiar unified-diff form (with @@ hunk headers) so users see what
// they expect from `git diff`.
package diff

import (
	"fmt"
	"strings"

	"github.com/sergi/go-diff/diffmatchpatch"
)

// Options controls diff rendering.
type Options struct {
	// ContextLines is the number of unchanged lines of context kept
	// around each hunk. Defaults to 3 (matching `git diff`).
	ContextLines int
	// Color enables ANSI colour output. Callers should respect NO_COLOR
	// and --no-color before enabling.
	Color bool
	// FromLabel / ToLabel appear in the @@ header lines.
	FromLabel string
	ToLabel   string
}

// Default returns a sane Options with 3 context lines and no colour.
func Default() Options { return Options{ContextLines: 3, Color: false} }

// ANSI colour codes used by the colourised renderer. They are the same
// ones git uses, so the output feels familiar.
const (
	cRed    = "\x1b[31m"
	cGreen  = "\x1b[32m"
	cCyan   = "\x1b[36m"
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cYellow = "\x1b[33m"
)

// Render produces a unified-diff string from a and b. Returns the empty
// string when the two buffers are identical.
func Render(a, b []byte, opts Options) string {
	if opts.ContextLines <= 0 {
		opts.ContextLines = 3
	}
	if string(a) == string(b) {
		return ""
	}

	diffs := lineDiff(string(a), string(b))
	hunks := buildHunks(diffs, opts.ContextLines)
	if len(hunks) == 0 {
		return ""
	}

	var out strings.Builder
	for _, h := range hunks {
		writeHunk(&out, h, opts)
	}
	return out.String()
}

// lineDiff computes a line-oriented diff between a and b. It uses the
// go-diff library's DiffMain on a custom encoding where each unique
// line is represented by a single Unicode codepoint (starting at
// 0x0001 to avoid the NUL terminator). This mirrors the original
// Python diff-match-patch's diff_lineToChars algorithm and avoids the
// Go port's bug where DiffLinesToChars returns comma-separated integer
// strings, which lets DiffMain produce sub-token edits that cross
// line boundaries.
func lineDiff(a, b string) []diffmatchpatch.Diff {
	aLines := splitLines(a)
	bLines := splitLines(b)

	// Build a unique-line table: every distinct line gets a single
	// codepoint starting at 1.
	lineTable := map[string]rune{}
	code := rune(1)
	encode := func(lines []string) []rune {
		out := make([]rune, len(lines))
		for i, l := range lines {
			r, ok := lineTable[l]
			if !ok {
				r = code
				lineTable[l] = r
				code++
			}
			out[i] = r
		}
		return out
	}
	aRunes := encode(aLines)
	bRunes := encode(bLines)

	// Reverse table for decoding.
	reverse := make([]string, len(lineTable)+1)
	for l, r := range lineTable {
		reverse[r] = l
	}

	dmp := diffmatchpatch.New()
	diffs := dmp.DiffMainRunes(aRunes, bRunes, false)

	// Decode: replace each diff's Text (a sequence of single-rune line
	// indices) with the joined original lines.
	out := make([]diffmatchpatch.Diff, 0, len(diffs))
	for _, d := range diffs {
		var b strings.Builder
		for _, r := range d.Text {
			if int(r) < len(reverse) {
				b.WriteString(reverse[r])
			}
		}
		out = append(out, diffmatchpatch.Diff{Type: d.Type, Text: b.String()})
	}
	return out
}

// splitLines splits s into lines, preserving the trailing newline of
// each line. The final line, if it doesn't end in a newline, is
// returned without one. This matches git's behaviour where the
// presence/absence of a trailing \n is significant.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	// Use strings.SplitAfter so each element retains its trailing \n.
	parts := strings.SplitAfter(s, "\n")
	// strings.SplitAfter always returns at least 1 element. If the
	// input ended in \n, the last element is "" and we drop it.
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// hunk is a single unified-diff hunk: a header (from/to line ranges) plus
// the lines to print.
type hunk struct {
	fromStart, fromLen int
	toStart, toLen     int
	lines              []line
}

type line struct {
	kind byte // ' ', '-', '+'
	text string
}

// buildHunks walks the diff edit script and groups consecutive changes
// with surrounding context into hunks. Multiple hunks are produced when
// changes are separated by more than 2*ContextLines of unchanged text.
func buildHunks(diffs []diffmatchpatch.Diff, context int) []hunk {
	// First, convert diffs into a flat sequence of (kind, text) lines.
	type el struct {
		kind byte
		text string
	}
	var flat []el
	for _, d := range diffs {
		lines := strings.Split(strings.TrimRight(d.Text, "\n"), "\n")
		kind := byte(' ')
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			kind = ' '
		case diffmatchpatch.DiffInsert:
			kind = '+'
		case diffmatchpatch.DiffDelete:
			kind = '-'
		}
		for _, l := range lines {
			flat = append(flat, el{kind: kind, text: l})
		}
	}

	var hunks []hunk
	var cur *hunk
	fromLine, toLine := 1, 1
	// Track the most recent equal lines so we can attach context to the
	// hunk currently being built.
	var pendingEqual []el

	flushPending := func() {
		// Attach pending equal lines as context to the current hunk,
		// but only up to `context` lines.
		if cur == nil {
			// No open hunk; if there's enough pending context, the
			// first part is discarded. We only need to keep fromLine
			// and toLine moving.
			for _, e := range pendingEqual {
				if e.kind == ' ' {
					fromLine++
					toLine++
				}
			}
			pendingEqual = pendingEqual[:0]
			return
		}
		take := len(pendingEqual)
		if take > context {
			// Trim older context: advance fromLine/toLine by the dropped
			// count.
			for _, e := range pendingEqual[:take-context] {
				if e.kind == ' ' {
					fromLine++
					toLine++
				}
			}
			take = context
		}
		for _, e := range pendingEqual[len(pendingEqual)-take:] {
			cur.lines = append(cur.lines, line{kind: ' ', text: e.text})
			if e.kind == ' ' {
				cur.fromLen++
				cur.toLen++
				fromLine++
				toLine++
			}
		}
		pendingEqual = pendingEqual[:0]
	}

	openHunk := func() {
		// Start a new hunk, consuming up to `context` pending equal
		// lines as leading context.
		h := hunk{fromStart: fromLine, toStart: toLine}
		take := len(pendingEqual)
		if take > context {
			for _, e := range pendingEqual[:take-context] {
				if e.kind == ' ' {
					fromLine++
					toLine++
				}
			}
			take = context
		}
		for _, e := range pendingEqual[len(pendingEqual)-take:] {
			h.lines = append(h.lines, line{kind: ' ', text: e.text})
			h.fromLen++
			h.toLen++
			fromLine++
			toLine++
		}
		pendingEqual = pendingEqual[:0]
		cur = &h
	}

	closeHunk := func() {
		if cur == nil {
			return
		}
		// Adjust start line numbers: a hunk's fromStart is the line
		// number of the first line in the hunk, before any leading
		// context was added. We've already advanced fromLine/toLine
		// past those leading-context lines, so subtract.
		leadFrom := 0
		for _, l := range cur.lines {
			if l.kind == ' ' {
				leadFrom++
			} else {
				break
			}
		}
		cur.fromStart -= leadFrom
		if cur.fromStart < 1 {
			cur.fromStart = 1
		}
		cur.toStart = cur.fromStart
		// Adjust toLen: trailing context was already counted via toLine
		// increments; no further adjustment needed.
		if cur.fromLen == 0 && cur.toLen == 0 {
			cur = nil
			return
		}
		hunks = append(hunks, *cur)
		cur = nil
	}

	for _, e := range flat {
		switch e.kind {
		case ' ':
			pendingEqual = append(pendingEqual, e)
		case '-', '+':
			if cur == nil {
				openHunk()
			} else {
				// We had pending context after a previous change; if it
				// was small, fold it into the current hunk. If it was
				// large (more than 2*context), close the hunk and open
				// a new one.
				if len(pendingEqual) > 2*context {
					flushPending()
					closeHunk()
					openHunk()
				} else {
					flushPending()
				}
			}
			cur.lines = append(cur.lines, line{kind: e.kind, text: e.text})
			if e.kind == '-' {
				cur.fromLen++
				fromLine++
			} else {
				cur.toLen++
				toLine++
			}
		}
	}
	flushPending()
	closeHunk()
	return hunks
}

func writeHunk(out *strings.Builder, h hunk, opts Options) {
	// opts.FromLabel and opts.ToLabel would normally appear in a
	// "--- a/<file>" / "+++ b/<file>" header before the hunk; we omit
	// them because devsync's UI already prints the file path context
	// above the diff.
	header := fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", h.fromStart, h.fromLen, h.toStart, h.toLen)
	if opts.Color {
		out.WriteString(cCyan + cBold + header + cReset)
	} else {
		out.WriteString(header)
	}
	for _, l := range h.lines {
		out.WriteByte(l.kind)
		out.WriteString(l.text)
		out.WriteByte('\n')
	}
}

// ColorLine wraps a single line in the appropriate ANSI colour for its
// diff kind. Used by callers that want to print line-by-line.
func ColorLine(kind byte, text string) string {
	switch kind {
	case '+':
		return cGreen + "+" + text + cReset
	case '-':
		return cRed + "-" + text + cReset
	case '@':
		return cCyan + text + cReset
	default:
		return text
	}
}

// RenderColoured is shorthand for Render with Color=true. The caller is
// responsible for honoring NO_COLOR.
func RenderColoured(a, b []byte, opts Options) string {
	opts.Color = true
	return Render(a, b, opts)
}
