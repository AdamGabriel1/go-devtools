// Package migrakit aplica migrações SQL versionadas em um banco SQLite.
//
// Cada migração é um arquivo NNNN_nome.sql com duas seções:
//
//	-- +up
//	CREATE TABLE ...;
//	-- +down
//	DROP TABLE ...;
package migrakit

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Migracao é um arquivo de migração lido do disco.
type Migracao struct {
	Versao   int
	Nome     string
	Up, Down string
	Checksum string
	Arquivo  string
}

// Estado de uma migração em relação ao banco.
const (
	Pendente = "pendente"
	Aplicada = "aplicada"
	Alterada = "alterada" // aplicada, mas o arquivo mudou depois
	Ausente  = "ausente"  // aplicada, mas o arquivo sumiu da pasta
)

// Registro é uma linha do histórico em schema_migrations.
type Registro struct {
	Versao     int
	Nome       string
	Checksum   string
	AplicadaEm time.Time
}

var (
	nomeRe     = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)
	nomeNovoRe = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// Carregar lê e valida todas as migrações de uma pasta, em ordem de versão.
func Carregar(dir string) ([]Migracao, error) {
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var migs []Migracao
	vistas := map[int]string{}
	for _, e := range entradas {
		m := nomeRe.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			continue
		}
		versao, _ := strconv.Atoi(m[1])
		if outro, ok := vistas[versao]; ok {
			return nil, fmt.Errorf("versão duplicada %04d: %s e %s", versao, outro, e.Name())
		}
		vistas[versao] = e.Name()
		conteudo, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		up, down, err := separar(string(conteudo))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		soma := sha256.Sum256(conteudo)
		migs = append(migs, Migracao{
			Versao: versao, Nome: m[2], Up: up, Down: down,
			Checksum: hex.EncodeToString(soma[:]), Arquivo: e.Name(),
		})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].Versao < migs[j].Versao })
	return migs, nil
}

// separar divide o conteúdo nas seções +up e +down.
func separar(conteudo string) (up, down string, err error) {
	const marcaUp, marcaDown = "-- +up", "-- +down"
	i := strings.Index(conteudo, marcaUp)
	j := strings.Index(conteudo, marcaDown)
	if i < 0 || j < 0 || j < i {
		return "", "", errors.New("faltam as marcas '-- +up' e '-- +down' (nessa ordem)")
	}
	up = strings.TrimSpace(conteudo[i+len(marcaUp) : j])
	down = strings.TrimSpace(conteudo[j+len(marcaDown):])
	if up == "" {
		return "", "", errors.New("seção +up vazia")
	}
	return up, down, nil
}

// Banco controla a tabela de histórico e executa as migrações.
type Banco struct {
	db *sql.DB
}

// Abrir abre (ou cria) o arquivo SQLite e garante a tabela de histórico.
func Abrir(caminho string) (*Banco, error) {
	db, err := sql.Open("sqlite", caminho)
	if err != nil {
		return nil, err
	}
	// Uma conexão: SQLite aceita um escritor por vez, e evita "database is locked".
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS schema_migrations (
		versao INTEGER PRIMARY KEY,
		nome TEXT NOT NULL,
		checksum TEXT NOT NULL,
		aplicada_em TEXT NOT NULL)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Banco{db: db}, nil
}

func (b *Banco) Fechar() error { return b.db.Close() }

