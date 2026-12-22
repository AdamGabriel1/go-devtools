package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Doc é um arquivo pronto para ser gravado no índice.
type Doc struct {
	Path    string
	Ext     string
	Size    int64
	MtimeNS int64
	Hash    uint64
	Content string
}

// Meta é o estado persistido de um arquivo, usado para decidir reindexação.
type Meta struct {
	Size    int64
	MtimeNS int64
	Hash    int64
}

// Batch agrupa as alterações de um ciclo, aplicadas numa única transação.
type Batch struct {
	Upserts []Doc    // conteúdo novo ou alterado: reindexa o FTS
	Touches []Doc    // só metadados mudaram: Content é ignorado
	Deletes []string // caminhos removidos do disco
}

// SearchOptions controla a busca.
type SearchOptions struct {
	Exts  []string
	Limit int
}

// Hit é um resultado de busca.
type Hit struct {
	Path    string
	Ext     string
	Score   float64 // bm25: valores menores são mais relevantes
	Snippet string  // trecho com [[ e ]] marcando os termos encontrados
}

// Stats resume o estado do índice.
type Stats struct {
	Files       int64
	SourceBytes int64
	IndexBytes  int64
	LastIndexed time.Time
	ByExt       map[string]int64
}

// Store encapsula o banco SQLite com FTS5.
type Store struct {
	db *sql.DB
}

// Open abre (ou cria) o banco em modo WAL e aplica o esquema.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)",
		dbPath,
	)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("abrir banco: %w", err)
	}
	// Uma única conexão serializa escritas e evita SQLITE_BUSY dentro do processo.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("aplicar esquema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close fecha a conexão com o banco.
func (s *Store) Close() error {
	return s.db.Close()
}

// Snapshot devolve o estado atual de todos os arquivos indexados, indexado por caminho.
func (s *Store) Snapshot(ctx context.Context) (map[string]Meta, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime_ns, hash FROM files`)
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	defer rows.Close()

	out := make(map[string]Meta)
	for rows.Next() {
		var p string
		var m Meta
		if err := rows.Scan(&p, &m.Size, &m.MtimeNS, &m.Hash); err != nil {
			return nil, fmt.Errorf("snapshot scan: %w", err)
		}
		out[p] = m
	}
	return out, rows.Err()
}

// Apply grava o lote inteiro numa única transação.
func (s *Store) Apply(ctx context.Context, b Batch) error {
	if len(b.Upserts) == 0 && len(b.Touches) == 0 && len(b.Deletes) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("iniciar transação: %w", err)
	}
	defer tx.Rollback()

	up, err := tx.PrepareContext(ctx, `
		INSERT INTO files (path, ext, size, mtime_ns, hash, content, indexed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			ext        = excluded.ext,
			size       = excluded.size,
			mtime_ns   = excluded.mtime_ns,
			hash       = excluded.hash,
			content    = excluded.content,
			indexed_at = excluded.indexed_at`)
	if err != nil {
		return fmt.Errorf("preparar upsert: %w", err)
	}
	defer up.Close()

	touch, err := tx.PrepareContext(ctx, `UPDATE files SET size = ?, mtime_ns = ? WHERE path = ?`)
	if err != nil {
		return fmt.Errorf("preparar touch: %w", err)
	}
	defer touch.Close()

	del, err := tx.PrepareContext(ctx, `DELETE FROM files WHERE path = ?`)
	if err != nil {
		return fmt.Errorf("preparar delete: %w", err)
	}
	defer del.Close()

	now := time.Now().Unix()
	for _, d := range b.Upserts {
		if _, err := up.ExecContext(ctx, d.Path, d.Ext, d.Size, d.MtimeNS, int64(d.Hash), d.Content, now); err != nil {
			return fmt.Errorf("upsert %s: %w", d.Path, err)
		}
	}
	for _, d := range b.Touches {
		if _, err := touch.ExecContext(ctx, d.Size, d.MtimeNS, d.Path); err != nil {
			return fmt.Errorf("touch %s: %w", d.Path, err)
		}
	}
	for _, p := range b.Deletes {
		if _, err := del.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("delete %s: %w", p, err)
		}
	}
	return tx.Commit()
}

// BuildMatch transforma texto livre numa expressão MATCH segura.
// Cada termo vira uma frase entre aspas, com aspas internas duplicadas,
// e os termos são combinados com AND implícito. Assim, caracteres como
// "-", ":" ou "(" digitados pelo usuário não quebram a sintaxe do FTS5.
func BuildMatch(query string) string {
	fields := strings.Fields(query)
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, `"`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	return strings.Join(parts, " ")
}

// Search executa a busca FTS5 ordenada por relevância bm25 com snippets destacados.
func (s *Store) Search(ctx context.Context, query string, opt SearchOptions) ([]Hit, error) {
	match := BuildMatch(query)
	if match == "" {
		return nil, nil
	}

	args := []any{match}
	where := "files_fts MATCH ?"
	if len(opt.Exts) > 0 {
		ph := make([]string, len(opt.Exts))
		for i, e := range opt.Exts {
			ph[i] = "?"
			args = append(args, e)
		}
		where += " AND f.ext IN (" + strings.Join(ph, ",") + ")"
	}

	limit := opt.Limit
	if limit <= 0 {
		limit = 20
	}
	args = append(args, limit)

	q := `
		SELECT f.path, f.ext, bm25(files_fts), snippet(files_fts, 0, '[[', ']]', '…', 16)
		FROM files_fts
		JOIN files f ON f.id = files_fts.rowid
		WHERE ` + where + `
		ORDER BY bm25(files_fts)
		LIMIT ?`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("busca: %w", err)
	}
	defer rows.Close()

	var hits []Hit
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.Path, &h.Ext, &h.Score, &h.Snippet); err != nil {
			return nil, fmt.Errorf("busca scan: %w", err)
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// Content devolve o texto indexado de um arquivo; ok é false se ele não está no índice.
func (s *Store) Content(ctx context.Context, path string) (text string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT content FROM files WHERE path = ?`, path).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("conteúdo: %w", err)
	}
	return text, true, nil
}

// Stats devolve contagens, tamanhos e distribuição por extensão.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	var last sql.NullInt64

	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(size), 0), MAX(indexed_at) FROM files`,
	).Scan(&st.Files, &st.SourceBytes, &last)
	if err != nil {
		return st, fmt.Errorf("stats totais: %w", err)
	}
	if last.Valid {
		st.LastIndexed = time.Unix(last.Int64, 0)
	}

	err = s.db.QueryRowContext(ctx,
		`SELECT (SELECT page_count FROM pragma_page_count) * (SELECT page_size FROM pragma_page_size)`,
	).Scan(&st.IndexBytes)
	if err != nil {
		return st, fmt.Errorf("stats tamanho: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT ext, COUNT(*) FROM files GROUP BY ext ORDER BY COUNT(*) DESC`)
	if err != nil {
		return st, fmt.Errorf("stats extensões: %w", err)
	}
	defer rows.Close()

	st.ByExt = make(map[string]int64)
	for rows.Next() {
		var ext string
		var n int64
		if err := rows.Scan(&ext, &n); err != nil {
			return st, fmt.Errorf("stats scan: %w", err)
		}
		st.ByExt[ext] = n
	}
	return st, rows.Err()
}
