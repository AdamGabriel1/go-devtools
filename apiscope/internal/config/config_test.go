package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandEnv(t *testing.T) {
	t.Setenv("APISCOPE_A", "valor")
	if got := ExpandEnv("x/${APISCOPE_A}/y"); got != "x/valor/y" {
		t.Errorf("got %q", got)
	}
	// Não definida: mantém o texto para que o erro fique visível.
	if got := ExpandEnv("${APISCOPE_NAO_EXISTE_123}"); got != "${APISCOPE_NAO_EXISTE_123}" {
		t.Errorf("got %q", got)
	}
}

func TestLoadDefaultsWhenMissingOrCorrupt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if cfg := Load(); cfg.TimeoutSeconds != 30 || cfg.MaxBodyStored != 1024 {
		t.Errorf("sem arquivo: %+v", cfg)
	}
	os.MkdirAll(filepath.Join(home, ".apiscope"), 0o700)
	os.WriteFile(filepath.Join(home, ".apiscope", "config.json"), []byte("{oops"), 0o600)
	if cfg := Load(); cfg.TimeoutSeconds != 30 {
		t.Errorf("corrompido: %+v", cfg)
	}
}

func TestLoadFillsZeroValues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".apiscope"), 0o700)
	os.WriteFile(filepath.Join(home, ".apiscope", "config.json"), []byte(`{"timeout_seconds":0,"max_display_mb":0}`), 0o600)
	cfg := Load()
	if cfg.TimeoutSeconds != 30 || cfg.MaxDisplayMB != 5 || cfg.MaxBodyStored != 1024 {
		t.Errorf("valores zero não corrigidos: %+v", cfg)
	}
}
