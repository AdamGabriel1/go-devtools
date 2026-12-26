// Package config carrega a configuração do apiscope e resolve variáveis de
// ambiente usadas em URLs e headers (ex.: https://api.example.com/${USER_ID}).
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Config representa o arquivo ~/.apiscope/config.json.
type Config struct {
	TimeoutSeconds int               `json:"timeout_seconds"`
	MaxDisplayMB   int64             `json:"max_display_mb"`
	MaxBodyStored  int64             `json:"max_body_stored_kb"`
	DefaultHeaders map[string]string `json:"default_headers"`
	DBPath         string            `json:"db_path"`
}

// Default devolve a configuração padrão da ferramenta.
func Default() Config {
	return Config{
		TimeoutSeconds: 30,
		MaxDisplayMB:   5,
		MaxBodyStored:  1024, // 1 MB de corpo guardado por entrada do histórico
		DefaultHeaders: map[string]string{},
		DBPath:         "",
	}
}

// Dir devolve o diretório de dados do apiscope (~/.apiscope).
func Dir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".apiscope"
	}
	return filepath.Join(home, ".apiscope")
}

// Load lê o arquivo de configuração; em caso de erro (arquivo ausente ou
// corrompido) retorna os padrões. Nunca entra em pânico.
func Load() Config {
	cfg := Default()
	data, err := os.ReadFile(filepath.Join(Dir(), "config.json"))
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default()
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 30
	}
	if cfg.MaxDisplayMB <= 0 {
		cfg.MaxDisplayMB = 5
	}
	if cfg.MaxBodyStored <= 0 {
		cfg.MaxBodyStored = 1024
	}
	return cfg
}

// DBFile resolve o caminho do banco SQLite (config explícita ou padrão).
func (c Config) DBFile() string {
	if c.DBPath != "" {
		return c.DBPath
	}
	return filepath.Join(Dir(), "apiscope.db")
}

// MaxDisplayBytes devolve o limite de exibição da resposta, em bytes.
func (c Config) MaxDisplayBytes() int64 {
	return c.MaxDisplayMB * 1024 * 1024
}

// MaxBodyStoredBytes devolve o limite de corpo persistido no histórico.
func (c Config) MaxBodyStoredBytes() int64 {
	return c.MaxBodyStored * 1024
}

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// vars são os segredos carregados do SecretVault. Ficam fora do ambiente do
// processo para que uma chave chamada PATH ou HTTP_PROXY não mude o programa.
var vars map[string]string

// SetVars define valores com prioridade sobre o ambiente. Chame só na partida.
func SetVars(v map[string]string) { vars = v }

// ExpandEnv substitui ${VAR} pelo segredo carregado ou pela variável de ambiente.
// Variáveis não definidas são mantidas como estão, para que o erro fique visível.
func ExpandEnv(s string) string {
	return envRe.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}")
		if v, ok := vars[name]; ok {
			return v
		}
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return m
	})
}
