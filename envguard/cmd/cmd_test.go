package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/envguard/internal/audit"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/config"
	"github.com/AdamGabriel1/go-devtools/envguard/internal/crypto"
)

func TestResolvePaths(t *testing.T) {
	p := ResolvePaths("/tmp/proj")
	assert.Equal(t, "/tmp/proj/.envguard", p.Guard)
	assert.Equal(t, "/tmp/proj/.envguard/keys", p.Keys)
	assert.Equal(t, "/tmp/proj/.envguard/envs", p.Envs)
	assert.Equal(t, "/tmp/proj/.envguard/config.yaml", p.Config)
	assert.Equal(t, "/tmp/proj/.envguard/audit.log", p.Audit)
	assert.Equal(t, "/tmp/proj/.envguard/keys/envguard.key", p.PrivKey)
}

func TestExitError_Error(t *testing.T) {
	ee := NewExitMsg(3, "key missing")
	assert.Equal(t, "key missing", ee.Error())
	assert.Equal(t, 3, ee.Code)

	ee2 := NewExit(0, nil)
	assert.Equal(t, "exit 0", ee2.Error())
}

func TestNewExit_NilErr(t *testing.T) {
	ee := NewExit(2, nil)
	require.NotNil(t, ee)
	assert.Equal(t, 2, ee.Code)
	assert.Nil(t, ee.Err)
}

func TestParsePubKeyFile_PlainKey(t *testing.T) {
	r, c := parsePubKeyFile("age1xyxy1234\n")
	assert.Equal(t, "age1xyxy1234", r)
	assert.Equal(t, "", c)
}

func TestParsePubKeyFile_WithComment(t *testing.T) {
	r, c := parsePubKeyFile("age1xyxy1234  # alice@laptop\n")
	assert.Equal(t, "age1xyxy1234", r)
	assert.Equal(t, "alice@laptop", c)
}

func TestParsePubKeyFile_SkipsCommentsAndBlankLines(t *testing.T) {
	input := `# This is alice's public key

age1abc  # alice

# end
`
	r, c := parsePubKeyFile(input)
	assert.Equal(t, "age1abc", r)
	assert.Equal(t, "alice", c)
}

func TestParsePubKeyFile_Empty(t *testing.T) {
	r, c := parsePubKeyFile("")
	assert.Equal(t, "", r)
	assert.Equal(t, "", c)
}

func TestOptionalComment(t *testing.T) {
	assert.Equal(t, "\n", optionalComment(""))
	assert.Equal(t, "  # alice\n", optionalComment("alice"))
}

func TestShortFingerprint(t *testing.T) {
	assert.Equal(t, "age1…wxyz", shortFingerprint("age1somelongkeywxyz"))
	assert.Equal(t, "short", shortFingerprint("short"))
}

func TestOutFileDisplay(t *testing.T) {
	p := &Paths{}
	got := outFileDisplay(p, nil, "prod")
	assert.Equal(t, ".envguard/envs/prod.env.enc", got)
}

func TestDirOfFile(t *testing.T) {
	assert.Equal(t, "/tmp", dirOfFile("/tmp/file.txt"))
	assert.Equal(t, ".", dirOfFile("file.txt"))
	assert.Equal(t, "/", dirOfFile("/file.txt"))
}

func TestAtomicWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")
	err := atomicWriteFile(path, []byte("hello"), 0o600)
	require.NoError(t, err)
	data, _ := os.ReadFile(path)
	assert.Equal(t, "hello", string(data))
	info, _ := os.Stat(path)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestAtomicWriteFile_CreatesDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "deep", "out.txt")
	err := atomicWriteFile(path, []byte("x"), 0o600)
	require.NoError(t, err)
	_, err = os.Stat(path)
	require.NoError(t, err)
}

func TestFileExists(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "exists.txt")
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	assert.True(t, fileExists(p))
	assert.False(t, fileExists(filepath.Join(dir, "nope.txt")))
}

func TestDefaultUserName(t *testing.T) {
	t.Setenv("USER", "bob")
	assert.Equal(t, "bob", defaultUserName())
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "charlie")
	assert.Equal(t, "charlie", defaultUserName())
}

func TestStripSeparator(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, stripSeparator([]string{"--", "a", "b"}))
	// The first "--" is removed even if it's not leading.
	assert.Equal(t, []string{"a", "b"}, stripSeparator([]string{"a", "--", "b"}))
	assert.Equal(t, []string{"a", "b"}, stripSeparator([]string{"a", "b"}))
}

