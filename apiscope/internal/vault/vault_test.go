package vault

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoad(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "sv_ok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"detail":"token inválido"}`)
			return
		}
		if r.URL.String() != "/api/v1/projects/loja/envs/dev/export?format=json" {
			t.Errorf("URL inesperada: %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"API_TOKEN":"abc"}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	if v, err := Load(ctx, srv.URL, "sv_ok", "loja", "dev"); err != nil || v["API_TOKEN"] != "abc" {
		t.Fatalf("%v %v", v, err)
	}
	if _, err := Load(ctx, srv.URL, "outro", "loja", "dev"); err == nil {
		t.Error("401 deveria falhar")
	}
	if _, err := Load(ctx, "http://cofre.example.com", "sv_ok", "loja", "dev"); err == nil {
		t.Error("token não pode ir por http para outra máquina")
	}
}
