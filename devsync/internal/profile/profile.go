// Package profile parses and resolves profile manifests stored under
// ~/.devsync/profiles/<name>.yaml.
//
// A profile is a declarative manifest: it lists which dotfiles belong
// to it, where they should be installed on disk, whether they are
// sensitive (encrypted before push), and which hostnames are eligible.
// Hooks (currently only `post_restore`) run after `restore --all`.
package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// File is one entry in a profile manifest.
//
// Source is a path relative to the devsync store/ directory. Target is
// an absolute path (with ~ expansion done at restore time) on the
// machine where the profile is applied. Sensitive marks the file for
// age encryption before it leaves the local machine.
type File struct {
	Source    string `yaml:"source"    mapstructure:"source"`
	Target    string `yaml:"target"    mapstructure:"target"`
	Sensitive bool   `yaml:"sensitive" mapstructure:"sensitive"`
}

// Hooks is a small struct so we can grow it later (pre_restore, etc.).
type Hooks struct {
	PostRestore string `yaml:"post_restore" mapstructure:"post_restore"`
}

// Hosts filters a profile by hostname. Include is a whitelist; Exclude
// is a blacklist. Both optional; an empty Hosts means "applies everywhere".
type Hosts struct {
	Include []string `yaml:"include" mapstructure:"include"`
	Exclude []string `yaml:"exclude" mapstructure:"exclude"`
}

// Manifest is the in-memory shape of profiles/<name>.yaml.
type Manifest struct {
	Name  string `yaml:"-" mapstructure:"-"`
	Files []File `yaml:"files" mapstructure:"files"`
	Hooks Hooks  `yaml:"hooks" mapstructure:"hooks"`
	Hosts Hosts  `yaml:"hosts" mapstructure:"hosts"`
}

// ErrNotFound is returned when no manifest exists for the requested name.
var ErrNotFound = errors.New("profile manifest not found")

// ExpandTarget expands a leading ~ in Target to the user's home dir.
// It mirrors filepath.Expand but uses os.UserHomeDir so tests can
// redirect via $DEVSYNC_HOME-adjacent env vars if needed.
func ExpandTarget(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Load reads profiles/<name>.yaml from dir. dir is typically the
// devsync Manager.ProfilesDir().
func Load(dir, name string) (*Manifest, error) {
	path := filepath.Join(dir, name+".yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		return nil, fmt.Errorf("reading manifest %s: %w", path, err)
	}

	// yaml.Unmarshal is used directly: manifests are simple enough that
	// Viper's layered decoding isn't worth the extra dependency at this
	// layer. The mapstructure tags are kept so future migrations stay
	// source-compatible.
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing manifest %s: %w", path, err)
	}
	m.Name = name
	if m.Files == nil {
		m.Files = []File{}
	}
	if m.Hosts.Include == nil {
		m.Hosts.Include = []string{}
	}
	if m.Hosts.Exclude == nil {
		m.Hosts.Exclude = []string{}
	}
	return &m, nil
}

// List returns the names of all manifests found in dir, sorted. Each
// manifest is opened and validated; parse errors are surfaced as part
// of the returned slice of (name, err) tuples so the caller can render
// useful diagnostics instead of failing the whole listing.
type ListEntry struct {
	Name string
	Err  error
}

func List(dir string) ([]ListEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("listing profiles dir %s: %w", dir, err)
	}
	out := make([]ListEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasSuffix(n, ".yaml") && !strings.HasSuffix(n, ".yml") {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(n, ".yaml"), ".yml")
		// Verify it parses so the UI can show errors inline.
		_, err := Load(dir, base)
		out = append(out, ListEntry{Name: base, Err: err})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Save writes a manifest to profiles/<name>.yaml. Used by `devsync init`
// when seeding an example manifest, and by future `profile add` commands.
func Save(dir string, m *Manifest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating profiles dir: %w", err)
	}
	// Force the Name back out into the file path; the YAML struct
	// omits the Name field via yaml:"-".
	path := filepath.Join(dir, m.Name+".yaml")
	out, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("encoding manifest %s: %w", m.Name, err)
	}
	tmp, err := os.CreateTemp(dir, "."+m.Name+"-*.yaml")
	if err != nil {
		return fmt.Errorf("creating temp manifest: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return fmt.Errorf("writing manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp manifest: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("renaming manifest into place: %w", err)
	}
	return nil
}

// AppliesTo reports whether the manifest is eligible for the given
// hostname, applying Include / Exclude rules.
//
//   - If Include is non-empty, hostname must appear in it.
//   - If Exclude is non-empty, hostname must not appear in it.
//   - Otherwise (both empty) the manifest applies everywhere.
func (m *Manifest) AppliesTo(hostname string) bool {
	if len(m.Hosts.Include) > 0 && !contains(m.Hosts.Include, hostname) {
		return false
	}
	if len(m.Hosts.Exclude) > 0 && contains(m.Hosts.Exclude, hostname) {
		return false
	}
	return true
}

func contains(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}

// Validate performs basic structural checks on a parsed manifest. It is
// called by `profile show` and by `push`/`restore` to fail fast.
func (m *Manifest) Validate() error {
	seen := make(map[string]struct{}, len(m.Files))
	for i, f := range m.Files {
		if strings.TrimSpace(f.Source) == "" {
			return fmt.Errorf("files[%d].source is empty", i)
		}
		if strings.TrimSpace(f.Target) == "" {
			return fmt.Errorf("files[%d].target is empty", i)
		}
		if _, dup := seen[f.Source]; dup {
			return fmt.Errorf("files[%d].source %q appears more than once", i, f.Source)
		}
		seen[f.Source] = struct{}{}
	}
	return nil
}

// FindBySource returns the manifest entry with the given source path
// (relative to the store) and a boolean indicating presence.
func (m *Manifest) FindBySource(source string) (File, bool) {
	for _, f := range m.Files {
		if f.Source == source {
			return f, true
		}
	}
	return File{}, false
}

// FindByTarget returns the manifest entry whose Target matches the
// given absolute path.
func (m *Manifest) FindByTarget(target string) (File, bool) {
	for _, f := range m.Files {
		if f.Target == target {
			return f, true
		}
	}
	return File{}, false
}