func TestUI_NoColor(t *testing.T) {
	root := &cobra.Command{}
	root.PersistentFlags().Bool("no-color", true, "")
	root.PersistentFlags().Bool("verbose", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	ui := NewUI(root)
	assert.True(t, ui.NoColor)
}

func TestUI_Printf(t *testing.T) {
	var buf bytes.Buffer
	ui := &UI{Out: &buf, NoColor: true}
	ui.Printf("hello %s", "world")
	assert.Equal(t, "hello world\n", buf.String())
}

func TestUI_VerbosefGoesToStderr(t *testing.T) {
	var errBuf bytes.Buffer
	ui := &UI{Err: &errBuf, Verbose: true}
	ui.Verbosef("hello %s", "verbose")
	assert.Equal(t, "hello verbose\n", errBuf.String())
}

func TestUI_VerbosefSuppressedWhenNotVerbose(t *testing.T) {
	var errBuf bytes.Buffer
	ui := &UI{Err: &errBuf, Verbose: false}
	ui.Verbosef("should not appear")
	assert.Empty(t, errBuf.String())
}

func TestUI_Errorf(t *testing.T) {
	var errBuf bytes.Buffer
	ui := &UI{Err: &errBuf}
	ui.Errorf("bad %s", "thing")
	assert.Equal(t, "error: bad thing\n", errBuf.String())
}

func TestUI_Successf_NoColor(t *testing.T) {
	var outBuf bytes.Buffer
	ui := &UI{Out: &outBuf, NoColor: true}
	ui.Successf("encrypted %s", "file")
	assert.Equal(t, "OK encrypted file\n", outBuf.String())
}

func TestUI_Successf_WithColor(t *testing.T) {
	var outBuf bytes.Buffer
	ui := &UI{Out: &outBuf, NoColor: false}
	ui.Successf("done")
	assert.Contains(t, outBuf.String(), "done")
	assert.Contains(t, outBuf.String(), "\x1b[32m") // green
}

func TestUI_Warnf_WithColor(t *testing.T) {
	var errBuf bytes.Buffer
	ui := &UI{Err: &errBuf, NoColor: false}
	ui.Warnf("careful")
	assert.Contains(t, errBuf.String(), "careful")
	assert.Contains(t, errBuf.String(), "\x1b[33m") // yellow
}

func TestUI_Print(t *testing.T) {
	var outBuf bytes.Buffer
	ui := &UI{Out: &outBuf}
	ui.Print("a", "b", "c")
	assert.Equal(t, "a b c\n", outBuf.String())
}

func TestLoadConfig_MissingReturnsExitValidation(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	_, err := loadConfig(p)
	require.Error(t, err)
	var ee *ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, ExitValidation, ee.Code)
}

func TestLoadIdentity_MissingReturnsExitCrypto(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	_, err := loadIdentity(p)
	require.Error(t, err)
	var ee *ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, ExitCrypto, ee.Code)
}

func TestLoadRecipients_UnknownEnv(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Guard, 0o755))
	cfg := "version: 1\ndefault_env: dev\nenvs:\n  dev:\n    file: envs/dev.env.enc\n    recipients: []\n"
	require.NoError(t, os.WriteFile(p.Config, []byte(cfg), 0o600))
	c, err := loadConfig(p)
	require.NoError(t, err)
	_, rerr := loadRecipients(c, "nope")
	require.Error(t, rerr)
}

func TestLoadRecipients_InvalidRecipient(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Guard, 0o755))
	cfg := `version: 1
default_env: dev
envs:
  dev:
    file: envs/dev.env.enc
    recipients:
      - not-valid
`
	require.NoError(t, os.WriteFile(p.Config, []byte(cfg), 0o600))
	c, err := loadConfig(p)
	require.NoError(t, err)
	_, rerr := loadRecipients(c, "dev")
	require.Error(t, rerr)
}

func TestLoadRecipients_NoRecipients(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Guard, 0o755))
	cfg := `version: 1
default_env: dev
envs:
  dev:
    file: envs/dev.env.enc
    recipients: []
`
	require.NoError(t, os.WriteFile(p.Config, []byte(cfg), 0o600))
	c, err := loadConfig(p)
	require.NoError(t, err)
	_, rerr := loadRecipients(c, "dev")
	require.Error(t, rerr)
}

func TestLoadRecipients_ValidRecipient(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Guard, 0o755))
	id, _ := crypto.GenerateIdentity("alice")
	cfg := "version: 1\ndefault_env: dev\nenvs:\n  dev:\n    file: envs/dev.env.enc\n    recipients:\n      - " + id.Recipient().String() + "\n"
	require.NoError(t, os.WriteFile(p.Config, []byte(cfg), 0o600))
	c, err := loadConfig(p)
	require.NoError(t, err)
	recipients, rerr := loadRecipients(c, "dev")
	require.NoError(t, rerr)
	require.Len(t, recipients, 1)
	assert.Equal(t, id.Recipient().String(), recipients[0].String())
}

func newTestConfig(t *testing.T) *config.Config {
	c := config.NewDefault("dev")
	c.AddEnv("staging", "")
	c.AddRecipient("dev", "age1fake")
	c.AddRecipient("staging", "age1fake")
	return c
}

func TestResolveEnvName(t *testing.T) {
	c := newTestConfig(t)
	env, err := resolveEnvName(c, "")
	require.NoError(t, err)
	assert.Equal(t, "dev", env)

	env, err = resolveEnvName(c, "staging")
	require.NoError(t, err)
	assert.Equal(t, "staging", env)

	c2 := *c
	c2.DefaultEnv = ""
	_, err = resolveEnvName(&c2, "")
	require.Error(t, err)
}

