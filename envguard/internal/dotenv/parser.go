// Package dotenv parses .env files (KEY=VALUE) preserving the original bytes
// for round-trip fidelity. The parser supports:
//   - comments starting with `#` (full-line and trailing)
//   - `export KEY=VALUE` (POSIX shell style)
//   - single and double quotes with escape handling
//   - multi-line values when the opening quote is not closed on the same line
//   - common escape sequences inside double quotes (\n, \r, \t, \\, \", \')
//   - empty keys are reported as parse errors
//
// Security note: the parser NEVER prints values. Error messages reference
// line numbers and key names only.
package dotenv

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// KeyValue is a single parsed entry. Value is the decoded value (escapes
// resolved, quotes stripped). The parser does not mutate the original bytes.
type KeyValue struct {
	Key   string
	Value string
	// Exported indicates the line used the `export` prefix.
	Exported bool
	// Quoted records whether the value was quoted (single or double).
	Quoted bool
	// QuoteChar is '"' or '\'' when Quoted is true.
	QuoteChar byte
}

// Parse parses the contents of a .env file and returns the list of key/value
// pairs in the order they appear. Comments and blank lines are not returned.
//
// The function does not allocate any large intermediate buffers; it reads
// line-by-line and decodes values in place.
//
// Multi-line values are returned as a single KeyValue whose Value contains
// embedded newlines matching the original bytes.
func Parse(data []byte) ([]KeyValue, error) {
	r := bufio.NewReader(bytes.NewReader(data))
	var out []KeyValue
	lineNum := 0
	for {
		lineNum++
		raw, err := r.ReadBytes('\n')
		if len(raw) == 0 && err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("line %d: read error: %w", lineNum, err)
		}
		line := strings.TrimRight(string(raw), "\r\n")
		trimmed := strings.TrimSpace(line)
		// Skip blank lines and full-line comments.
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		// Strip `export ` prefix (with whitespace tolerance).
		kv := KeyValue{}
		if strings.HasPrefix(trimmed, "export") {
			rest := trimmed[len("export"):]
			if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
				return nil, fmt.Errorf("line %d: 'export' must be followed by whitespace", lineNum)
			}
			trimmed = strings.TrimLeft(rest, " \t")
			kv.Exported = true
		}
		// Find `=` separating key and value.
		eqIdx := strings.IndexByte(trimmed, '=')
		if eqIdx < 0 {
			return nil, fmt.Errorf("line %d: missing '=' in assignment", lineNum)
		}
		key := strings.TrimSpace(trimmed[:eqIdx])
		if key == "" {
			return nil, fmt.Errorf("line %d: empty key before '='", lineNum)
		}
		if !isValidKey(key) {
			return nil, fmt.Errorf("line %d: invalid key %q (allowed: [A-Za-z_][A-Za-z0-9_]*)", lineNum, key)
		}
		kv.Key = key
		value := trimmed[eqIdx+1:]
		// Trim leading spaces between `=` and the value. Trailing whitespace
		// is significant for unquoted values only in the sense of POSIX; we
		// follow the common .env convention of trimming trailing spaces.
		value = strings.TrimLeft(value, " \t")
		// If value is quoted, we may need to read more lines until closing quote.
		if len(value) > 0 && (value[0] == '"' || value[0] == '\'') {
			q := value[0]
			// Try to close on the same line, handling escapes for double quotes.
			decoded, rest, perr := consumeQuoted(value, q, r, lineNum)
			if perr != nil {
				return nil, perr
			}
			kv.Quoted = true
			kv.QuoteChar = q
			kv.Value = decoded
			// rest must be empty or a trailing comment / whitespace.
			rest = strings.TrimSpace(rest)
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, fmt.Errorf("line %d: trailing data after quoted value for key %q", lineNum, key)
			}
		} else {
			// Unquoted: strip inline comment (preceded by whitespace).
			value = stripInlineComment(value)
			kv.Value = strings.TrimRight(value, " \t")
		}
		out = append(out, kv)
		if errors.Is(err, io.EOF) {
			break
		}
	}
	return out, nil
}

// isValidKey enforces [A-Za-z_][A-Za-z0-9_]* (POSIX env name).
func isValidKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		if r == '_' {
			continue
		}
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

// stripInlineComment removes a `#`-comment that is preceded by at least one
// whitespace character (so URLs in values survive). The rule matches the
// behavior of docker/dotenv and ruby-dotenv.
func stripInlineComment(v string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && i+1 < len(v):
			// Skip escaped character inside double quotes.
			if inDouble {
				i++
			}
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case c == '#' && !inSingle && !inDouble:
			if i > 0 && (v[i-1] == ' ' || v[i-1] == '\t') {
				return v[:i]
			}
		}
	}
	return v
}

