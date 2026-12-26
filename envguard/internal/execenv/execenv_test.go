package execenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/dotenv"
)

// withEnv sets an env var on the current process for the duration of t.
func withEnv(t *testing.T, k, v string) {
	t.Helper()
	old, ok := os.LookupEnv(k)
	require.NoError(t, os.Setenv(k, v))
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(k, old)
		} else {
			_ = os.Unsetenv(k)
		}
	})
}

func TestBuild_SecretsOverrideShell(t *testing.T) {
	withEnv(t, "SHELL_VAR", "shell-value")
	withEnv(t, "SHARED_VAR", "shell-old")
	secrets := []dotenv.KeyValue{
		{Key: "SHARED_VAR", Value: "secret-new"},
		{Key: "ONLY_SECRET", Value: "s"},
	}
	env, collisions, err := Build(secrets, false)
	require.NoError(t, err)
	require.Empty(t, collisions)
	m := envMap(env)
	assert.Equal(t, "secret-new", m["SHARED_VAR"], "secret must override shell var")
	assert.Equal(t, "shell-value", m["SHELL_VAR"])
	assert.Equal(t, "s", m["ONLY_SECRET"])
}

func TestBuild_StrictCollisionReturnsErr(t *testing.T) {
	withEnv(t, "MY_VAR", "shell-value")
	secrets := []dotenv.KeyValue{
		{Key: "MY_VAR", Value: "secret-value"},
		{Key: "ONLY_SECRET", Value: "s"},
	}
	_, collisions, err := Build(secrets, true)
	require.Error(t, err)
	var ec *ErrCollision
	require.ErrorAs(t, err, &ec)
	assert.Equal(t, []string{"MY_VAR"}, ec.Keys)
	// Error must NOT contain the secret value.
	assert.NotContains(t, err.Error(), "secret-value")
	assert.NotContains(t, err.Error(), "shell-value")
	require.Len(t, collisions, 1)
}

func TestBuild_NoCollisionNoError(t *testing.T) {
	withEnv(t, "X_KEEP", "1")
	secrets := []dotenv.KeyValue{
		{Key: "NEW_VAR", Value: "v"},
	}
	env, _, err := Build(secrets, true)
	require.NoError(t, err)
	m := envMap(env)
	assert.Equal(t, "v", m["NEW_VAR"])
	assert.Equal(t, "1", m["X_KEEP"])
}

func TestComputeDiff(t *testing.T) {
	a := []dotenv.KeyValue{
		{Key: "A", Value: "1"},
		{Key: "B", Value: "2"},
		{Key: "C", Value: "3"},
	}
	b := []dotenv.KeyValue{
		{Key: "B", Value: "2"},  // unchanged
		{Key: "C", Value: "30"}, // changed
		{Key: "D", Value: "4"},  // added
	}
	d := ComputeDiff(a, b)
	assert.Equal(t, []string{"D"}, d.Added)
	assert.Equal(t, []string{"A"}, d.Removed)
	assert.Equal(t, []string{"C"}, d.Changed)
}

func TestComputeDiff_EmptyDiff(t *testing.T) {
	a := []dotenv.KeyValue{{Key: "A", Value: "1"}}
	d := ComputeDiff(a, a)
	assert.Empty(t, d.Added)
	assert.Empty(t, d.Removed)
	assert.Empty(t, d.Changed)
}

func TestMaskValue(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"abc", "****"},
		{"abcd", "****"},               // exactly 4 chars
		{"abcde", "****bcde"},          // 5 chars: show last 4
		{"abcdefgh", "****efgh"},       // 8 chars: show last 4
		{"sk_live_abc123", "****c123"}, // long: show last 4
	}
	for _, c := range cases {
		got := MaskValue(c.in)
		assert.Equal(t, c.want, got, "input %q", c.in)
		// Masked value must never contain middle of input.
		if len(c.in) > 4 {
			middle := c.in[:len(c.in)-4]
			assert.NotContains(t, got, middle, "masked leaked middle of %q", c.in)
		}
	}
}

func TestForwardSignals_SigtermForwards(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signal test on Unix only")
	}
	// Spawn a child that waits forever, then send SIGTERM to envguard's
	// parent signal handler and verify the child receives it.
	dir := t.TempDir()
	readyPath := filepath.Join(dir, "ready")
	stopPath := filepath.Join(dir, "stopped")
	// Child script: touch readyPath, wait 30s, but exit on signal.
	// Use `sh -c` so we have a real subprocess. We set a trap.
	cmd := exec.Command("sh", "-c",
		"trap 'echo signal >"+stopPath+"; exit 15' TERM; touch "+readyPath+"; while [ ! -f "+stopPath+" ]; do sleep 0.05; done 2>/dev/null; exit 7")
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	require.NoError(t, cmd.Start())
	stop := ForwardSignals(cmd)
	defer stop()

	// Wait for child to signal ready.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(readyPath); err != nil {
		t.Fatal("child did not signal ready in time")
	}

	// Send SIGTERM to our own process. ForwardSignals should forward.
	p, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)
	require.NoError(t, p.Signal(syscall.SIGTERM))

	// Wait for child to write the stopped marker.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(stopPath); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, err = os.Stat(stopPath)
	require.NoError(t, err, "child did not record receiving SIGTERM in time")

	// Cleanup: send SIGKILL to child if still alive.
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
}

func TestForwardSignals_NilSafe(t *testing.T) {
	// Calling stop without leaks even if signal didn't fire.
	cmd := exec.Command("true")
	require.NoError(t, cmd.Start())
	stop := ForwardSignals(cmd)
	stop()
	_ = cmd.Wait()
}

// envMap parses a slice of "K=V" strings into a map.
func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			continue
		}
		m[kv[:eq]] = kv[eq+1:]
	}
	return m
}
