package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/httpc"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

func newTestModel(t *testing.T) Model {
	t.Helper()
	m := New(nil, config.Default())
	m.width, m.height = 100, 30
	return m
}

func keyPress(m Model, s string) Model {
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	return nm.(Model)
}

func specialKey(m Model, keyType tea.KeyType) Model {
	nm, _ := m.Update(tea.KeyMsg{Type: keyType})
	return nm.(Model)
}

func TestTabNavigation(t *testing.T) {
	m := newTestModel(t)
	if m.tab != TabResponse {
		t.Fatalf("aba inicial = %d", m.tab)
	}
	m = specialKey(m, tea.KeyTab)
	if m.tab != TabHeaders {
		t.Errorf("após tab = %d, want Headers", m.tab)
	}
	m = specialKey(m, tea.KeyTab)
	if m.tab != TabHistory {
		t.Errorf("após tab = %d, want History", m.tab)
	}
	m = specialKey(m, tea.KeyShiftTab)
	if m.tab != TabHeaders {
		t.Errorf("após shift+tab = %d, want Headers", m.tab)
	}
	// Volta circular.
	m = newTestModel(t)
	for i := 0; i < 4; i++ {
		m = specialKey(m, tea.KeyTab)
	}
	if m.tab != TabResponse {
		t.Errorf("após 4 tabs = %d, want Response", m.tab)
	}
}

func TestOpenFormAndCycleMethod(t *testing.T) {
	m := newTestModel(t)
	m = specialKey(m, tea.KeyCtrlN)
	if m.mode != ModeForm {
		t.Fatalf("modo = %d, want ModeForm", m.mode)
	}
	if got := Methods[m.methodIdx]; got != "GET" {
		t.Errorf("método inicial = %s, want GET", got)
	}
	m = specialKey(m, tea.KeyCtrlO)
	if got := Methods[m.methodIdx]; got != "POST" {
		t.Errorf("após ctrl+o = %s, want POST", got)
	}
	// Cicla pelos demais métodos e volta ao início.
	for i := 0; i < len(Methods)-1; i++ {
		m = specialKey(m, tea.KeyCtrlO)
	}
	if got := Methods[m.methodIdx]; got != "GET" {
		t.Errorf("após ciclo completo = %s, want GET", got)
	}
	m = specialKey(m, tea.KeyEsc)
	if m.mode != ModeBrowse {
		t.Errorf("após esc = %d, want ModeBrowse", m.mode)
	}
}

func TestFormFocusCycle(t *testing.T) {
	m := newTestModel(t)
	m = specialKey(m, tea.KeyCtrlN)
	if m.formFocus != 0 {
		t.Fatalf("foco inicial = %d", m.formFocus)
	}
	m = specialKey(m, tea.KeyTab)
	if m.formFocus != 1 {
		t.Errorf("após tab = %d, want 1", m.formFocus)
	}
	m = specialKey(m, tea.KeyTab)
	m = specialKey(m, tea.KeyTab)
	if m.formFocus != 0 {
		t.Errorf("ciclo completo = %d, want 0", m.formFocus)
	}
	m = specialKey(m, tea.KeyShiftTab)
	if m.formFocus != 2 {
		t.Errorf("após shift+tab = %d, want 2", m.formFocus)
	}
}

func TestExecuteValidations(t *testing.T) {
	m := newTestModel(t)
	m = specialKey(m, tea.KeyCtrlN)

	// URL vazia → erro de esquema, sem loading.
	m2 := m
	m2.mode = ModeForm
	nm2, _ := m2.Update(tea.KeyMsg{Type: tea.KeyCtrlE})
	m3 := nm2.(Model)
	if m3.loading {
		t.Error("não deveria entrar em loading com URL vazia")
	}
	if !strings.Contains(m3.status, "esquema") {
		t.Errorf("status = %q, want menção a esquema", m3.status)
	}

	// Body JSON inválido → erro e sem loading.
	m4 := newTestModel(t)
	m4.mode = ModeForm
	m4.urlInput.SetValue("http://example.com")
	m4.bodyTA.SetValue("{não é json")
	nm4, _ := m4.Update(tea.KeyMsg{Type: tea.KeyCtrlE})
	m5 := nm4.(Model)
	if m5.loading {
		t.Error("não deveria executar com body JSON inválido")
	}
	if !strings.Contains(m5.status, "JSON válido") {
		t.Errorf("status = %q, want menção a JSON válido", m5.status)
	}
}

func TestParseHeaders(t *testing.T) {
	got := parseHeaders("Authorization: Bearer abc\nAccept: application/json\n\nlinha sem dois pontos\n: sem chave\n")
	if len(got) != 2 {
		t.Fatalf("len = %d (%v), want 2", len(got), got)
	}
	if got["Authorization"] != "Bearer abc" {
		t.Errorf("Authorization = %q", got["Authorization"])
	}
	if got["Accept"] != "application/json" {
		t.Errorf("Accept = %q", got["Accept"])
	}
}

func TestNextMethod(t *testing.T) {
	if nextMethod(0) != 1 || nextMethod(4) != 0 {
		t.Error("ciclo de métodos incorreto")
	}
}

