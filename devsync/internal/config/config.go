// Package config defines the on-disk layout of ~/.devsync/ and the
// structures persisted in config.yaml.
//
// A Config value represents the user's machine-local configuration: which
// remote to sync against, which profile is currently active, and which age
// identity is used to decrypt sensitive files.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// Sensible default permissions for the devsync home directory and the
// private identity file. Files restored as sensitive get 0600 too.
const (
	DirMode      = 0o755
	FileMode     = 0o644
	SecretMode   = 0o600
	StoreDirMode = 0o755
)

// ErrNotInitialized is returned when an operation is attempted before
// `devsync init` has been run on this machine.
var ErrNotInitialized = errors.New(
	"~/.devsync not initialized — run `devsync init` first",
)

// Remote describes how to talk to the canonical store of dotfiles. Only
// the "git" backend is implemented in this version; the structure leaves
// room for an "s3" backend to be added later without breaking the
// config file format.
type Remote struct {
	Type   string `mapstructure:"type"   yaml:"type"`   // "git" | "s3"
	URL    string `mapstructure:"url"    yaml:"url"`    // git URL or bucket endpoint
	Branch string `mapstructure:"branch" yaml:"branch"` // git branch (default: main)
}

// AgeConfig points at the local age identity file and the recipient
// (public key) used to encrypt sensitive files before they leave the
// machine.
type Age struct {
	IdentityFile string `mapstructure:"identity_file" yaml:"identity_file"`
	Recipient    string `mapstructure:"recipient"     yaml:"recipient"`
}

// Config mirrors ~/.devsync/config.yaml exactly. Fields use mapstructure
// tags because Viper decodes into them.
type Config struct {
	Remote        Remote `mapstructure:"remote"         yaml:"remote"`
	ActiveProfile string `mapstructure:"active_profile" yaml:"active_profile"`
	Age           Age    `mapstructure:"age"             yaml:"age"`
	MachineID     string `mapstructure:"machine_id"     yaml:"machine_id"`
}

// Manager owns the devsync home directory and provides load/save helpers
// for config.yaml. It is deliberately a thin wrapper around the filesystem
// so tests can substitute a temp directory.
type Manager struct {
	// HomeDir is the devsync root, normally ~/.devsync.
	HomeDir string
}

// Default returns a Manager rooted at ~/.devsync (resolved against HOME
// on Unix and USERPROFILE on Windows). The directory is not created
// here; call EnsureInit to materialise it.
func Default() (*Manager, error) {
	home, err := userHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolving user home dir: %w", err)
	}
	return &Manager{HomeDir: filepath.Join(home, ".devsync")}, nil
}

// userHomeDir is a small wrapper that respects $DEVSYNC_HOME so tests can
// redirect the whole tree at a temp directory without touching $HOME.
func userHomeDir() (string, error) {
	if v := os.Getenv("DEVSYNC_HOME"); v != "" {
		return v, nil
	}
	if runtime.GOOS == "windows" {
		if h := os.Getenv("USERPROFILE"); h != "" {
			return h, nil
		}
	}
	return os.UserHomeDir()
}

// New returns a Manager pinned at HomeDir. Useful for tests.
func New(homeDir string) *Manager {
	return &Manager{HomeDir: homeDir}
}

// Path returns a path under the devsync home directory, joined safely
// with the OS separator. e.g. m.Path("config.yaml") -> ~/.devsync/config.yaml
func (m *Manager) Path(parts ...string) string {
	return filepath.Join(append([]string{m.HomeDir}, parts...)...)
}

// ConfigFile returns the absolute path of config.yaml.
func (m *Manager) ConfigFile() string { return m.Path("config.yaml") }

// ProfilesDir returns the path of the profiles/ directory.
func (m *Manager) ProfilesDir() string { return m.Path("profiles") }

// StoreDir returns the path of store/ (the canonical source of truth).
func (m *Manager) StoreDir() string { return m.Path("store") }

// StateFile returns the path of state.json.
func (m *Manager) StateFile() string { return m.Path("state.json") }

// BackupsDir returns the path of backups/.
func (m *Manager) BackupsDir() string { return m.Path("backups") }

// KeysDir returns the path of keys/ (private age identity lives here).
func (m *Manager) KeysDir() string { return m.Path("keys") }

// LogFile returns the path of devsync.log.
func (m *Manager) LogFile() string { return m.Path("devsync.log") }

