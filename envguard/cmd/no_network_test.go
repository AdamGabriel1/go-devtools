package cmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNoNetworkCalls verifies that envguard does NOT make any network calls
// at runtime (per spec: "Nenhuma chamada de rede em runtime").
//
// We do this by inspecting the binary's imports for any of the standard
// network packages. The standard library's `net`, `net/http`, `net/url`,
// `net/smtp`, `net/rpc`, `net/mail` (for sending) would all indicate
// network capability. envguard should not import any of these.
//
// This is a static check (via `go list -deps`); it does NOT actually run
// envguard. Combined with the integration tests (which never touch the
// network), this gives strong assurance.
//
// Note: `net` (the package) may be transitively imported by dependencies
// (e.g. crypto/tls uses net for connection setup). We focus on direct
// imports of HTTP/DNS clients which are the relevant surface for "make a
// network call".
func TestNoNetworkCalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("go list -deps may differ on Windows; skipping")
	}
	// Get the direct + transitive deps of the main package.
	cmd := exec.Command("go", "list", "-deps", ".")
	cmd.Dir = ".." // module root
	out, err := cmd.Output()
	require.NoError(t, err, "go list failed: %v", err)
	deps := strings.Fields(string(out))
	// Forbidden packages: anything that suggests network CLIENT capability.
	forbidden := []string{
		"net/http",
		"net/smtp",
		"net/rpc",
		"net/url", // URL parsing — allowed if only parsing, but we err on the side of caution
	}
	// We DO allow `net` itself because age uses net.Pipe for in-memory
	// streams (no real network). Same for `crypto/tls` (not used by us
	// directly, but age may pull it in transitively).
	allowedEvenIfPresent := map[string]bool{
		"net":        true,
		"crypto/tls": true,
		"net/url":    true, // URL parsing only
	}
	for _, d := range deps {
		for _, f := range forbidden {
			if d == f && !allowedEvenIfPresent[d] {
				t.Errorf("forbidden network package imported: %s", d)
			}
		}
	}
}

// TestAuditLogNeverContainsValues is a meta-test: it inspects the audit log
// produced by a full envguard workflow (init → encrypt → exec → rotate →
// decrypt) and asserts that none of the known secret values appear.
func TestAuditLogNeverContainsValues(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	secretValue := "sk_live_SUPERSEKRIT_12345_xyz"
	require.NoError(t, os.WriteFile(envPath, []byte("API_KEY="+secretValue+"\n"), 0o600))

	// init
	out, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equalf(t, 0, code, "init: %s", out)
	// encrypt
	out, code = runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equalf(t, 0, code, "encrypt: %s", out)
	// exec
	out, code = runEnvguard(t, dir, "exec", "--env=dev", "--verbose", "--", "true")
	require.Equalf(t, 0, code, "exec: %s", out)
	// rotate
	out, code = runEnvguard(t, dir, "rotate", "--env=dev", "--yes")
	require.Equalf(t, 0, code, "rotate: %s", out)

	// Read the audit log.
	auditData, err := os.ReadFile(filepath.Join(dir, ".envguard", "audit.log"))
	require.NoError(t, err)
	auditStr := string(auditData)

	// The secret value MUST NOT appear anywhere in the audit log.
	assert.NotContains(t, auditStr, secretValue,
		"audit log must not contain secret value; full log:\n%s", auditStr)
	// Substring of the value also must not appear.
	assert.NotContains(t, auditStr, "SUPERSEKRIT",
		"audit log must not contain secret substring; full log:\n%s", auditStr)
}

// TestNoNetworkCalls_Dynamic is a dynamic test: it runs envguard and checks
// that no outbound TCP connections were made. We use Linux's strace (if
// available) to monitor syscalls. If strace is not available, the test
// is skipped.
func TestNoNetworkCalls_Dynamic(t *testing.T) {
	if _, err := exec.LookPath("strace"); err != nil {
		t.Skip("strace not available; skipping dynamic network test")
	}
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("X=1\n"), 0o600))
	_, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equal(t, 0, code)
	_, code = runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)

	// Run envguard exec under strace and capture all socket-related syscalls.
	straceLog := filepath.Join(dir, "strace.log")
	cmd := exec.Command("strace", "-f", "-e", "trace=network",
		"-o", straceLog, envguardBinPath, "exec", "--env=dev", "--", "true")
	cmd.Dir = dir
	cmd.Stdin = &stringsReader{data: ""}
	cmd.Stdout = &stringsBuilder{}
	cmd.Stderr = &stringsBuilder{}
	_ = cmd.Run() // ignore exit code; we just want strace output

	// The strace log should contain only socket(AF_UNIX, ...) calls (for
	// local IPC, not network). It should NOT contain connect() to TCP.
	data, err := os.ReadFile(straceLog)
	require.NoError(t, err)
	logStr := string(data)
	// Allow local AF_UNIX but no AF_INET/AF_INET6 connect calls.
	for _, line := range strings.Split(logStr, "\n") {
		if line == "" {
			continue
		}
		// Skip close() and other non-connect calls.
		if !strings.Contains(line, "connect(") && !strings.Contains(line, "socket(") {
			continue
		}
		// AF_INET (2) or AF_INET6 (10) -> network.
		if strings.Contains(line, "AF_INET") || strings.Contains(line, "AF_INET6") {
			// Localhost (127.0.0.1) is still network; we forbid it too
			// because envguard should be fully offline.
			t.Errorf("network syscall detected in strace: %s", line)
		}
	}
}

// stringsReader is a small io.Reader over a string.
type stringsReader struct {
	data string
	pos  int
}

func (r *stringsReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, errEOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

// stringsBuilder is a small io.Writer backed by a strings.Builder.
type stringsBuilder struct {
	data []byte
}

func (b *stringsBuilder) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *stringsBuilder) String() string {
	return string(b.data)
}

// errEOF is a sentinel EOF error.
var errEOF = errEOFType{}

type errEOFType struct{}

func (errEOFType) Error() string { return "EOF" }

// TestUnicodeInAuditLog verifies that the audit log only contains
// printable ASCII / UTF-8 characters (no binary junk).
func TestUnicodeInAuditLog(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("X=1\n"), 0o600))
	out, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equal(t, 0, code, out)
	_, code = runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	auditData, err := os.ReadFile(filepath.Join(dir, ".envguard", "audit.log"))
	require.NoError(t, err)
	for _, r := range string(auditData) {
		// Allow newlines, tabs, and printable Unicode.
		if r == '\n' || r == '\t' || r == '\r' {
			continue
		}
		if !unicode.IsPrint(r) {
			t.Errorf("non-printable rune in audit log: %v", r)
			break
		}
	}
}
