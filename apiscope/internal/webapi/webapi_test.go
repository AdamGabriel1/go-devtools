package webapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

func TestSendHistoryExportAndCollections(t *testing.T) {
	t.Setenv("APISCOPE_TEST_TOKEN", "segredo")
	var gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `[{"a":1}]`)
	}))
	defer up.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := Handler(st, config.Default())
	call := func(method, target, body, host, origin string) (int, string) {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const host = "127.0.0.1:8092"
	req := `{"name":"minha","method":"GET","url":"` + up.URL + `","headers":{"Authorization":"Bearer ${APISCOPE_TEST_TOKEN}"}}`

	if c, _ := call("POST", "/api/send", req, host, "https://evil.test"); c != 403 {
		t.Errorf("CSRF: %d", c)
	}
	if c, _ := call("POST", "/api/send", req, "evil.test", ""); c != 403 {
		t.Errorf("DNS rebinding: %d", c)
	}
	if gotAuth != "" {
		t.Fatal("requisição bloqueada chegou ao destino")
	}

	c, b := call("POST", "/api/send", req, host, "http://"+host)
	var sent struct{ Status int }
	if err := json.Unmarshal([]byte(b), &sent); err != nil || c != 200 || sent.Status != 200 {
		t.Fatalf("send: %d %s", c, b)
	}
	if gotAuth != "Bearer segredo" {
		t.Errorf("variável não expandida: %q", gotAuth)
	}
	if _, b := call("GET", "/api/history/1", "", host, ""); strings.Contains(b, "segredo") || !strings.Contains(b, "${APISCOPE_TEST_TOKEN}") {
		t.Errorf("histórico deveria guardar só o modelo: %s", b)
	}
	if c, b := call("GET", "/api/history/1/export?format=csv", "", host, ""); c != 200 || b != "a\n1\n" {
		t.Errorf("export: %d %q", c, b)
	}
	if c, _ := call("GET", "/api/history/99", "", host, ""); c != 404 {
		t.Errorf("histórico inexistente: %d", c)
	}
	if c, _ := call("POST", "/api/collections", req, host, ""); c != 201 {
		t.Errorf("salvar coleção: %d", c)
	}
	if c, _ := call("DELETE", "/api/collections/1", "", host, ""); c != 204 {
		t.Errorf("excluir coleção: %d", c)
	}
	if c, _ := call("DELETE", "/api/collections/1", "", host, ""); c != 404 {
		t.Errorf("excluir de novo: %d", c)
	}
}
