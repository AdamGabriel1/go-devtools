package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/httpc"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/runner"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

// requestDoneMsg chega quando a requisição HTTP termina (com sucesso ou erro).
type requestDoneMsg struct {
	res    *httpc.Result
	histID int64
}

// listMsg chega após recarregar histórico/coleções do banco.
type listMsg struct {
	history     []store.HistoryEntry
	collections []store.Collection
}

// statusMsg atualiza a barra de status.
type statusMsg struct {
	text string
	kind string
}

// Init não dispara nada por padrão; o histórico é carregado no primeiro resize.
func (m Model) Init() tea.Cmd { return nil }

// Update é o coração da TUI: roteia mensagens e teclas por modo/aba.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeComponents()
		return m, m.reloadLists()

	case tea.KeyMsg:
		return m.handleKey(msg)

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case requestDoneMsg:
		return m.handleRequestDone(msg)

	case listMsg:
		m.history = msg.history
		m.collections = msg.collections
		m.syncHistTable()
		m.syncCollTable()
		return m, nil

	case statusMsg:
		m.status, m.statusKind = msg.text, msg.kind
		return m, nil
	}

	return m, nil
}

// handleKey roteia teclas conforme o modo atual.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.mode {
	case ModeForm:
		return m.updateForm(msg)
	case ModeSearch:
		return m.updateSearch(msg)
	case ModeSaveColl:
		return m.updateSaveColl(msg)
	default:
		return m.updateBrowse(msg)
	}
}

// updateBrowse trata teclas no modo normal.
func (m Model) updateBrowse(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+q", "q":
		if m.loading {
			return m, nil // q não sai durante loading; use esc para cancelar
		}
		return m, tea.Quit

	case "esc":
		if m.loading && m.cancelFn != nil {
			m.cancelFn() // cancelamento via context.Context
			m.cancelFn = nil
			return m, statusCmd("cancelando requisição...", "warn")
		}
		return m, nil

	case "tab":
		m.tab = (m.tab + 1) % 4
		return m, nil
	case "shift+tab":
		m.tab = (m.tab + 3) % 4
		return m, nil
	case "1":
		m.tab = TabResponse
		return m, nil
	case "2":
		m.tab = TabHeaders
		return m, nil
	case "3":
		m.tab = TabHistory
		return m, nil
	case "4":
		m.tab = TabCollections
		return m, nil

	case "ctrl+n":
		m.mode = ModeForm
		m.formFocus = 0
		m.urlInput.Focus()
		m.headerTA.Blur()
		m.bodyTA.Blur()
		return m, nil

	case "ctrl+s", "/":
		if m.tab != TabResponse {
			return m, statusCmd("busca disponível apenas na aba Response", "warn")
		}
		m.mode = ModeSearch
		m.searchInput.Focus()
		m.searchInput.SetValue("")
		return m, textinput.Blink

	case "ctrl+f":
		if m.tab == TabHistory {
			h, ok := m.selectedHistory()
			if !ok {
				return m, statusCmd("histórico vazio — nada para favoritar", "warn")
			}
			m.mode = ModeSaveColl
			m.pendingHistID = h.ID
			m.collInput.SetValue("")
			m.collInput.Focus()
			return m, textinput.Blink
		}
		return m, statusCmd("posicione-se na aba History para favoritar", "warn")

	case "ctrl+r", "enter":
		if m.tab == TabCollections {
			c, ok := m.selectedCollection()
			if !ok {
				return m, statusCmd("nenhuma coleção selecionada", "warn")
			}
			return m.reexecute(c)
		}
		if m.tab == TabHistory && key == "enter" {
			h, ok := m.selectedHistory()
			if ok {
				return m.reexecuteFromHistory(h)
			}
		}
		return m, nil
	}

	// Navegação das tabelas.
	if m.tab == TabHistory {
		var cmd tea.Cmd
		m.histTable, cmd = m.histTable.Update(msg)
		return m, cmd
	}
	if m.tab == TabCollections {
		var cmd tea.Cmd
		m.collTable, cmd = m.collTable.Update(msg)
		return m, cmd
	}

	// No viewport (Response/Headers): pgup/pgdn e rolagem.
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

