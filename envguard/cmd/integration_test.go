package cmd_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/config"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/gitignore"
)

// helper: build the envguard binary once per test run, cached.
var envguardBinPath string

func TestMain(m *testing.M) {
	// Build envguard once into a temp path; reuse across tests.
	binPath := filepath.Join(os.TempDir(), "envguard-test-bin")
	cmd := exec.Command("go", "build", "-o", binPath, ".")
	// Tests in cmd/ run with cwd=cmd/. The module root is `..`.
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		panic("build failed: " + err.Error() + "\n" + string(out))
	}
	envguardBinPath = binPath
	os.Exit(m.Run())
}

// runEnvguard runs the envguard binary in `dir` with args.
// Returns combined stdout/stderr and exit code.
func runEnvguard(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(envguardBinPath, args...)
	cmd.Dir = dir
	// Provide a non-TTY stdin (closed) to simulate CI for some tests.
	cmd.Stdin = &bytes.Buffer{}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return out.String(), code
}

// runEnvguardWithStdin runs envguard with a real stdin (for prompts).
func runEnvguardWithStdin(t *testing.T, dir string, stdin io.Reader, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(envguardBinPath, args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return out.String(), code
}

// setupProject creates a fresh .envguard project in a temp dir.
func setupProject(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	out, code := runEnvguard(t, dir, "init", "--name", name)
	require.Equalf(t, 0, code, "init failed: %s", out)
	require.Contains(t, out, "initialized")
	return dir
}

// writeEnv writes a .env file in dir.
func writeEnv(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

// loadConfigFor reads config.yaml from a project dir.
func loadConfigFor(t *testing.T, dir string) *config.Config {
	t.Helper()
	p := filepath.Join(dir, ".envguard", "config.yaml")
	c, err := config.Load(p)
	require.NoError(t, err)
	return c
}

func TestInit_CreatesLayout(t *testing.T) {
	dir := t.TempDir()
	out, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equalf(t, 0, code, "init output: %s", out)
	// Check directory structure.
	for _, p := range []string{
		".envguard",
		".envguard/keys",
		".envguard/envs",
		".envguard/config.yaml",
		".envguard/audit.log",
		".envguard/keys/envguard.key",
		".envguard/keys/alice.pub",
		".gitignore",
	} {
		full := filepath.Join(dir, p)
		_, err := os.Stat(full)
		require.NoErrorf(t, err, "expected %s to exist", p)
	}
	// Check private key perms.
	info, err := os.Stat(filepath.Join(dir, ".envguard", "keys", "envguard.key"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	// Check audit log perms.
	info, err = os.Stat(filepath.Join(dir, ".envguard", "audit.log"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestInit_GitignoreIdempotent(t *testing.T) {
	dir := t.TempDir()
	_, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equal(t, 0, code)
	gi := filepath.Join(dir, ".gitignore")
	data1, err := os.ReadFile(gi)
	require.NoError(t, err)
	// Run init again.
	_, code = runEnvguard(t, dir, "init", "--name", "alice")
	require.Equal(t, 0, code, "second init must succeed (idempotent)")
	data2, err := os.ReadFile(gi)
	require.NoError(t, err)
	assert.Equal(t, string(data1), string(data2), "gitignore changed on idempotent re-run")
	// Verify each default entry appears exactly once as a standalone line.
	lines := strings.Split(string(data2), "\n")
	lineCount := map[string]int{}
	for _, l := range lines {
		lineCount[l]++
	}
	for _, e := range gitignore.DefaultEntries {
		assert.Equalf(t, 1, lineCount[e], "gitignore entry %q appears %d times", e, lineCount[e])
	}
}

func TestInit_ConfigHasSelfRecipient(t *testing.T) {
	dir := setupProject(t, "alice")
	c := loadConfigFor(t, dir)
	require.Contains(t, c.Envs, "dev")
	require.Len(t, c.Envs["dev"].Recipients, 1)
	r := c.Envs["dev"].Recipients[0]
	assert.True(t, strings.HasPrefix(r, "age1"))
}

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	dir := setupProject(t, "alice")
	original := "DATABASE_URL=postgres://localhost:5432/myapp\nAPI_KEY=sk_live_abc123\n"
	envPath := writeEnv(t, dir, original)
	// Encrypt.
	out, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equalf(t, 0, code, "encrypt output: %s", out)
	require.Contains(t, out, "encrypted")
	// .enc must exist.
	encPath := filepath.Join(dir, ".envguard", "envs", "dev.env.enc")
	ct, err := os.ReadFile(encPath)
	require.NoError(t, err)
	require.True(t, crypto.IsArmored(ct), "ciphertext must be armored")
	// Ciphertext must NOT contain the secret value.
	require.NotContains(t, string(ct), "sk_live_abc123")
	// Decrypt to a different path.
	outPath := filepath.Join(dir, ".env.decrypted")
	out, code = runEnvguard(t, dir, "decrypt", encPath, "--env=dev", "--out", outPath, "--yes")
	require.Equalf(t, 0, code, "decrypt output: %s", out)
	// Bytes must match.
	got, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, original, string(got), "decrypted bytes must be byte-identical to original")
	// Output file must be 0600.
	info, _ := os.Stat(outPath)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestEncrypt_StdoutDoesNotCreateFile(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "X=1\n")
	// encrypt --stdout writes to stdout.
	cmd := exec.Command(envguardBinPath, "encrypt", envPath, "--env=dev", "--stdout")
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &bytes.Buffer{}
	require.NoError(t, cmd.Run())
	require.True(t, crypto.IsArmored(stdout.Bytes()))
	// The .env.enc file must NOT have been created.
	_, err := os.Stat(filepath.Join(dir, ".envguard", "envs", "dev.env.enc"))
	require.Error(t, err, "--stdout must not create .enc file")
}

func TestDecrypt_StdoutNoFileWritten(t *testing.T) {
	dir := setupProject(t, "alice")
	// Use a non-.env filename so we can assert that .env was NOT created.
	srcPath := filepath.Join(dir, "src.env")
	require.NoError(t, os.WriteFile(srcPath, []byte("FOO=bar\nBAZ=qux\n"), 0o600))
	_, code := runEnvguard(t, dir, "encrypt", srcPath, "--env=dev")
	require.Equal(t, 0, code)
	encPath := filepath.Join(dir, ".envguard", "envs", "dev.env.enc")
	// decrypt --stdout.
	cmd := exec.Command(envguardBinPath, "decrypt", encPath, "--env=dev", "--stdout")
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &bytes.Buffer{}
	require.NoError(t, cmd.Run())
	assert.Equal(t, "FOO=bar\nBAZ=qux\n", stdout.String())
	// .env must NOT exist (we never wrote to it).
	_, err := os.Stat(filepath.Join(dir, ".env"))
	require.Error(t, err, "--stdout must not write .env file")
}

func TestExec_InjectsEnvVarsAndExitCode(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "INJECTED_VAR=hello-world\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// exec a script that prints the var and exits 0.
	out, code := runEnvguard(t, dir, "exec", "--env=dev", "--", "sh", "-c", "echo $INJECTED_VAR")
	require.Equalf(t, 0, code, "exec output: %s", out)
	require.Contains(t, out, "hello-world")
	// exec with nonzero exit code propagates.
	_, code = runEnvguard(t, dir, "exec", "--env=dev", "--", "sh", "-c", "exit 7")
	assert.Equal(t, 7, code, "exec must propagate child exit code")
	// exec with exit 0 propagates.
	_, code = runEnvguard(t, dir, "exec", "--env=dev", "--", "true")
	assert.Equal(t, 0, code)
}

func TestExec_DoesNotLeakToParentEnv(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "SECRET_VAR=topsecret\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// exec a script that writes a marker file IF the env var persists in the
	// PARENT shell (which it must not). We use a nested invocation to verify.
	// Since we can't inspect the parent process env from inside the child
	// (env vars are inherited only downward), the test is: envguard itself
	// must not have SECRET_VAR set after exec returns. We achieve this by
	// spawning envguard from a shell that does NOT have SECRET_VAR, then
	// running envguard exec, then checking that the parent shell still
	// does not have it (it never did). This is essentially a sanity test.
	cmd := exec.Command("sh", "-c", envguardBinPath+" exec --env=dev -- env")
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	// Pre-set SECRET_VAR in the parent shell — envguard must override it
	// in the CHILD but the PARENT (this sh -c) still has the old value.
	cmd.Env = append(os.Environ(), "SECRET_VAR=parent-original")
	require.NoError(t, cmd.Run())
	// The child env should contain our injected value.
	assert.Contains(t, out.String(), "SECRET_VAR=topsecret")
	assert.NotContains(t, out.String(), "SECRET_VAR=parent-original",
		"parent's value must NOT appear in child env")
}

func TestExec_AuditLogNoValues(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "API_KEY=sk_live_supersecret_xyz\nDATABASE_URL=postgres://prod\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	_, code = runEnvguard(t, dir, "exec", "--env=dev", "--", "true")
	require.Equal(t, 0, code)
	// Read audit log.
	auditPath := filepath.Join(dir, ".envguard", "audit.log")
	data, err := os.ReadFile(auditPath)
	require.NoError(t, err)
	// Must NOT contain the secret value anywhere.
	assert.NotContains(t, string(data), "sk_live_supersecret_xyz")
	assert.NotContains(t, string(data), "postgres://prod")
	// Must contain key names (audit policy allows this).
	// Actually by default exec doesn't log key names unless --verbose.
	// But event kinds must be present.
	assert.Contains(t, string(data), "encrypt")
	assert.Contains(t, string(data), "exec")
}

func TestExec_StrictCollisionFails(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "COLLIDING_VAR=secret-value\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// Run exec with COLLIDING_VAR pre-set in parent and --strict.
	cmd := exec.Command(envguardBinPath, "exec", "--env=dev", "--strict", "--", "true")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "COLLIDING_VAR=parent-value")
	cmd.Stdin = &bytes.Buffer{}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	require.Error(t, err, "exec --strict must fail on collision")
	// Error must mention the key name (no value).
	assert.Contains(t, out.String(), "COLLIDING_VAR")
	assert.NotContains(t, out.String(), "secret-value")
	assert.NotContains(t, out.String(), "parent-value")
}

func TestDecrypt_NoIdentity_FailsWithCode3(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// Remove the private key.
	require.NoError(t, os.Remove(filepath.Join(dir, ".envguard", "keys", "envguard.key")))
	encPath := filepath.Join(dir, ".envguard", "envs", "dev.env.enc")
	_, code = runEnvguard(t, dir, "decrypt", encPath, "--env=dev", "--stdout")
	assert.Equal(t, 3, code, "missing identity must produce exit code 3")
}

func TestDecrypt_ProdNonInteractiveWithoutForce_FailsCode4(t *testing.T) {
	dir := setupProject(t, "alice")
	// Configure prod env with require_confirm=true.
	c := loadConfigFor(t, dir)
	c.AddEnv("prod", "")
	c.Envs["prod"].RequireConfirm = true
	c.AddRecipient("prod", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=prod")
	require.Equal(t, 0, code)
	// Decrypt to file in non-interactive (we run via exec, no TTY).
	encPath := filepath.Join(dir, ".envguard", "envs", "prod.env.enc")
	out, code := runEnvguard(t, dir, "decrypt", encPath, "--env=prod", "--out", filepath.Join(dir, ".env"), "--yes")
	assert.Equal(t, 4, code, "prod decrypt without --force in CI must be exit code 4; output: %s", out)
}

func TestDecrypt_ProdNonInteractiveWithForce_Succeeds(t *testing.T) {
	dir := setupProject(t, "alice")
	c := loadConfigFor(t, dir)
	c.AddEnv("prod", "")
	c.Envs["prod"].RequireConfirm = true
	c.AddRecipient("prod", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=prod")
	require.Equal(t, 0, code)
	encPath := filepath.Join(dir, ".envguard", "envs", "prod.env.enc")
	out, code := runEnvguard(t, dir, "decrypt", encPath, "--env=prod", "--out", filepath.Join(dir, ".env"), "--yes", "--force")
	require.Equalf(t, 0, code, "expected success; output: %s", out)
}

func TestExec_ProdNonInteractiveFailsCode4(t *testing.T) {
	dir := setupProject(t, "alice")
	c := loadConfigFor(t, dir)
	c.AddEnv("prod", "")
	c.Envs["prod"].RequireConfirm = true
	c.AddRecipient("prod", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=prod")
	require.Equal(t, 0, code)
	// exec prod without force+yes in CI.
	out, code := runEnvguard(t, dir, "exec", "--env=prod", "--", "true")
	assert.Equal(t, 4, code, "expected exit 4; got output: %s", out)
	// exec prod with --force --yes succeeds.
	out, code = runEnvguard(t, dir, "exec", "--env=prod", "--force", "--yes", "--", "true")
	assert.Equal(t, 0, code, "expected success; output: %s", out)
}

func TestKeyAdd_MultiEnv(t *testing.T) {
	dir := setupProject(t, "alice")
	// Generate a second identity to use as bob.
	bobID, err := crypto.GenerateIdentity("bob")
	require.NoError(t, err)
	bobPubPath := filepath.Join(dir, "bob.pub")
	require.NoError(t, os.WriteFile(bobPubPath, []byte(bobID.Recipient().String()+"  # bob@laptop\n"), 0o644))
	// Add a staging env.
	c := loadConfigFor(t, dir)
	c.AddEnv("staging", "")
	c.AddRecipient("staging", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	// Add bob to all envs.
	out, code := runEnvguard(t, dir, "key", "add", bobPubPath)
	require.Equalf(t, 0, code, "output: %s", out)
	c2 := loadConfigFor(t, dir)
	for _, envName := range c2.EnvNames() {
		assert.Contains(t, c2.Envs[envName].Recipients, bobID.Recipient().String(),
			"bob must be in env %s", envName)
	}
	// Audit log should have key_add event.
	auditData, _ := os.ReadFile(filepath.Join(dir, ".envguard", "audit.log"))
	assert.Contains(t, string(auditData), "key_add")
}

func TestKeyAdd_SpecificEnv(t *testing.T) {
	dir := setupProject(t, "alice")
	bobID, err := crypto.GenerateIdentity("bob")
	require.NoError(t, err)
	bobPubPath := filepath.Join(dir, "bob.pub")
	require.NoError(t, os.WriteFile(bobPubPath, []byte(bobID.Recipient().String()), 0o644))
	c := loadConfigFor(t, dir)
	c.AddEnv("staging", "")
	c.AddRecipient("staging", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	out, code := runEnvguard(t, dir, "key", "add", bobPubPath, "--env=staging")
	require.Equalf(t, 0, code, "output: %s", out)
	c2 := loadConfigFor(t, dir)
	assert.Contains(t, c2.Envs["staging"].Recipients, bobID.Recipient().String())
	assert.NotContains(t, c2.Envs["dev"].Recipients, bobID.Recipient().String(),
		"bob must NOT be in dev (specific --env=staging)")
}

func TestKeyList_ShowsSelf(t *testing.T) {
	dir := setupProject(t, "alice")
	out, code := runEnvguard(t, dir, "key", "list")
	require.Equalf(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "(you)")
	assert.Contains(t, out, "alice")
}

func TestDiff_OnlyKeyNames(t *testing.T) {
	dir := setupProject(t, "alice")
	aPath := filepath.Join(dir, "a.env")
	require.NoError(t, os.WriteFile(aPath, []byte("FOO=secret_a\nBAR=common\n"), 0o600))
	bPath := filepath.Join(dir, "b.env")
	require.NoError(t, os.WriteFile(bPath, []byte("BAR=common\nBAZ=secret_b\n"), 0o600))
	out, code := runEnvguard(t, dir, "diff", aPath, bPath)
	require.Equalf(t, 0, code, "output: %s", out)
	// Must show key names.
	assert.Contains(t, out, "FOO")
	assert.Contains(t, out, "BAZ")
	// Must NOT show values.
	assert.NotContains(t, out, "secret_a")
	assert.NotContains(t, out, "secret_b")
}

func TestDiff_Identical(t *testing.T) {
	dir := setupProject(t, "alice")
	p := filepath.Join(dir, "x.env")
	require.NoError(t, os.WriteFile(p, []byte("FOO=bar\n"), 0o600))
	out, code := runEnvguard(t, dir, "diff", p, p)
	require.Equalf(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "no differences")
}

func TestRotate_KeyOldNoLongerDecrypts(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "SECRET=rotated-secret\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// Read current private key (will be old after rotate).
	oldKeyData, err := os.ReadFile(filepath.Join(dir, ".envguard", "keys", "envguard.key"))
	require.NoError(t, err)
	// Run rotate.
	out, code := runEnvguard(t, dir, "rotate", "--env=dev", "--yes")
	require.Equalf(t, 0, code, "rotate output: %s", out)
	// The new envguard.key exists and is 0600.
	newKeyPath := filepath.Join(dir, ".envguard", "keys", "envguard.key")
	info, err := os.Stat(newKeyPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	// Old key file exists.
	matches, _ := filepath.Glob(filepath.Join(dir, ".envguard", "keys", "envguard.key.old.*"))
	require.Len(t, matches, 1, "expected one old key file")
	// Verify the OLD key cannot decrypt the new .enc file.
	encPath := filepath.Join(dir, ".envguard", "envs", "dev.env.enc")
	ct, err := os.ReadFile(encPath)
	require.NoError(t, err)
	oldID, err := crypto.ParseIdentity(string(oldKeyData), "alice")
	require.NoError(t, err)
	_, derr := crypto.Decrypt(ct, oldID)
	require.Error(t, derr, "old key must NOT decrypt new ciphertext")
	newKeyData, err := os.ReadFile(newKeyPath)
	require.NoError(t, err)
	newID, err := crypto.ParseIdentity(string(newKeyData), "alice")
	require.NoError(t, err)
	plain, err := crypto.Decrypt(ct, newID)
	require.NoError(t, err, "new key MUST decrypt new ciphertext")
	assert.Equal(t, "SECRET=rotated-secret\n", string(plain))
	// Audit log must have rotate event.
	auditData, _ := os.ReadFile(filepath.Join(dir, ".envguard", "audit.log"))
	assert.Contains(t, string(auditData), "rotate")
}

func TestRotate_AllEnvs(t *testing.T) {
	dir := setupProject(t, "alice")
	c := loadConfigFor(t, dir)
	c.AddEnv("staging", "")
	c.AddRecipient("staging", c.Envs["dev"].Recipients[0])
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	// Encrypt both envs.
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	_, code = runEnvguard(t, dir, "encrypt", envPath, "--env=staging")
	require.Equal(t, 0, code)
	// Rotate all envs.
	out, code := runEnvguard(t, dir, "rotate", "--yes")
	require.Equalf(t, 0, code, "rotate output: %s", out)
	assert.Contains(t, out, "env dev")
	assert.Contains(t, out, "env staging")
}

func TestAudit_JSON(t *testing.T) {
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "FOO=bar\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// Run audit --json.
	cmd := exec.Command(envguardBinPath, "audit", "--json")
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	require.NoError(t, cmd.Run())
	// Parse each line as JSON.
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	require.NotEmpty(t, lines)
	for _, line := range lines {
		var e audit.Event
		err := json.Unmarshal([]byte(line), &e)
		require.NoErrorf(t, err, "line not valid JSON: %s", line)
	}
}

func TestList_ShowEnvsAndSelf(t *testing.T) {
	dir := setupProject(t, "alice")
	out, code := runEnvguard(t, dir, "list")
	require.Equalf(t, 0, code, "output: %s", out)
	assert.Contains(t, out, "env: dev")
	assert.Contains(t, out, "you can decrypt")
}

func TestVersion(t *testing.T) {
	dir := t.TempDir()
	out, code := runEnvguard(t, dir, "version")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "envguard")
}

func TestInit_DoesNotOverwriteExistingConfig(t *testing.T) {
	dir := setupProject(t, "alice")
	// Modify config to add a custom env.
	c := loadConfigFor(t, dir)
	c.AddEnv("custom", "")
	require.NoError(t, c.SaveAs(filepath.Join(dir, ".envguard", "config.yaml")))
	// Run init again.
	_, code := runEnvguard(t, dir, "init", "--name", "alice")
	require.Equal(t, 0, code)
	// Config must still have custom env.
	c2 := loadConfigFor(t, dir)
	require.Contains(t, c2.Envs, "custom", "init must not wipe existing config")
}

func TestExec_SignalPropagation(t *testing.T) {
	// Start envguard exec in background running a child that writes a marker
	// file when it receives SIGTERM. We send SIGTERM to envguard and verify
	// the child got it (envguard must forward signals).
	//
	// NOTE: We use `bash -c` (not sh) because dash does NOT interrupt the
	// foreground command on SIGTERM (it queues the trap until the command
	// returns). bash interrupts immediately, which is what we need to verify.
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping signal propagation test")
	}
	dir := setupProject(t, "alice")
	envPath := writeEnv(t, dir, "X=1\n")
	_, code := runEnvguard(t, dir, "encrypt", envPath, "--env=dev")
	require.Equal(t, 0, code)
	// Child script: install a SIGTERM handler that writes a marker file and
	// exits 15. Use `sleep 30 & wait` so bash interrupts the `wait` builtin
	// when SIGTERM arrives (running `sleep 30` in foreground would defer the
	// trap until sleep returns, which would defeat the test).
	markerReady := filepath.Join(dir, "ready")
	markerSignal := filepath.Join(dir, "got-signal")
	script := "trap 'touch " + markerSignal + "; exit 15' TERM; touch " + markerReady + "; sleep 30 & wait"
	cmd := exec.Command(envguardBinPath, "exec", "--env=dev", "--", "bash", "-c", script)
	cmd.Dir = dir
	cmd.Stdin = &bytes.Buffer{}
	cmd.Stdout = &bytes.Buffer{}
	cmd.Stderr = &bytes.Buffer{}
	require.NoError(t, cmd.Start())
	// Wait for child ready.
	require.Eventually(t, func() bool {
		_, err := os.Stat(markerReady)
		return err == nil
	}, 5*time.Second, 50*time.Millisecond)
	// Send SIGTERM to envguard.
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	// Wait for child to receive the signal (writes marker).
	require.Eventually(t, func() bool {
		_, err := os.Stat(markerSignal)
		return err == nil
	}, 5*time.Second, 50*time.Millisecond, "child did not receive forwarded SIGTERM")
	// Cleanup.
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
}
