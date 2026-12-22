// Package store gerencia a persistência do apiscope em SQLite (modernc.org/sqlite,
// puro Go, sem CGO) em modo WAL: histórico de requisições e coleções favoritas.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound é retornado quando não há registro com o id informado.
var ErrNotFound = errors.New("registro não encontrado")

// HistoryEntry é uma requisição executada registrada no histórico.
// URL, ReqHeadersJSON e ReqBody guardam o modelo digitado (com ${VAR}, sem
// valores expandidos), para que segredos não fiquem gravados em texto puro.
// Body e HeadersJSON são a resposta recebida.
type HistoryEntry struct {
	ID             int64     `json:"id"`
	TS             time.Time `json:"ts"`
	Method         string    `json:"method"`
	URL            string    `json:"url"`
	Status         int       `json:"status"`
	DurationMS     int64     `json:"duration_ms"`
	SizeBytes      int64     `json:"size_bytes"`
	BodyPreview    string    `json:"body_preview"`
	Body           string    `json:"body"`
	HeadersJSON    string    `json:"headers_json"`
	ReqHeadersJSON string    `json:"req_headers_json"`
	ReqBody        string    `json:"req_body"`
}

// Collection é uma requisição favoritada, agrupada por nome de coleção.
type Collection struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Method      string    `json:"method"`
	URL         string    `json:"url"`
	HeadersJSON string    `json:"headers_json"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
}

// Store encapsula o acesso ao banco SQLite.
type Store struct {
	db *sql.DB
}

// schema contém o DDL completo executado na abertura.
const schema = `
CREATE TABLE IF NOT EXISTS history (
        id             INTEGER PRIMARY KEY AUTOINCREMENT,
        ts             DATETIME NOT NULL,
        method         TEXT    NOT NULL,
        url            TEXT    NOT NULL,
        status         INTEGER NOT NULL DEFAULT 0,
        duration_ms    INTEGER NOT NULL DEFAULT 0,
        size_bytes     INTEGER NOT NULL DEFAULT 0,
        body_preview   TEXT    NOT NULL DEFAULT '',
        body           TEXT    NOT NULL DEFAULT '',
        headers_json   TEXT    NOT NULL DEFAULT '{}',
        req_headers_json TEXT  NOT NULL DEFAULT '{}',
        req_body       TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_history_ts ON history (ts DESC);

CREATE TABLE IF NOT EXISTS collections (
        id          INTEGER PRIMARY KEY AUTOINCREMENT,
        name        TEXT NOT NULL,
        method      TEXT NOT NULL,
        url         TEXT NOT NULL,
        headers_json TEXT NOT NULL DEFAULT '{}',
        body        TEXT NOT NULL DEFAULT '',
        created_at  DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_collections_name ON collections (name);
`

// historyColumns lista colunas adicionadas depois da versão 1.0; bancos antigos
// recebem cada uma com ALTER TABLE ao abrir.
var historyColumns = []struct{ name, def string }{
	{"req_headers_json", "TEXT NOT NULL DEFAULT '{}'"},
	{"req_body", "TEXT NOT NULL DEFAULT ''"},
}

// Open abre (ou cria) o banco no caminho informado, habilitando WAL.
// O diretório pai é criado automaticamente se não existir.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("criando diretório do banco: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("abrindo banco: %w", err)
	}
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000"} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("aplicando %q: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("criando esquema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	restrictFiles(path)
	return &Store{db: db}, nil
}

// migrate adiciona as colunas que faltam em uma tabela history criada por versão anterior.
func migrate(db *sql.DB) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info('history')`)
	if err != nil {
		return fmt.Errorf("lendo colunas do histórico: %w", err)
	}
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return fmt.Errorf("lendo colunas do histórico: %w", err)
		}
		have[n] = true
	}
	rows.Close()
	for _, c := range historyColumns {
		if have[c.name] {
			continue
		}
		if _, err := db.Exec(fmt.Sprintf("ALTER TABLE history ADD COLUMN %s %s", c.name, c.def)); err != nil {
			return fmt.Errorf("migrando coluna %s: %w", c.name, err)
		}
	}
	return nil
}

