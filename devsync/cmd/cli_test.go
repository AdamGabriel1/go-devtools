package cmd_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildBinary compiles the devsync binary into a temp dir and returns
// its path. Each test gets a fresh binary so they don't race on the
// same file.
func buildBinary(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	dir := t.TempDir()
	binPath := filepath.Join(dir, "devsync")
	// The cmd/ directory is NOT a main package; the main package is
	// in the project root. Resolve it by going up one level from cwd.
	cwd, _ := os.Getwd()
	rootDir := filepath.Dir(cwd)
	t.Logf("building devsync: cwd=%s rootDir=%s binPath=%s", cwd, rootDir, binPath)
	cmd := exec.Command("go", "build", "-o", binPath, ".")
	cmd.Dir = rootDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	require.NoError(t, cmd.Run(), "building devsync binary")
	// Sanity-check the binary's first 4 bytes are the ELF magic
	// (0x7f 'E' 'L' 'F'). If they aren't, the build silently produced
	// something else and we want a clear failure here.
	magic := make([]byte, 4)
	f, err := os.Open(binPath)
	require.NoError(t, err, "opening built binary")
	_, err = f.Read(magic)
	f.Close()
	require.NoError(t, err, "reading binary magic")
	if string(magic[1:]) != "ELF" {
		t.Fatalf("built binary is not an ELF file (magic=%x)", magic)
	}
	// Ensure the binary is executable. Some sandboxes strip the exec
	// bit when go build writes to a tmpfs; chmod explicitly so tests
	// don't fail with "permission denied".
	require.NoError(t, os.Chmod(binPath, 0o755))
	return binPath
}

// run executes the devsync binary with the given args and DEVSYNC_HOME,
// returning combined output and exit code.
func run(t *testing.T, bin string, devsyncHome string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	env := os.Environ()
	if devsyncHome != "" {
		env = append(env, "DEVSYNC_HOME="+devsyncHome)
	}
	// Always set git identity so commits don't fail.
	env = append(env,
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@local",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@local",
	)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			t.Logf("exec failed (non-exit error) for %v: %v; output=%q", args, err, string(out))
			exitCode = -1
		}
	}
	return string(out), exitCode
}

func TestVersionCommand(t *testing.T) {
	bin := buildBinary(t)
	out, code := run(t, bin, "", "version")
	require.Equal(t, 0, code, "exit code mismatch; output: %s", out)
	assert.Contains(t, out, "devsync")
}

func TestVersionHelpFlag(t *testing.T) {
	bin := buildBinary(t)
	out, code := run(t, bin, "", "--help")
	require.Equal(t, 0, code, "exit code mismatch; output: %s", out)
	assert.Contains(t, out, "devsync")
	assert.Contains(t, out, "Usage:")
}

func TestInitCreatesConfig(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	out, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code, "exit code mismatch; output: %s", out)
	// config.yaml should exist
	_, err := os.Stat(filepath.Join(dir, ".devsync", "config.yaml"))
	assert.NoError(t, err)
	// age key should exist
	_, err = os.Stat(filepath.Join(dir, ".devsync", "keys", "age.key"))
	assert.NoError(t, err)
	// personal.yaml should exist
	_, err = os.Stat(filepath.Join(dir, ".devsync", "profiles", "personal.yaml"))
	assert.NoError(t, err)
}

func TestInitIsIdempotent(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	// Second init should not error
	_, code = run(t, bin, dir, "init")
	require.Equal(t, 0, code)
}

func TestProfileList(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "profile", "list")
	require.Equal(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "personal")
}

func TestProfileUse(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "active profile set to")

	// config.yaml should now have active_profile: personal
	data, err := os.ReadFile(filepath.Join(dir, ".devsync", "config.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "active_profile: personal")
}

func TestProfileShow(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "profile", "show", "personal")
	require.Equal(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "profile: personal")
	assert.Contains(t, out, "files")
}

func TestMachineID(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "machine-id")
	require.Equal(t, 0, code, "output: %s", out)
	// Should be a UUID (36 chars including dashes)
	id := strings.TrimSpace(out)
	assert.Len(t, id, 36)
	assert.Contains(t, id, "-")
}

func TestStatusWithoutInitFails(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	out, code := run(t, bin, dir, "status")
	assert.NotEqual(t, 0, code)
	assert.Contains(t, out, "init")
}

