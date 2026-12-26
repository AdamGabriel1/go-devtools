package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/webapi"
)

func TestWebAPI(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "nota.md")
	if err := os.WriteFile(file, []byte("sqlite com ação"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "fora.md")
	if err := os.WriteFile(secret, []byte("não indexado"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := webapi.Handler(st, webapi.Defaults{}, extSet, parseList)
	call := func(method, target, body, origin string) (int, string) {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.Host = "localhost:8091"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	index := `{"dir":"` + dir + `","exts":".md"}`
	if c, _ := call("POST", "/api/index", index, "https://evil.test"); c != http.StatusForbidden {
		t.Errorf("origem externa: %d", c)
	}
	if c, _ := call("POST", "/api/index", `{"dir":"relativo"}`, ""); c != 422 {
		t.Errorf("caminho relativo: %d", c)
	}
	if c, b := call("POST", "/api/index", index, "http://localhost:8091"); c != 200 || !strings.Contains(b, `"updated":1`) {
		t.Fatalf("index: %d %s", c, b)
	}
	if c, b := call("GET", "/api/search?q=acao", "", ""); c != 200 || !strings.Contains(b, "[[ação]]") {
		t.Errorf("search: %d %s", c, b)
	}
	if c, _ := call("GET", "/api/file?path="+file, "", ""); c != 200 {
		t.Errorf("arquivo indexado: %d", c)
	}
	if c, _ := call("GET", "/api/file?path="+secret, "", ""); c != 404 {
		t.Errorf("arquivo fora do índice deveria dar 404: %d", c)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if c, b := call("POST", "/api/prune", "", ""); c != 200 || !strings.Contains(b, `"pruned":1`) {
		t.Errorf("prune: %d %s", c, b)
	}
}

func TestServeRefusesNetworkAddress(t *testing.T) {
	if err := runServe(context.Background(), []string{"--addr", "0.0.0.0:0"}, io.Discard); err == nil {
		t.Fatal("deveria recusar endereço exposto na rede")
	}
}