// updateForm trata teclas no formulário de requisição.
func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.mode = ModeBrowse
		return m, statusCmd("edição cancelada", "")

	case "ctrl+e":
		return m.execute()

	case "ctrl+o":
		m.methodIdx = nextMethod(m.methodIdx)
		return m, nil

	case "tab":
		m.formFocus = (m.formFocus + 1) % 3
		m.syncFormFocus()
		return m, nil
	case "shift+tab":
		m.formFocus = (m.formFocus + 2) % 3
		m.syncFormFocus()
		return m, nil

	case "ctrl+left", "alt+b":
		return m, nil
	}

	var cmd tea.Cmd
	switch m.formFocus {
	case 0:
		m.urlInput, cmd = m.urlInput.Update(msg)
	case 1:
		m.headerTA, cmd = m.headerTA.Update(msg)
	case 2:
		m.bodyTA, cmd = m.bodyTA.Update(msg)
	}
	return m, cmd
}

// updateSearch trata a busca incremental na resposta.
func (m Model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc", "enter":
		m.mode = ModeBrowse
		m.searchInput.Blur()
		m.setContent(m.rawContent)
		return m, nil
	}
	var cmd tea.Cmd
	m.searchInput, cmd = m.searchInput.Update(msg)
	m.vp.SetContent(filterLines(m.rawContent, m.searchInput.Value()))
	m.vp.GotoTop()
	m.status, m.statusKind = fmt.Sprintf("filtro: %q (esc limpa)", m.searchInput.Value()), ""
	return m, cmd
}

// updateSaveColl trata a entrada do nome da coleção.
func (m Model) updateSaveColl(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.mode = ModeBrowse
		m.collInput.Blur()
		return m, statusCmd("favorito descartado", "")

	case "enter":
		name := strings.TrimSpace(m.collInput.Value())
		if name == "" {
			return m, statusCmd("informe um nome para a coleção", "warn")
		}
		h, err := m.st.GetHistory(m.pendingHistID)
		if err != nil {
			m.mode = ModeBrowse
			return m, statusCmd("erro ao buscar histórico: "+err.Error(), "err")
		}
		_, err = m.st.InsertCollection(store.Collection{
			Name:        name,
			Method:      h.Method,
			URL:         h.URL,
			HeadersJSON: h.ReqHeadersJSON,
			Body:        h.ReqBody,
		})
		if err != nil {
			m.mode = ModeBrowse
			return m, statusCmd("erro ao salvar coleção: "+err.Error(), "err")
		}
		m.mode = ModeBrowse
		m.collInput.Blur()
		return m, tea.Batch(m.reloadLists(), statusCmd(fmt.Sprintf("★ favoritado em %q — reexecute na aba Collections (enter/ctrl+r)", name), "ok"))
	}

	var cmd tea.Cmd
	m.collInput, cmd = m.collInput.Update(msg)
	return m, cmd
}

