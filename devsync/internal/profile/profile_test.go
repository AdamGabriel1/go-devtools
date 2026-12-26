package profile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AdamGabriel1/go-devtools/devsync/internal/profile"
)

// writeYAML is a tiny helper used by tests in this package to create
// a manifest file on disk.
func writeYAML(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
}

func TestLoadMinimalManifest(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "work.yaml", `files:
  - source: bashrc
    target: ~/.bashrc
  - source: ssh_config
    target: ~/.ssh/config
    sensitive: true
hooks:
  post_restore: scripts/post_restore.sh
`)
	m, err := profile.Load(dir, "work")
	require.NoError(t, err)
	require.NotNil(t, m)
	assert.Equal(t, "work", m.Name)
	require.Len(t, m.Files, 2)
	assert.Equal(t, "bashrc", m.Files[0].Source)
	assert.Equal(t, "~/.bashrc", m.Files[0].Target)
	assert.False(t, m.Files[0].Sensitive)
	assert.True(t, m.Files[1].Sensitive)
	assert.Equal(t, "scripts/post_restore.sh", m.Hooks.PostRestore)
}

func TestLoadMissingReturnsErrNotFound(t *testing.T) {
	dir := t.TempDir()
	_, err := profile.Load(dir, "nope")
	assert.ErrorIs(t, err, profile.ErrNotFound)
}

func TestLoadInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "bad.yaml", `files: [unclosed`)
	_, err := profile.Load(dir, "bad")
	require.Error(t, err)
}

func TestManifestAppliesTo(t *testing.T) {
	cases := []struct {
		name     string
		manifest profile.Manifest
		host     string
		want     bool
	}{
		{name: "empty hosts always apply",
			manifest: profile.Manifest{}, host: "anything", want: true},
		{name: "include matches",
			manifest: profile.Manifest{Hosts: profile.Hosts{Include: []string{"work-laptop"}}}, host: "work-laptop", want: true},
		{name: "include does not match",
			manifest: profile.Manifest{Hosts: profile.Hosts{Include: []string{"work-laptop"}}}, host: "home", want: false},
		{name: "exclude filters out",
			manifest: profile.Manifest{Hosts: profile.Hosts{Exclude: []string{"work-desktop"}}}, host: "work-desktop", want: false},
		{name: "exclude keeps others",
			manifest: profile.Manifest{Hosts: profile.Hosts{Exclude: []string{"work-desktop"}}}, host: "work-laptop", want: true},
		{name: "include + exclude both apply",
			manifest: profile.Manifest{Hosts: profile.Hosts{Include: []string{"work-laptop"}, Exclude: []string{"bad-laptop"}}}, host: "work-laptop", want: true},
		{name: "include + exclude both reject",
			manifest: profile.Manifest{Hosts: profile.Hosts{Include: []string{"work-laptop"}, Exclude: []string{"work-laptop"}}}, host: "work-laptop", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.manifest.AppliesTo(tc.host)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateDetectsDuplicateSource(t *testing.T) {
	m := &profile.Manifest{
		Files: []profile.File{
			{Source: "bashrc", Target: "~/.bashrc"},
			{Source: "bashrc", Target: "~/.zshrc"},
		},
	}
	err := m.Validate()
	assert.Error(t, err)
}

func TestValidateDetectsEmptyFields(t *testing.T) {
	m := &profile.Manifest{
		Files: []profile.File{
			{Source: "", Target: "~/.bashrc"},
		},
	}
	err := m.Validate()
	assert.Error(t, err)
}

func TestValidateAcceptsValidManifest(t *testing.T) {
	m := &profile.Manifest{
		Files: []profile.File{
			{Source: "bashrc", Target: "~/.bashrc"},
			{Source: "vimrc", Target: "~/.vimrc", Sensitive: true},
		},
	}
	assert.NoError(t, m.Validate())
}

func TestFindBySourceAndTarget(t *testing.T) {
	m := &profile.Manifest{
		Files: []profile.File{
			{Source: "bashrc", Target: "~/.bashrc"},
			{Source: "vimrc", Target: "~/.vimrc"},
		},
	}
	f, ok := m.FindBySource("vimrc")
	require.True(t, ok)
	assert.Equal(t, "~/.vimrc", f.Target)

	_, ok = m.FindBySource("missing")
	assert.False(t, ok)

	f, ok = m.FindByTarget("~/.bashrc")
	require.True(t, ok)
	assert.Equal(t, "bashrc", f.Source)
}

func TestListProfiles(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "alpha.yaml", `files: []`)
	writeYAML(t, dir, "beta.yaml", `files: []`)
	writeYAML(t, dir, "broken.yaml", `files: [unclosed`)
	writeYAML(t, dir, "notyaml.txt", `garbage`)

	entries, err := profile.List(dir)
	require.NoError(t, err)
	require.Len(t, entries, 3) // alpha, beta, broken (txt excluded)
	// Should be sorted.
	assert.Equal(t, "alpha", entries[0].Name)
	assert.Equal(t, "beta", entries[1].Name)
	assert.Equal(t, "broken", entries[2].Name)
	// broken's Err should be non-nil.
	assert.Error(t, entries[2].Err)
}

func TestListProfilesOnMissingDir(t *testing.T) {
	entries, err := profile.List(t.TempDir() + "/does-not-exist")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestSaveRoundtrip(t *testing.T) {
	dir := t.TempDir()
	m := &profile.Manifest{
		Name: "work",
		Files: []profile.File{
			{Source: "bashrc", Target: "~/.bashrc"},
			{Source: "ssh_config", Target: "~/.ssh/config", Sensitive: true},
		},
	}
	require.NoError(t, profile.Save(dir, m))
	loaded, err := profile.Load(dir, "work")
	require.NoError(t, err)
	assert.Equal(t, m.Name, loaded.Name)
	require.Len(t, loaded.Files, 2)
	assert.True(t, loaded.Files[1].Sensitive)
}

func TestExpandTarget(t *testing.T) {
	cases := []struct {
		in   string
		home string
		want string
	}{
		{in: "~", home: "/home/u", want: "/home/u"},
		{in: "~/foo", home: "/home/u", want: "/home/u/foo"},
		{in: "~\\bar", home: "/home/u", want: "/home/u/bar"},
		{in: "/abs/path", home: "/home/u", want: "/abs/path"},
		{in: "relative", home: "/home/u", want: "relative"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := profile.ExpandTarget(tc.in, tc.home)
			assert.Equal(t, tc.want, got)
		})
	}
}