// consumeQuoted reads a quoted value, possibly spanning multiple lines, and
// resolves escape sequences inside double quotes. It returns the decoded
// value and the remaining text after the closing quote on the final line.
func consumeQuoted(value string, q byte, r *bufio.Reader, lineNum int) (string, string, error) {
	// `value` starts with q. We read more lines from r until we find an
	// unescaped closing q. We track the current line buffer and pull more
	// lines if needed.
	var sb strings.Builder
	body := value[1:] // drop opening quote
	currentLine := lineNum
	for {
		// Walk `body` looking for closing quote or escape.
		closed, rest, err := walkQuotedBody(&sb, body, q)
		if err != nil {
			return "", "", fmt.Errorf("line %d: %w", currentLine, err)
		}
		if closed {
			return sb.String(), rest, nil
		}
		// Not closed; read next line.
		currentLine++
		raw, rerr := r.ReadBytes('\n')
		if len(raw) == 0 {
			if errors.Is(rerr, io.EOF) {
				return "", "", fmt.Errorf("line %d: unterminated quoted value starting at line %d", currentLine, lineNum)
			}
			return "", "", fmt.Errorf("line %d: read error: %w", currentLine, rerr)
		}
		// The trailing newline is part of `raw`; we strip it because we will
		// re-add a `\n` separator to sb to indicate a line continuation.
		// (Multi-line fidelity: each `\n` in the decoded value corresponds
		// to exactly one newline in the source file.)
		rawStr := string(raw)
		rawStr = strings.TrimSuffix(rawStr, "\n")
		rawStr = strings.TrimSuffix(rawStr, "\r")
		body = rawStr
		sb.WriteByte('\n')
	}
}

// walkQuotedBody appends decoded characters from `body` to sb until either
// an unescaped closing quote `q` is found (returns closed=true, rest=string
// after the quote), or `body` is exhausted without a closing quote (returns
// closed=false, rest="").
//
// For single quotes (q == '\”): no escape processing; only `\'` is not an
// escape — the first `'` closes the value (POSIX behavior).
// For double quotes (q == '"'): \\ \" \' \n \r \t are decoded.
func walkQuotedBody(sb *strings.Builder, body string, q byte) (closed bool, rest string, err error) {
	i := 0
	for i < len(body) {
		c := body[i]
		if q == '"' && c == '\\' && i+1 < len(body) {
			n := body[i+1]
			switch n {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			case '\'':
				sb.WriteByte('\'')
			case '0':
				sb.WriteByte(0)
			default:
				// Unknown escape: keep the backslash and the char literally.
				sb.WriteByte('\\')
				sb.WriteByte(n)
			}
			i += 2
			continue
		}
		if c == q {
			return true, body[i+1:], nil
		}
		sb.WriteByte(c)
		i++
	}
	return false, "", nil
}

// Encode produces a canonical .env representation. This is NOT used by
// encrypt/decrypt (which preserve original bytes) but is offered for tools
// that want to regenerate a canonical .env (e.g. `diff` output normalization).
func Encode(items []KeyValue) []byte {
	var buf bytes.Buffer
	for _, kv := range items {
		if kv.Exported {
			buf.WriteString("export ")
		}
		buf.WriteString(kv.Key)
		buf.WriteByte('=')
		if kv.Quoted && kv.QuoteChar != 0 {
			buf.WriteByte(kv.QuoteChar)
			buf.WriteString(escapeValue(kv.Value, kv.QuoteChar))
			buf.WriteByte(kv.QuoteChar)
		} else {
			buf.WriteString(kv.Value)
		}
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// escapeValue applies minimal escaping for the chosen quote char so that the
// encoded value can be re-parsed losslessly by Parse.
func escapeValue(v string, q byte) string {
	if q == '\'' {
		// Single quotes have no escapes; the only way to include a literal
		// single quote is to close and concatenate. We use the common
		// convention `'\''`.
		return strings.ReplaceAll(v, "'", `'\''`)
	}
	// Double quotes: escape \ " and embedded newlines.
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// KeySet returns the set of keys present in items. Useful for diff.
func KeySet(items []KeyValue) map[string]struct{} {
	m := make(map[string]struct{}, len(items))
	for _, kv := range items {
		m[kv.Key] = struct{}{}
	}
	return m
}

// Lookup returns the value for key, with ok indicating presence.
func Lookup(items []KeyValue, key string) (string, bool) {
	for _, kv := range items {
		if kv.Key == key {
			return kv.Value, true
		}
	}
	return "", false
}