// restrictFiles restringe o banco (e os arquivos WAL) ao dono: o histórico
// pode conter respostas sensíveis.
func restrictFiles(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(p, 0o600) // ignora ausentes
	}
}

// Close fecha a conexão com o banco.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

const historyCols = `id, ts, method, url, status, duration_ms, size_bytes, body_preview, body, headers_json, req_headers_json, req_body`

// scanHistory lê uma linha de histórico nas colunas historyCols.
func scanHistory(sc interface{ Scan(...any) error }, h *HistoryEntry) error {
	return sc.Scan(&h.ID, &h.TS, &h.Method, &h.URL, &h.Status, &h.DurationMS,
		&h.SizeBytes, &h.BodyPreview, &h.Body, &h.HeadersJSON, &h.ReqHeadersJSON, &h.ReqBody)
}

// InsertHistory grava uma requisição executada e devolve o id gerado.
func (s *Store) InsertHistory(h HistoryEntry) (int64, error) {
	if h.TS.IsZero() {
		h.TS = time.Now()
	}
	r, err := s.db.Exec(
		`INSERT INTO history (ts, method, url, status, duration_ms, size_bytes, body_preview, body, headers_json, req_headers_json, req_body)
                 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.TS, h.Method, h.URL, h.Status, h.DurationMS, h.SizeBytes, h.BodyPreview, h.Body, h.HeadersJSON,
		h.ReqHeadersJSON, h.ReqBody,
	)
	if err != nil {
		return 0, fmt.Errorf("inserindo histórico: %w", err)
	}
	return r.LastInsertId()
}

// GetHistory devolve uma entrada do histórico pelo id.
func (s *Store) GetHistory(id int64) (HistoryEntry, error) {
	row := s.db.QueryRow(`SELECT `+historyCols+` FROM history WHERE id = ?`, id)
	var h HistoryEntry
	err := scanHistory(row, &h)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, fmt.Errorf("buscando histórico %d: %w", id, err)
	}
	return h, nil
}

// ListHistory devolve as últimas entradas do histórico (mais novas primeiro).
func (s *Store) ListHistory(limit int) ([]HistoryEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT `+historyCols+` FROM history ORDER BY ts DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("listando histórico: %w", err)
	}
	defer rows.Close()

	var out []HistoryEntry
	for rows.Next() {
		var h HistoryEntry
		if err := scanHistory(rows, &h); err != nil {
			return nil, fmt.Errorf("lendo histórico: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// InsertCollection salva (favorita) uma requisição em uma coleção.
func (s *Store) InsertCollection(c Collection) (int64, error) {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	r, err := s.db.Exec(
		`INSERT INTO collections (name, method, url, headers_json, body, created_at)
                 VALUES (?, ?, ?, ?, ?, ?)`,
		c.Name, c.Method, c.URL, c.HeadersJSON, c.Body, c.CreatedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("inserindo coleção: %w", err)
	}
	return r.LastInsertId()
}

// ListCollections devolve todas as coleções ordenadas por nome.
func (s *Store) ListCollections() ([]Collection, error) {
	rows, err := s.db.Query(
		`SELECT id, name, method, url, headers_json, body, created_at
                 FROM collections ORDER BY name COLLATE NOCASE, id`,
	)
	if err != nil {
		return nil, fmt.Errorf("listando coleções: %w", err)
	}
	defer rows.Close()

	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Name, &c.Method, &c.URL, &c.HeadersJSON, &c.Body, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("lendo coleções: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCollection devolve uma coleção pelo id.
func (s *Store) GetCollection(id int64) (Collection, error) {
	row := s.db.QueryRow(
		`SELECT id, name, method, url, headers_json, body, created_at
                 FROM collections WHERE id = ?`, id,
	)
	var c Collection
	err := row.Scan(&c.ID, &c.Name, &c.Method, &c.URL, &c.HeadersJSON, &c.Body, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("buscando coleção %d: %w", id, err)
	}
	return c, nil
}

// DeleteCollection remove uma coleção pelo id.
func (s *Store) DeleteCollection(id int64) error {
	r, err := s.db.Exec(`DELETE FROM collections WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("removendo coleção %d: %w", id, err)
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