// Historico devolve o histórico registrado, por versão.
func (b *Banco) Historico() (map[int]Registro, error) {
	rows, err := b.db.Query(`SELECT versao, nome, checksum, aplicada_em FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]Registro{}
	for rows.Next() {
		var r Registro
		var em string
		if err := rows.Scan(&r.Versao, &r.Nome, &r.Checksum, &em); err != nil {
			return nil, err
		}
		r.AplicadaEm, _ = time.Parse(time.RFC3339, em)
		out[r.Versao] = r
	}
	return out, rows.Err()
}

// Estados devolve o estado de cada migração conhecida, mais as que estão só no banco.
type Situacao struct {
	Migracao *Migracao // nil se o arquivo sumiu
	Registro *Registro // nil se nunca foi aplicada
	Estado   string
}

// Situacoes cruza arquivos com o histórico do banco.
func (b *Banco) Situacoes(migs []Migracao) ([]Situacao, error) {
	hist, err := b.Historico()
	if err != nil {
		return nil, err
	}
	var out []Situacao
	vistas := map[int]bool{}
	for i := range migs {
		m := &migs[i]
		vistas[m.Versao] = true
		s := Situacao{Migracao: m}
		if r, ok := hist[m.Versao]; ok {
			rc := r
			s.Registro = &rc
			if r.Checksum != m.Checksum {
				s.Estado = Alterada
			} else {
				s.Estado = Aplicada
			}
		} else {
			s.Estado = Pendente
		}
		out = append(out, s)
	}
	for v, r := range hist {
		if !vistas[v] {
			rc := r
			out = append(out, Situacao{Registro: &rc, Estado: Ausente})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return versaoDe(out[i]) < versaoDe(out[j]) })
	return out, nil
}

func versaoDe(s Situacao) int {
	if s.Migracao != nil {
		return s.Migracao.Versao
	}
	return s.Registro.Versao
}

// Verificar devolve erro se alguma migração aplicada foi alterada ou removida.
// Up e Down sempre verificam antes de mexer no banco.
func (b *Banco) Verificar(migs []Migracao) error {
	sit, err := b.Situacoes(migs)
	if err != nil {
		return err
	}
	for _, s := range sit {
		switch s.Estado {
		case Alterada:
			return fmt.Errorf("migração %04d (%s) foi alterada depois de aplicada", s.Migracao.Versao, s.Migracao.Arquivo)
		case Ausente:
			return fmt.Errorf("migração %04d (%s) está aplicada no banco, mas o arquivo sumiu", s.Registro.Versao, s.Registro.Nome)
		}
	}
	return nil
}

// Up aplica as pendentes, em ordem, cada uma em sua transação. limite <= 0 = todas.
// Devolve as aplicadas nesta chamada.
func (b *Banco) Up(migs []Migracao, limite int) ([]Migracao, error) {
	if err := b.Verificar(migs); err != nil {
		return nil, err
	}
	sit, err := b.Situacoes(migs)
	if err != nil {
		return nil, err
	}
	var feitas []Migracao
	for _, s := range sit {
		if s.Estado != Pendente {
			continue
		}
		if limite > 0 && len(feitas) >= limite {
			break
		}
		m := *s.Migracao
		if err := b.executar(m.Up, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO schema_migrations (versao, nome, checksum, aplicada_em) VALUES (?, ?, ?, ?)`,
				m.Versao, m.Nome, m.Checksum, time.Now().UTC().Format(time.RFC3339))
			return err
		}); err != nil {
			return feitas, fmt.Errorf("%s: %w", m.Arquivo, err)
		}
		feitas = append(feitas, m)
	}
	return feitas, nil
}

// Down desfaz as últimas n migrações aplicadas (n <= 0 é tratado como 1).
// Devolve as revertidas, da mais recente para a mais antiga.
func (b *Banco) Down(migs []Migracao, n int) ([]Migracao, error) {
	if n <= 0 {
		n = 1
	}
	if err := b.Verificar(migs); err != nil {
		return nil, err
	}
	sit, err := b.Situacoes(migs)
	if err != nil {
		return nil, err
	}
	var aplicadas []Migracao
	for _, s := range sit {
		if s.Estado == Aplicada {
			aplicadas = append(aplicadas, *s.Migracao)
		}
	}
	var revertidas []Migracao
	for i := len(aplicadas) - 1; i >= 0 && len(revertidas) < n; i-- {
		m := aplicadas[i]
		if m.Down == "" {
			return revertidas, fmt.Errorf("%s não tem seção -- +down", m.Arquivo)
		}
		if err := b.executar(m.Down, func(tx *sql.Tx) error {
			_, err := tx.Exec(`DELETE FROM schema_migrations WHERE versao = ?`, m.Versao)
			return err
		}); err != nil {
			return revertidas, fmt.Errorf("%s: %w", m.Arquivo, err)
		}
		revertidas = append(revertidas, m)
	}
	return revertidas, nil
}

// Planejar devolve as migrações que up (ou down, com n) executaria, sem tocar no banco.
func (b *Banco) Planejar(migs []Migracao, direcao string, n int) ([]Migracao, error) {
	if err := b.Verificar(migs); err != nil {
		return nil, err
	}
	sit, err := b.Situacoes(migs)
	if err != nil {
		return nil, err
	}
	var out []Migracao
	if direcao == "up" {
		for _, s := range sit {
			if s.Estado == Pendente && (n <= 0 || len(out) < n) {
				out = append(out, *s.Migracao)
			}
		}
		return out, nil
	}
	if n <= 0 {
		n = 1
	}
	for i := len(sit) - 1; i >= 0 && len(out) < n; i-- {
		if sit[i].Estado == Aplicada {
			out = append(out, *sit[i].Migracao)
		}
	}
	return out, nil
}

func (b *Banco) executar(script string, registrar func(*sql.Tx) error) error {
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(script); err != nil {
		tx.Rollback()
		return err
	}
	if err := registrar(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Nova cria um arquivo de migração com o próximo número de versão.
func Nova(dir, nome string) (string, error) {
	if !nomeNovoRe.MatchString(nome) {
		return "", errors.New("nome deve conter apenas letras minúsculas, números e _")
	}
	migs, err := Carregar(dir)
	if err != nil {
		return "", err
	}
	proxima := 1
	if len(migs) > 0 {
		proxima = migs[len(migs)-1].Versao + 1
	}
	arquivo := filepath.Join(dir, fmt.Sprintf("%04d_%s.sql", proxima, nome))
	if err := os.WriteFile(arquivo, []byte("-- +up\n\n-- +down\n"), 0o644); err != nil {
		return "", err
	}
	return arquivo, nil
}