func TestPushPullRestoreRoundtrip(t *testing.T) {
	bin := buildBinary(t)
	// Create a bare git repo to use as remote.
	bareDir := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "--bare", "--quiet", bareDir).Run())

	// Machine A: init with remote, profile use, push.
	homeA := t.TempDir()
	_, code := run(t, bin, homeA, "init", "--remote", bareDir)
	require.Equal(t, 0, code)
	_, code = run(t, bin, homeA, "profile", "use", "personal")
	require.Equal(t, 0, code)

	// Create local bashrc + vimrc to push.
	require.NoError(t, os.WriteFile(filepath.Join(homeA, ".bashrc"), []byte("alias ll='ls -la'\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(homeA, ".vimrc"), []byte("syntax on\n"), 0o644))

	_, code = run(t, bin, homeA, "push")
	require.Equal(t, 0, code)

	// Machine B: separate home, same remote, pull + restore.
	homeB := t.TempDir()
	_, code = run(t, bin, homeB, "init", "--remote", bareDir)
	require.Equal(t, 0, code)
	_, code = run(t, bin, homeB, "profile", "use", "personal")
	require.Equal(t, 0, code)
	_, code = run(t, bin, homeB, "pull")
	require.Equal(t, 0, code)
	out, code := run(t, bin, homeB, "restore", "--all", "--yes")
	require.Equal(t, 0, code, "output: %s", out)

	// Both files should exist on B.
	data, err := os.ReadFile(filepath.Join(homeB, ".bashrc"))
	require.NoError(t, err)
	assert.Equal(t, []byte("alias ll='ls -la'\n"), data)
	data, err = os.ReadFile(filepath.Join(homeB, ".vimrc"))
	require.NoError(t, err)
	assert.Equal(t, []byte("syntax on\n"), data)
}

func TestStatusDetectsModified(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	_, code = run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code)

	// Create local bashrc and push.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("alias x=1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".vimrc"), []byte("syntax on\n"), 0o644))
	_, code = run(t, bin, dir, "push")
	require.Equal(t, 0, code)

	// Status should be all up-to-date.
	out, code := run(t, bin, dir, "status")
	require.Equal(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "up-to-date")

	// Modify bashrc.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("alias x=2\n"), 0o644))
	out, code = run(t, bin, dir, "status")
	require.Equal(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "modified")
}

func TestDiffCommand(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	_, code = run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code)

	// Push a baseline.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("line1\nline2\nline3\n"), 0o644))
	_, code = run(t, bin, dir, "push")
	require.Equal(t, 0, code)

	// Modify.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("line1\nline2-changed\nline3\n"), 0o644))

	out, code := run(t, bin, dir, "diff", filepath.Join(dir, ".bashrc"))
	require.Equal(t, 0, code, "output: %s", out)
	// Diff is rendered FROM local TO store: lines removed from local
	// are prefixed with '-', lines added from store with '+'.
	assert.Contains(t, out, "-line2-changed")
	assert.Contains(t, out, "+line2")
	assert.Contains(t, out, "@@")
}

func TestRestoreBackupCreated(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	_, code = run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code)

	// Push v1 (both files needed by the personal profile).
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("v1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".vimrc"), []byte("syntax on\n"), 0o644))
	_, code = run(t, bin, dir, "push")
	require.Equal(t, 0, code)

	// Modify and restore.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("v2\n"), 0o644))
	_, code = run(t, bin, dir, "restore", "--all", "--yes")
	require.Equal(t, 0, code)

	// A backup should exist.
	entries, err := os.ReadDir(filepath.Join(dir, ".devsync", "backups"))
	require.NoError(t, err)
	assert.NotEmpty(t, entries)
}

func TestDryRunDoesNotTouchFiles(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	_, code = run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code)

	// Push v1 (both files needed by the personal profile).
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("v1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".vimrc"), []byte("syntax on\n"), 0o644))
	_, code = run(t, bin, dir, "push")
	require.Equal(t, 0, code)

	// Modify bashrc.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("v2\n"), 0o644))

	// Restore --dry-run should NOT actually restore.
	out, code := run(t, bin, dir, "restore", "--all", "--yes", "--dry-run")
	require.Equal(t, 0, code, "output: %s", out)
	// bashrc should still be "v2" (the user's modified version).
	data, err := os.ReadFile(filepath.Join(dir, ".bashrc"))
	require.NoError(t, err)
	assert.Equal(t, []byte("v2\n"), data)
}

func TestHookRunFailsForUnknownHook(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	_, code = run(t, bin, dir, "profile", "use", "personal")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "hook", "run", "nonexistent_hook")
	assert.NotEqual(t, 0, code)
	assert.Contains(t, out, "unknown hook")
}

func TestUnknownCommandFailsWithHelp(t *testing.T) {
	bin := buildBinary(t)
	out, code := run(t, bin, "", "nonexistent-command")
	assert.NotEqual(t, 0, code)
	// Cobra prints the error to stderr; combined output includes it.
	assert.NotEmpty(t, out)
}

func TestVerboseFlag(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	out, code := run(t, bin, dir, "-v", "init")
	require.Equal(t, 0, code, "output: %s", out)
	// Verbose mode should print the "creating devsync home at..." line.
	assert.Contains(t, out, "creating")
}

func TestNoColorFlag(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	_, code := run(t, bin, dir, "init")
	require.Equal(t, 0, code)
	out, code := run(t, bin, dir, "--no-color", "profile", "list")
	require.Equal(t, 0, code, "output: %s", out)
	// Output should not contain ANSI escapes.
	assert.NotContains(t, out, "\x1b[")
}