func TestEnvFile(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	c := newTestConfig(t)
	path, err := envFile(p, c, "dev")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(path, "envs/dev.env.enc"))

	_, err = envFile(p, c, "nope")
	require.Error(t, err)
}

func TestEnvFile_AbsolutePath(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	c := newTestConfig(t)
	c.Envs["dev"].File = "/abs/path.enc"
	path, err := envFile(p, c, "dev")
	require.NoError(t, err)
	assert.Equal(t, "/abs/path.enc", path)
}

func TestEnvFile_EmptyFile(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	c := newTestConfig(t)
	c.Envs["dev"].File = ""
	_, err := envFile(p, c, "dev")
	require.Error(t, err)
}

func TestIsInteractive(t *testing.T) {
	_ = isInteractive()
}

func TestAuditLog_NilSafe(t *testing.T) {
	auditLog(nil, audit.Event{Kind: audit.KindInit, Env: "dev"})
}

func TestOpenAudit_DisabledReturnsNil(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	c := newTestConfig(t)
	c.Audit.Enabled = false
	l := openAudit(p, c)
	assert.Nil(t, l)
}

func TestLookupPubComment_NoKeysDir(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	_, ok := lookupPubComment(p, "age1xxx")
	assert.False(t, ok)
}

func TestLookupPubComment_FindsMatch(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	require.NoError(t, os.MkdirAll(p.Keys, 0o755))
	id, _ := crypto.GenerateIdentity("alice")
	pub := id.Recipient().String()
	require.NoError(t, os.WriteFile(filepath.Join(p.Keys, "alice.pub"),
		[]byte(pub+"  # alice\n"), 0o644))
	c, ok := lookupPubComment(p, pub)
	require.True(t, ok)
	assert.Equal(t, "alice", c)
}

func TestIsUsageError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{errors.New("unknown flag --foo"), true},
		{errors.New("invalid argument count"), true},
		{errors.New("requires at least 2 args"), true},
		{errors.New("unknown command \"foo\""), true},
		{errors.New("accepts 1 arg(s)"), true},
		{errors.New("crypto failed"), false},
		{errors.New("config not found"), false},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, isUsageError(c.err), "input: %v", c.err)
	}
}

func TestPadRight(t *testing.T) {
	assert.Equal(t, "abc  ", padRight("abc", 5))
	assert.Equal(t, "abc", padRight("abc", 3))
	assert.Equal(t, "abc", padRight("abc", 2))
}

func TestFindPubNameForRecipient_NoDir(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	assert.Equal(t, "", findPubNameForRecipient(p, "age1nonexistent"))
}

func TestFindPubNameForRecipient_FindsMatch(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	require.NoError(t, os.MkdirAll(p.Keys, 0o755))
	id, _ := crypto.GenerateIdentity("alice")
	pub := id.Recipient().String()
	require.NoError(t, os.WriteFile(filepath.Join(p.Keys, "alice.pub"),
		[]byte(pub+"  # alice\n"), 0o644))
	// Another .pub file with a different key.
	otherID, _ := crypto.GenerateIdentity("bob")
	require.NoError(t, os.WriteFile(filepath.Join(p.Keys, "bob.pub"),
		[]byte(otherID.Recipient().String()+"\n"), 0o644))
	got := findPubNameForRecipient(p, pub)
	assert.Equal(t, "alice", got)
}

func TestFindPubNameForRecipient_NoMatch(t *testing.T) {
	p := ResolvePaths(t.TempDir())
	require.NoError(t, os.MkdirAll(p.Keys, 0o755))
	id, _ := crypto.GenerateIdentity("alice")
	require.NoError(t, os.WriteFile(filepath.Join(p.Keys, "alice.pub"),
		[]byte(id.Recipient().String()+"\n"), 0o644))
	got := findPubNameForRecipient(p, "age1nonexistent")
	assert.Equal(t, "", got)
}

func TestTrunc(t *testing.T) {
	assert.Equal(t, "hello_world", trunc("hello_world", 20))
	assert.Equal(t, "hello", trunc("hello", 5))
	assert.Equal(t, "hell…", trunc("hello_world", 5))
	assert.Equal(t, "abc", trunc("abc", 5))
}

func TestLoadConfig_NewerVersionRejected(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Guard, 0o755))
	require.NoError(t, os.WriteFile(p.Config, []byte("version: 99\ndefault_env: dev\n"), 0o600))
	_, err := loadConfig(p)
	require.Error(t, err)
	var ee *ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, ExitValidation, ee.Code)
}

func TestExecute_VersionCommand(t *testing.T) {
	root := newRootCmd()
	root.SetArgs([]string{"version"})
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&bytes.Buffer{})
	require.NoError(t, root.Execute())
	assert.Contains(t, buf.String(), "envguard")
}

func TestLoadIdentity_MalformedKey(t *testing.T) {
	dir := t.TempDir()
	p := ResolvePaths(dir)
	require.NoError(t, os.MkdirAll(p.Keys, 0o755))
	require.NoError(t, os.WriteFile(p.PrivKey, []byte("not-an-age-key"), 0o600))
	_, err := loadIdentity(p)
	require.Error(t, err)
	var ee *ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, ExitCrypto, ee.Code)
}
