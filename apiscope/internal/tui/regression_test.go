package tui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

// runDispatch executa o comando do dispatch (um tea.Batch) e devolve a resposta.
func runDispatch(t *testing.T, cmd tea.Cmd) requestDoneMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("comando nil")
	}
	b, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("esperava tea.BatchMsg")
	}
	for _, c := range b {
		if c == nil {
			continue
		}
		if r, ok := c().(requestDoneMsg); ok {
			return r
		}
	}
	t.Fatal("nenhuma requestDoneMsg")
	return requestDoneMsg{}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// Header ${VAR} é expandido na execução.
func TestHeaderEnvIsExpanded(t *testing.T) {
	t.Setenv("APISCOPE_TEST_TOKEN", "segredo123")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	m := New(openStore(t), config.Default())
	m.width, m.height = 100, 30
	m.mode = ModeForm
	m.urlInput.SetValue(srv.URL)
	m.headerTA.SetValue("Authorization: Bearer ${APISCOPE_TEST_TOKEN}")
	_, cmd := m.execute()
	runDispatch(t, cmd)
	if gotAuth != "Bearer segredo123" {
		t.Errorf("Authorization = %q, want expandido", gotAuth)
	}
}

// Reexecutar do histórico reenvia a requisição original, não a resposta.
func TestReexecuteSendsOriginalRequest(t *testing.T) {
	var gotBody, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotAuth = string(b), r.Header.Get("Authorization")
		w.Header().Set("X-Server", "resp")
		w.Write([]byte(`{"resposta":"do servidor"}`))
	}))
	defer srv.Close()
	st := openStore(t)
	m := New(st, config.Default())
	m.width, m.height = 100, 30
	m.mode = ModeForm
	m.urlInput.SetValue(srv.URL)
	m.methodIdx = 1 // POST
	m.headerTA.SetValue("Authorization: Bearer ${APISCOPE_REQ_TOKEN}")
	m.bodyTA.SetValue(`{"pedido":42}`)
	t.Setenv("APISCOPE_REQ_TOKEN", "abc")
	_, cmd := m.execute()
	runDispatch(t, cmd)

	hist, err := st.ListHistory(1)
	if err != nil || len(hist) != 1 {
		t.Fatalf("histórico: %v len=%d", err, len(hist))
	}
	// O histórico guarda o modelo, não o segredo expandido.
	if strings.Contains(hist[0].ReqHeadersJSON, "abc") || !strings.Contains(hist[0].ReqHeadersJSON, "${APISCOPE_REQ_TOKEN}") {
		t.Errorf("ReqHeadersJSON = %q: segredo gravado ou modelo ausente", hist[0].ReqHeadersJSON)
	}
	if hist[0].ReqBody != `{"pedido":42}` {
		t.Errorf("ReqBody = %q", hist[0].ReqBody)
	}

	gotBody, gotAuth = "", ""
	_, cmd2 := m.reexecuteFromHistory(hist[0])
	runDispatch(t, cmd2)
	if gotBody != `{"pedido":42}` {
		t.Errorf("reexecução enviou corpo %q, want o da requisição original", gotBody)
	}
	if gotAuth != "Bearer abc" {
		t.Errorf("reexecução Authorization = %q, want Bearer abc", gotAuth)
	}
}

// Fechar a busca (esc) restaura a resposta completa.
func TestSearchEscRestoresFullContent(t *testing.T) {
	m := New(nil, config.Default())
	m.width, m.height = 100, 30
	full := "linha alfa\nlinha beta\nlinha gama"
	m.setContent(full)
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m = nm.(Model)
	for _, r := range "alfa" {
		nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = nm.(Model)
	}
	for i := 0; i < 4; i++ {
		nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		m = nm.(Model)
	}
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = nm.(Model)
	if m.rawContent != full {
		t.Errorf("rawContent = %q, want %q", m.rawContent, full)
	}
}

// Enquanto há requisição em curso, nova execução é recusada (esc não perde o cancelamento).
func TestBusyRejectsSecondRequest(t *testing.T) {
	m := New(nil, config.Default())
	m.loading = true
	m.cancelFn = func() {}
	m.mode = ModeForm
	m.urlInput.SetValue("http://example.com")
	_, cmd := m.execute()
	if cmd == nil {
		t.Fatal("esperava comando de aviso")
	}
	msg, ok := cmd().(statusMsg)
	if !ok || !strings.Contains(msg.text, "em curso") {
		t.Errorf("mensagem = %#v", msg)
	}
	if m.cancelFn == nil {
		t.Error("cancelFn perdido")
	}
}

// Favoritar uma entrada do histórico salva o modelo da requisição.
func TestFavoriteStoresRequestModel(t *testing.T) {
	st := openStore(t)
	id, _ := st.InsertHistory(store.HistoryEntry{
		Method: "PUT", URL: "https://x/${ID}", ReqHeadersJSON: `{"Accept":"application/json"}`,
		ReqBody: `{"k":1}`, Body: `{"resp":true}`, HeadersJSON: `{"Set-Cookie":["s=1"]}`,
	})
	h, _ := st.GetHistory(id)
	m := New(st, config.Default())
	m.width, m.height = 100, 30
	m.history = []store.HistoryEntry{h}
	m.syncHistTable()
	m.tab = TabHistory
	m.mode = ModeSaveColl
	m.pendingHistID = id
	m.collInput.SetValue("fav")
	nm, cmd := m.updateSaveColl(tea.KeyMsg{Type: tea.KeyEnter})
	_ = nm
	if cmd != nil {
		cmd()
	}
	cols, _ := st.ListCollections()
	if len(cols) != 1 || cols[0].Body != `{"k":1}` || cols[0].HeadersJSON != `{"Accept":"application/json"}` {
		t.Errorf("coleção = %+v", cols)
	}
}

var _ = os.Getenv
var _ = context.Background
