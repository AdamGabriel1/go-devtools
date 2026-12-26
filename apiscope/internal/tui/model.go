// Package tui implementa a interface de terminal do apiscope com Bubble Tea
// (Model/Update/View), abas Response/Headers/History/Collections, formulário
// de requisição, busca incremental e favoritos em coleções.
package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/httpc"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

// Tab identifica a aba ativa.
type Tab int

const (
	TabResponse Tab = iota
	TabHeaders
	TabHistory
	TabCollections
)

// Mode é o modo de interação atual da TUI.
type Mode int

const (
	ModeBrowse   Mode = iota // modo normal
	ModeForm                 // editando a requisição
	ModeSearch               // busca incremental na resposta
	ModeSaveColl             // digitando o nome da coleção (favoritar)
)

// Methods suportados, ciclados com ctrl+o no formulário.
var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// Model é o estado completo da aplicação (padrão Bubble Tea).
type Model struct {
	st  *store.Store
	cfg config.Config

	tab  Tab
	mode Mode

	// Formulário de requisição.
	methodIdx int
	urlInput  textinput.Model
	headerTA  textarea.Model
	bodyTA    textarea.Model
	formFocus int // 0=URL, 1=headers, 2=body

	// Busca incremental.
	searchInput textinput.Model

	// Nome da coleção ao favoritar.
	collInput     textinput.Model
	pendingHistID int64

	// Requisição em curso.
	spinner  spinner.Model
	loading  bool
	cancelFn context.CancelFunc

	// Resposta corrente.
	result     *httpc.Result
	histID     int64  // id no histórico da resposta exibida
	rawContent string // conteúdo puro do viewport (sem filtro)

	vp viewport.Model

	histTable table.Model
	collTable table.Model

	history     []store.HistoryEntry
	collections []store.Collection

	width, height int
	status        string
	statusKind    string // "", "ok", "warn", "err"
}

// New cria o Model inicializado, pronto para rodar o programa.
func New(st *store.Store, cfg config.Config) Model {
	m := Model{st: st, cfg: cfg, tab: TabResponse, mode: ModeBrowse}

	ti := textinput.New()
	ti.Placeholder = "https://api.example.com/endpoint"
	ti.Prompt = "▸ "
	m.urlInput = ti
	m.urlInput.Focus()

	ht := textarea.New()
	ht.Placeholder = "Authorization: Bearer ${API_TOKEN}\nAccept: application/json"
	ht.CharLimit = 8192
	ht.SetHeight(3)
	ht.ShowLineNumbers = false
	m.headerTA = ht

	bt := textarea.New()
	bt.Placeholder = `{"chave": "valor"}`
	bt.CharLimit = 1 << 20
	bt.SetHeight(5)
	bt.ShowLineNumbers = false
	m.bodyTA = bt

	si := textinput.New()
	si.Placeholder = "filtrar linhas da resposta..."
	si.Prompt = "/"
	m.searchInput = si

	ci := textinput.New()
	ci.Placeholder = "nome da coleção (ex.: favoritos)"
	ci.Prompt = "★ "
	m.collInput = ci

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	m.spinner = sp

	m.histTable = newHistTable()
	m.collTable = newCollTable()

	m.status = "pronto — ctrl+n para montar uma requisição"
	m.statusKind = ""
	return m
}

// newHistTable monta a tabela de histórico.
func newHistTable() table.Model {
	cols := []table.Column{
		{Title: "ID", Width: 6},
		{Title: "Quando", Width: 10},
		{Title: "Método", Width: 7},
		{Title: "Status", Width: 7},
		{Title: "ms", Width: 8},
		{Title: "URL", Width: 40},
	}
	return newTable(cols)
}

// newCollTable monta a tabela de coleções.
func newCollTable() table.Model {
	cols := []table.Column{
		{Title: "ID", Width: 6},
		{Title: "Coleção", Width: 20},
		{Title: "Método", Width: 7},
		{Title: "URL", Width: 40},
	}
	return newTable(cols)
}

func newTable(cols []table.Column) table.Model {
	t := table.New(
		table.WithColumns(cols),
		table.WithFocused(true),
		table.WithHeight(8),
	)
	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(colorDim).
		BorderBottom(true).
		Bold(false)
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("0")).
		Background(colorPrimary).
		Bold(false)
	t.SetStyles(s)
	return t
}

// parseHeaders converte o texto do formulário (linhas "Chave: valor") em mapa.
// Linhas malformadas ou vazias são ignoradas silenciosamente.
func parseHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// nextMethod cicla para o próximo método HTTP.
func nextMethod(idx int) int {
	return (idx + 1) % len(Methods)
}

// selectedHistory devolve a entrada de histórico selecionada na tabela.
func (m Model) selectedHistory() (store.HistoryEntry, bool) {
	if len(m.history) == 0 {
		return store.HistoryEntry{}, false
	}
	row := m.histTable.Cursor()
	if row < 0 || row >= len(m.history) {
		row = 0
	}
	// As linhas da tabela seguem a mesma ordem de m.history.
	return m.history[row], true
}

// selectedCollection devolve a coleção selecionada na tabela.
func (m Model) selectedCollection() (store.Collection, bool) {
	if len(m.collections) == 0 {
		return store.Collection{}, false
	}
	row := m.collTable.Cursor()
	if row < 0 || row >= len(m.collections) {
		row = 0
	}
	return m.collections[row], true
}