// execute monta e dispara a requisição do formulário de forma não bloqueante.
func (m Model) execute() (tea.Model, tea.Cmd) {
	if m.loading {
		return m, statusCmd("já há uma requisição em curso — espere ou esc para cancelar", "warn")
	}
	method := Methods[m.methodIdx]
	urlTpl := strings.TrimSpace(m.urlInput.Value())
	if err := httpc.ValidateURL(config.ExpandEnv(urlTpl)); err != nil {
		m.status, m.statusKind = err.Error(), "err"
		return m, nil
	}
	headersTpl := parseHeaders(m.headerTA.Value())
	bodyTpl := m.bodyTA.Value()
	if bodyTpl != "" && !json.Valid([]byte(config.ExpandEnv(bodyTpl))) {
		m.status, m.statusKind = "body não é JSON válido — corrija ou limpe o campo", "err"
		return m, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFn = cancel
	m.loading = true
	m.mode = ModeBrowse
	m.status, m.statusKind = fmt.Sprintf("executando %s %s ... (esc cancela)", method, urlTpl), "warn"
	return m, m.dispatch(ctx, method, urlTpl, headersTpl, bodyTpl)
}

// reexecute dispara uma coleção favoritada (ou uma entrada do histórico).
func (m Model) reexecute(c store.Collection) (tea.Model, tea.Cmd) {
	if m.loading {
		return m, statusCmd("já há uma requisição em curso — espere ou esc para cancelar", "warn")
	}
	urlTpl := strings.TrimSpace(c.URL)
	if err := httpc.ValidateURL(config.ExpandEnv(urlTpl)); err != nil {
		m.status, m.statusKind = "URL da coleção inválida: "+err.Error(), "err"
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFn = cancel
	m.loading = true
	m.status, m.statusKind = fmt.Sprintf("reexecutando %s %s ... (esc cancela)", c.Method, urlTpl), "warn"
	return m, m.dispatch(ctx, c.Method, urlTpl, runner.UnmarshalHeaders(c.HeadersJSON), c.Body)
}

// dispatch executa a requisição e grava o histórico. urlTpl, headersTpl e
// bodyTpl são os modelos como digitados (com ${VAR}): só são expandidos aqui,
// e o histórico guarda os modelos, sem segredos expandidos.
func (m Model) dispatch(ctx context.Context, method, urlTpl string, headersTpl map[string]string, bodyTpl string) tea.Cmd {
	st, cfg := m.st, m.cfg
	return tea.Batch(
		m.spinner.Tick,
		func() tea.Msg {
			res, id := runner.Execute(ctx, st, cfg, method, urlTpl, headersTpl, bodyTpl)
			return requestDoneMsg{res: res, histID: id}
		},
	)
}

// reexecuteFromHistory reexecuta uma entrada do histórico com a requisição original.
func (m Model) reexecuteFromHistory(h store.HistoryEntry) (tea.Model, tea.Cmd) {
	return m.reexecute(store.Collection{Method: h.Method, URL: h.URL, HeadersJSON: h.ReqHeadersJSON, Body: h.ReqBody})
}

// handleRequestDone processa o fim da requisição e atualiza a resposta exibida.
func (m Model) handleRequestDone(msg requestDoneMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.cancelFn = nil
	res := msg.res
	m.result = res
	m.histID = msg.histID
	m.tab = TabResponse
	m.setContent(m.renderResponse())

	switch {
	case res.Err != nil && res.StatusCode == 0:
		m.status, m.statusKind = "ERRO: "+res.Err.Error(), "err"
	case res.Truncated:
		m.status, m.statusKind = fmt.Sprintf("%s %d · %d ms · %s (truncado) · %s",
			res.Method, res.StatusCode, res.DurationMS, humanBytes(res.SizeBytes), res.Err.Error()), "warn"
	case res.Err != nil:
		m.status, m.statusKind = fmt.Sprintf("%s %d · %d ms · aviso: %s", res.Method, res.StatusCode, res.DurationMS, res.Err.Error()), "warn"
	default:
		m.status, m.statusKind = fmt.Sprintf("%s %s %d · %d ms · %s · id histórico %d",
			res.Method, statusColorForCode(res.StatusCode).Render(fmt.Sprint(res.StatusCode)), res.StatusCode,
			res.DurationMS, humanBytes(res.SizeBytes), msg.histID), "ok"
	}
	return m, m.reloadLists()
}

// renderResponse monta o conteúdo da aba Response (JSON destacado ou texto).
func (m Model) renderResponse() string {
	if m.result == nil {
		return "Nenhuma resposta ainda. Pressione ctrl+n para montar uma requisição."
	}
	res := m.result
	if res.StatusCode == 0 && res.Err != nil && len(res.Body) == 0 {
		return "A requisição falhou sem resposta: " + res.Err.Error()
	}
	if len(res.Body) == 0 {
		return "(resposta sem corpo)"
	}

	max := m.cfg.MaxDisplayBytes()
	body := res.Body
	notice := ""
	if int64(len(body)) > max {
		body = body[:max]
		notice = fmt.Sprintf("\n\n⚠ LIMITE DE EXIBIÇÃO: resposta de %s — exibindo os primeiros %s",
			humanBytes(res.SizeBytes), humanBytes(max))
	}
	out := HighlightJSON(body)
	if notice != "" {
		out += truncNoticeSty.Render(notice)
	}
	return out
}

// setContent atualiza o viewport preservando a posição do topo.
func (m *Model) setContent(content string) {
	m.rawContent = content
	m.vp.SetContent(content)
	m.vp.GotoTop()
}

// resizeComponents recalcula as dimensões dos componentes.
func (m *Model) resizeComponents() {
	if m.width == 0 || m.height == 0 {
		return
	}
	innerW := m.width - 4
	m.urlInput.Width = innerW - 12
	m.searchInput.Width = innerW - 8
	m.collInput.Width = innerW - 12
	m.headerTA.SetWidth(innerW - 2)
	m.bodyTA.SetWidth(innerW - 2)

	// Altura restante: header(1) + tabs(1) + form(1) + status(1) + help(1) + bordas.
	contentH := m.height - 8
	if contentH < 3 {
		contentH = 3
	}
	m.vp.Width = innerW
	m.vp.Height = contentH
	m.histTable.SetHeight(contentH - 2)
	m.collTable.SetHeight(contentH - 2)
	m.headerTA.SetHeight(3)
	m.bodyTA.SetHeight(5)
}

// syncFormFocus move o foco entre os campos do formulário.
func (m *Model) syncFormFocus() {
	switch m.formFocus {
	case 0:
		m.urlInput.Focus()
		m.headerTA.Blur()
		m.bodyTA.Blur()
	case 1:
		m.urlInput.Blur()
		m.headerTA.Focus()
		m.bodyTA.Blur()
	default:
		m.urlInput.Blur()
		m.headerTA.Blur()
		m.bodyTA.Focus()
	}
}

// syncHistTable replica o histórico nas linhas da tabela.
func (m *Model) syncHistTable() {
	rows := make([]table.Row, 0, len(m.history))
	for _, h := range m.history {
		rows = append(rows, table.Row{
			fmt.Sprintf("%d", h.ID),
			h.TS.Format("15:04:05"),
			h.Method,
			fmt.Sprintf("%d", h.Status),
			fmt.Sprintf("%d", h.DurationMS),
			shorten(h.URL, 60),
		})
	}
	m.histTable.SetRows(rows)
}

// syncCollTable replica as coleções nas linhas da tabela.
func (m *Model) syncCollTable() {
	rows := make([]table.Row, 0, len(m.collections))
	for _, c := range m.collections {
		rows = append(rows, table.Row{
			fmt.Sprintf("%d", c.ID),
			shorten(c.Name, 20),
			c.Method,
			shorten(c.URL, 40),
		})
	}
	m.collTable.SetRows(rows)
}

// reloadLists lê histórico e coleções do banco.
func (m Model) reloadLists() tea.Cmd {
	st := m.st
	return func() tea.Msg {
		h, herr := st.ListHistory(100)
		c, cerr := st.ListCollections()
		if herr != nil {
			h = nil
		}
		if cerr != nil {
			c = nil
		}
		return listMsg{history: h, collections: c}
	}
}

// ---- helpers pequenos ----

func statusCmd(text, kind string) tea.Cmd {
	return func() tea.Msg { return statusMsg{text: text, kind: kind} }
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