func TestFilterLines(t *testing.T) {
	content := "alpha beta\nGAMMA delta\nnothing here\ngamma again"
	got := filterLines(content, "gamma")
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("linhas = %d, want 2 (%q)", len(lines), got)
	}
	if filterLines(content, "") != content {
		t.Error("consulta vazia deve devolver o conteúdo original")
	}
}

func TestHighlightJSON(t *testing.T) {
	valid := []byte(`{"a": 1, "b": [true, null], "c": "x"}`)
	out := HighlightJSON(valid)
	if !strings.Contains(out, "\n") {
		t.Error("esperava pretty-print")
	}
	if !strings.Contains(out, "\"c\": \"x\"") {
		t.Errorf("conteúdo perdido: %q", out)
	}
	// JSON inválido não pode causar pânico nem perder conteúdo.
	invalid := []byte(`{"a": }`)
	if got := HighlightJSON(invalid); got != `{"a": }` {
		t.Errorf("JSON inválido alterado: %q", got)
	}
}

func TestRequestDoneShowsStatus(t *testing.T) {
	m := newTestModel(t)
	msg := requestDoneMsg{
		res: &httpc.Result{
			Method: "GET", StatusCode: 200, Status: "200 OK",
			DurationMS: 55, SizeBytes: 10, Body: []byte(`{"ok":true}`),
		},
		histID: 7,
	}
	nm, _ := m.Update(msg)
	m2 := nm.(Model)
	if m2.loading {
		t.Error("loading deveria terminar")
	}
	if m2.tab != TabResponse {
		t.Errorf("aba após resposta = %d, want Response", m2.tab)
	}
	if m2.result == nil || m2.result.StatusCode != 200 {
		t.Error("resultado não armazenado")
	}
	if m2.histID != 7 {
		t.Errorf("histID = %d, want 7", m2.histID)
	}
}

func TestRequestDoneWithError(t *testing.T) {
	m := newTestModel(t)
	msg := requestDoneMsg{
		res:    &httpc.Result{Method: "GET", StatusCode: 0, Err: errNet()},
		histID: 1,
	}
	nm, _ := m.Update(msg)
	m2 := nm.(Model)
	if !strings.Contains(m2.status, "ERRO") {
		t.Errorf("status = %q, want menção a erro", m2.status)
	}
}

// errNet simula um erro de rede sem importar pacotes de rede.
type netErr struct{}

func (netErr) Error() string { return "conexão recusada" }

func errNet() error { return netErr{} }

func TestViewRendersWithoutResult(t *testing.T) {
	m := newTestModel(t)
	out := m.View()
	if out == "" {
		t.Fatal("View vazio")
	}
	if !strings.Contains(out, "apiscope") {
		t.Error("título ausente na View")
	}
	for _, tab := range []string{"Response", "Headers", "History", "Collections"} {
		if !strings.Contains(out, tab) {
			t.Errorf("aba %q ausente na View", tab)
		}
	}
}

func TestHistoryTableSync(t *testing.T) {
	m := newTestModel(t)
	msg := listMsg{
		history: []store.HistoryEntry{
			{ID: 1, TS: time.Now(), Method: "GET", URL: "https://example.com/a", Status: 200, DurationMS: 10},
			{ID: 2, TS: time.Now(), Method: "POST", URL: "https://example.com/b", Status: 201, DurationMS: 20},
		},
	}
	nm, _ := m.Update(msg)
	m2 := nm.(Model)
	if len(m2.history) != 2 {
		t.Fatalf("len(history) = %d, want 2", len(m2.history))
	}
	if len(m2.histTable.Rows()) != 2 {
		t.Errorf("linhas da tabela = %d, want 2", len(m2.histTable.Rows()))
	}
	h, ok := m2.selectedHistory()
	if !ok || h.ID != 1 {
		t.Errorf("seleção = %+v (ok=%v), want ID 1", h, ok)
	}
	// mover cursor para baixo (na aba History) e re-selecionar
	m2.tab = TabHistory
	nm2, _ := m2.Update(tea.KeyMsg{Type: tea.KeyDown})
	m3 := nm2.(Model)
	h2, _ := m3.selectedHistory()
	if h2.ID != 2 {
		t.Errorf("após navegar para baixo, seleção = %d, want 2", h2.ID)
	}
}

func TestCollectionTableSync(t *testing.T) {
	m := newTestModel(t)
	msg := listMsg{
		collections: []store.Collection{
			{ID: 5, Name: "favoritos", Method: "GET", URL: "https://example.com/f"},
		},
	}
	nm, _ := m.Update(msg)
	m2 := nm.(Model)
	if len(m2.collections) != 1 {
		t.Fatalf("len(collections) = %d, want 1", len(m2.collections))
	}
	if len(m2.collTable.Rows()) != 1 {
		t.Errorf("linhas da tabela de coleções = %d, want 1", len(m2.collTable.Rows()))
	}
	c, ok := m2.selectedCollection()
	if !ok || c.Name != "favoritos" {
		t.Errorf("seleção = %+v (ok=%v)", c, ok)
	}
}
