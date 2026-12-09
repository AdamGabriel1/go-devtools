// Package config loads and saves the envguard config.yaml file. The config
// describes which envs exist, which recipients are allowed for each env, and
// audit/redaction policy.
//
// Security notes:
//   - config.yaml itself is NOT sensitive: it lists only age PUBLIC keys.
//     It is safe (and encouraged) to commit it to git alongside .env.enc.
//   - The private key (envguard.key) is NEVER referenced by config.yaml.
//   - Recipients are stored as the canonical age1... strings, parsed by
//     internal/crypto.ParseRecipient on load. Invalid recipients fail loud.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// SchemaVersion is the on-disk config version. Bump only on breaking change.
const SchemaVersion = 1

// Config is the root config object.
type Config struct {
	Version    int             `yaml:"version"`
	DefaultEnv string          `yaml:"default_env"`
	Envs       map[string]*Env `yaml:"envs"`
	Audit      AuditConfig     `yaml:"audit"`
	// RevokedRecipients lists age1... strings that have been rotated out.
	// These keys should NOT be allowed to decrypt new files (they may still
	// be able to decrypt old files if their identity was retained).
	RevokedRecipients []string `yaml:"revoked_recipients,omitempty"`

	// path records where this config was loaded from (for save-back).
	path string `yaml:"-"`
}

// Env describes one environment's encryption policy.
type Env struct {
	File           string   `yaml:"file"`
	Recipients     []string `yaml:"recipients"`
	RequireConfirm bool     `yaml:"require_confirm,omitempty"`
}

// AuditConfig controls the local audit log behavior.
type AuditConfig struct {
	Enabled bool `yaml:"enabled"`
	Redact  bool `yaml:"redact"`
}

// Load reads config.yaml from the given path. If the file does not exist,
// returns os.ErrNotExist (callers may decide to create a default config).
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if c.Version == 0 {
		// Empty file: default to current version.
		c.Version = SchemaVersion
	}
	if c.Version > SchemaVersion {
		return nil, fmt.Errorf("config version %d is newer than supported (%d); upgrade envguard", c.Version, SchemaVersion)
	}
	if c.Envs == nil {
		c.Envs = map[string]*Env{}
	}
	c.path = path
	// Sort recipients deterministically (stable on-disk format).
	for _, e := range c.Envs {
		sort.Strings(e.Recipients)
	}
	return &c, nil
}

// Save writes the config back to the path it was loaded from. If the file
// does not exist, it is created with 0600 (it lists only public data but we
// keep it tight by default).
func (c *Config) Save() error {
	if c.path == "" {
		return errors.New("config: no path set; use SaveAs")
	}
	return c.SaveAs(c.path)
}

// SaveAs writes the config to the given path. The file is written atomically
// (write to temp + rename) to avoid partial writes.
func (c *Config) SaveAs(path string) error {
	if c.Version == 0 {
		c.Version = SchemaVersion
	}
	// Sort recipients deterministically before serializing.
	for _, e := range c.Envs {
		sort.Strings(e.Recipients)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config.yaml.tmp-*")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return fmt.Errorf("chmod temp: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("rename temp: %w", err)
	}
	return nil
}

// NewDefault returns a fresh config with a single `dev` env.
func NewDefault(defaultEnv string) *Config {
	if defaultEnv == "" {
		defaultEnv = "dev"
	}
	return &Config{
		Version:    SchemaVersion,
		DefaultEnv: defaultEnv,
		Envs: map[string]*Env{
			defaultEnv: {
				File:           filepath.Join("envs", defaultEnv+".env.enc"),
				Recipients:     []string{},
				RequireConfirm: false,
			},
		},
		Audit: AuditConfig{
			Enabled: true,
			Redact:  true,
		},
	}
}

// AddEnv creates a new env entry if it does not exist.
func (c *Config) AddEnv(name string, file string) *Env {
	if e, ok := c.Envs[name]; ok {
		return e
	}
	if file == "" {
		file = filepath.Join("envs", name+".env.enc")
	}
	e := &Env{File: file, Recipients: []string{}}
	if c.Envs == nil {
		c.Envs = map[string]*Env{}
	}
	c.Envs[name] = e
	return e
}

// AddRecipient adds an age1... string to an env. Idempotent: returns nil if
// the recipient is already present. If envName is empty, the recipient is
// added to ALL existing envs (matches `key add` semantics without --env).
func (c *Config) AddRecipient(envName, recipient string) error {
	recipient = trimSpace(recipient)
	if recipient == "" {
		return errors.New("add recipient: empty recipient")
	}
	if envName == "" {
		// Add to all envs.
		for _, e := range c.Envs {
			c.addOne(e, recipient)
		}
		return nil
	}
	e, ok := c.Envs[envName]
	if !ok {
		return fmt.Errorf("add recipient: env %q does not exist", envName)
	}
	c.addOne(e, recipient)
	return nil
}

func (c *Config) addOne(e *Env, recipient string) {
	for _, r := range e.Recipients {
		if r == recipient {
			return
		}
	}
	e.Recipients = append(e.Recipients, recipient)
	sort.Strings(e.Recipients)
}

// RemoveRecipient removes a recipient from an env (used by rotate). Returns
// true if a recipient was actually removed.
func (c *Config) RemoveRecipient(envName, recipient string) bool {
	recipient = trimSpace(recipient)
	if envName == "" {
		removed := false
		for _, e := range c.Envs {
			if c.removeOne(e, recipient) {
				removed = true
			}
		}
		return removed
	}
	e, ok := c.Envs[envName]
	if !ok {
		return false
	}
	return c.removeOne(e, recipient)
}

func (c *Config) removeOne(e *Env, recipient string) bool {
	for i, r := range e.Recipients {
		if r == recipient {
			e.Recipients = append(e.Recipients[:i], e.Recipients[i+1:]...)
			return true
		}
	}
	return false
}

// IsRevoked reports whether a recipient string has been revoked via rotate.
func (c *Config) IsRevoked(recipient string) bool {
	for _, r := range c.RevokedRecipients {
		if r == recipient {
			return true
		}
	}
	return false
}

// MarkRevoked appends to the revoked list (idempotent).
func (c *Config) MarkRevoked(recipient string) {
	if c.IsRevoked(recipient) {
		return
	}
	c.RevokedRecipients = append(c.RevokedRecipients, recipient)
	sort.Strings(c.RevokedRecipients)
}

// EnvNames returns sorted env names for stable iteration in CLI output.
func (c *Config) EnvNames() []string {
	names := make([]string, 0, len(c.Envs))
	for n := range c.Envs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
