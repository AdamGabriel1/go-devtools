package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestRequestFieldsRoundTrip(t *testing.T) {
	s := openTestDB(t)
	id, err := s.InsertHistory(HistoryEntry{
		Method: "POST", URL: "https://x/${ID}", ReqHeadersJSON: `{"Authorization":"Bearer ${TOKEN}"}`,
		ReqBody: `{"a":"${V}"}`, Body: `{"resp":1}`, HeadersJSON: `{"Content-Type":["application/json"]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.GetHistory(id)
	if err != nil {
		t.Fatal(err)
	}
	if h.ReqHeadersJSON != `{"Authorization":"Bearer ${TOKEN}"}` || h.ReqBody != `{"a":"${V}"}` || h.Body != `{"resp":1}` {
		t.Errorf("campos divergentes: %+v", h)
	}
}

// Um banco criado pela versão 1.0 (sem as colunas req_*) ganha as colunas ao abrir
// e mantém as linhas antigas.
func TestMigratesOldHistoryTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE history (id INTEGER PRIMARY KEY AUTOINCREMENT, ts DATETIME NOT NULL,
		method TEXT NOT NULL, url TEXT NOT NULL, status INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0,
		size_bytes INTEGER NOT NULL DEFAULT 0, body_preview TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '',
		headers_json TEXT NOT NULL DEFAULT '{}');
		INSERT INTO history (ts, method, url, body) VALUES (?, 'GET', 'https://old', '{}')`, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open em banco antigo: %v", err)
	}
	defer s.Close()
	list, err := s.ListHistory(10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListHistory após migração: %v, len=%d", err, len(list))
	}
	if list[0].ReqHeadersJSON != "{}" || list[0].URL != "https://old" {
		t.Errorf("linha antiga: %+v", list[0])
	}
}

func TestDBFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// O arquivo principal existe e não é legível por outros usuários.
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, err=%v", mode, err)
	}
	info := statMode(t, path)
	if info&0o077 != 0 {
		t.Errorf("permissão do banco = %o, want 0600", info)
	}
}