// IsInitialized reports whether the devsync home directory exists and
// contains a config.yaml. It is the cheap precondition check commands run
// before touching state.
func (m *Manager) IsInitialized() bool {
	info, err := os.Stat(m.ConfigFile())
	return err == nil && !info.IsDir()
}

// EnsureInit creates the standard directory layout under HomeDir and
// writes an initial config.yaml. It is idempotent: existing files are
// preserved. When machineID is empty a fresh UUIDv4 is generated.
//
// remoteURL and branch may be empty to leave the remote block unset for
// later.
func (m *Manager) EnsureInit(remoteURL, branch, machineID string) error {
	for _, dir := range []string{
		m.HomeDir, m.ProfilesDir(), m.StoreDir(),
		m.BackupsDir(), m.KeysDir(),
	} {
		if err := os.MkdirAll(dir, DirMode); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	// Restrict keys dir so the age identity stays private even if the
	// rest of the devsync tree is shared.
	if err := os.Chmod(m.KeysDir(), 0o700); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("chmod keys dir: %w", err)
	}

	// If a config already exists, preserve user-set fields (machine_id,
	// active_profile, age.recipient) and only fill in the blanks.
	if existing, err := m.Load(); err == nil && existing != nil {
		// Only fill in machineID if it was missing.
		if existing.MachineID == "" {
			if machineID == "" {
				machineID = uuid.NewString()
			}
			existing.MachineID = machineID
		}
		// Update remote URL/branch only if caller provided them.
		if remoteURL != "" {
			existing.Remote.URL = remoteURL
		}
		if branch != "" {
			existing.Remote.Branch = branch
		}
		if existing.Remote.Type == "" {
			existing.Remote.Type = "git"
		}
		if existing.Remote.Branch == "" {
			existing.Remote.Branch = defaultBranch(branch)
		}
		if existing.Age.IdentityFile == "" {
			existing.Age.IdentityFile = m.Path("keys", "age.key")
		}
		return m.Save(*existing)
	}

	// First-time init: generate a fresh machineID if not supplied.
	if machineID == "" {
		machineID = uuid.NewString()
	}
	cfg := Config{
		Remote: Remote{
			Type:   "git",
			URL:    remoteURL,
			Branch: defaultBranch(branch),
		},
		ActiveProfile: "",
		Age: Age{
			IdentityFile: m.Path("keys", "age.key"),
			Recipient:    "", // filled by EnsureAgeKey
		},
		MachineID: machineID,
	}
	return m.Save(cfg)
}

// defaultBranch returns "main" when branch is empty.
func defaultBranch(b string) string {
	if strings.TrimSpace(b) == "" {
		return "main"
	}
	return b
}

// Load reads config.yaml into a Config. It returns ErrNotInitialized if
// the file is missing.
func (m *Manager) Load() (*Config, error) {
	if !m.IsInitialized() {
		return nil, ErrNotInitialized
	}
	v := viper.New()
	v.SetConfigFile(m.ConfigFile())
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", m.ConfigFile(), err)
	}
	var c Config
	if err := v.Unmarshal(&c); err != nil {
		return nil, fmt.Errorf("decoding config: %w", err)
	}
	return &c, nil
}

// Save writes config.yaml atomically. It writes a temporary file then
// renames it into place to avoid leaving a half-written config if the
// process is interrupted.
func (m *Manager) Save(c Config) error {
	// Marshal directly to yaml — we keep the mapstructure tags only for
	// Viper's Unmarshal path on Load, but for writing a plain yaml.v3
	// encoder is simpler and matches the user-edited format.
	out, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("encoding config: %w", err)
	}

	tmp, err := os.CreateTemp(m.HomeDir, ".config-*.yaml")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // best-effort cleanup if rename fails

	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return fmt.Errorf("writing config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp config: %w", err)
	}
	if err := os.Chmod(tmpName, FileMode); err != nil {
		return fmt.Errorf("chmod config: %w", err)
	}
	if err := os.Rename(tmpName, m.ConfigFile()); err != nil {
		return fmt.Errorf("renaming config into place: %w", err)
	}
	return nil
}

// SetActiveProfile updates config.yaml's active_profile key.
func (m *Manager) SetActiveProfile(name string) error {
	cfg, err := m.Load()
	if err != nil {
		return err
	}
	cfg.ActiveProfile = name
	return m.Save(*cfg)
}
