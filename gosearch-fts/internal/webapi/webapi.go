// Package webapi expõe a interface web local do índice e sua API JSON.
package webapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/pipeline"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/walker"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/web"
)

// Defaults são os valores iniciais do formulário de indexação.
type Defaults struct {
	Exts        string `json:"exts"`
	Exclude     string `json:"exclude"`
	MaxFileSize int64  `json:"maxFileSize"`
}

type indexRequest struct {
	Dir string `json:"dir"`
	Defaults
}

// Handler monta o servidor. Ele lê e indexa qualquer diretório acessível ao
// processo, por isso só pode ser usado em endereço local.
// extSet e parseList são os mesmos tratamentos de lista da linha de comando.
func Handler(st *store.Store, def Defaults, extSet func(string) map[string]bool, parseList func(string) []string) http.Handler {
	var writing sync.Mutex // uma indexação ou poda por vez
	mux := http.NewServeMux()
	mux.Handle("GET /", web.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		web.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	fail := func(w http.ResponseWriter, err error) { web.Error(w, http.StatusInternalServerError, err.Error()) }

	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := 20
		if raw := q.Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 200 {
				web.Error(w, http.StatusUnprocessableEntity, "limit deve estar entre 1 e 200")
				return
			}
			limit = n
		}
		var exts []string
		for e := range extSet(q.Get("ext")) {
			exts = append(exts, e)
		}
		hits, err := st.Search(r.Context(), q.Get("q"), store.SearchOptions{Exts: exts, Limit: limit})
		if err != nil {
			fail(w, err)
			return
		}
		if hits == nil {
			hits = []store.Hit{}
		}
		web.JSON(w, http.StatusOK, hits)
	})

	// Lê só do índice, nunca do disco: o caminho pedido não abre arquivos.
	mux.HandleFunc("GET /api/file", func(w http.ResponseWriter, r *http.Request) {
		text, ok, err := st.Content(r.Context(), r.URL.Query().Get("path"))
		switch {
		case err != nil:
			fail(w, err)
		case !ok:
			web.Error(w, http.StatusNotFound, "arquivo fora do índice")
		default:
			web.JSON(w, http.StatusOK, map[string]string{"content": text})
		}
	})

	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, r *http.Request) {
		s, err := st.Stats(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		web.JSON(w, http.StatusOK, map[string]any{"stats": s, "empty": s.LastIndexed.IsZero(), "defaults": def})
	})

	mux.HandleFunc("POST /api/index", func(w http.ResponseWriter, r *http.Request) {
		var req indexRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			web.Error(w, http.StatusBadRequest, "JSON inválido: "+err.Error())
			return
		}
		req.Dir = strings.TrimSpace(req.Dir)
		if !filepath.IsAbs(req.Dir) {
			web.Error(w, http.StatusUnprocessableEntity, "informe o caminho completo do diretório, ex.: /home/ana/notas")
			return
		}
		if !writing.TryLock() {
			web.Error(w, http.StatusConflict, "já há uma indexação em andamento")
			return
		}
		defer writing.Unlock()
		res, err := pipeline.Run(r.Context(), st, pipeline.Config{
			Root:        req.Dir,
			Walk:        walker.Options{Exts: extSet(req.Exts), Exclude: parseList(req.Exclude)},
			MaxFileSize: req.MaxFileSize,
		})
		if err != nil {
			web.Error(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		web.JSON(w, http.StatusOK, map[string]int64{
			"read": res.Read, "updated": res.Updated, "unchanged": res.Unchanged, "skipped": res.Skipped,
			"errors": res.Errors, "pruned": res.Pruned, "elapsedMs": res.Elapsed.Milliseconds(),
		})
	})

	mux.HandleFunc("POST /api/prune", func(w http.ResponseWriter, r *http.Request) {
		if !writing.TryLock() {
			web.Error(w, http.StatusConflict, "já há uma indexação em andamento")
			return
		}
		defer writing.Unlock()
		n, err := pipeline.Prune(r.Context(), st)
		if err != nil {
			fail(w, err)
			return
		}
		web.JSON(w, http.StatusOK, map[string]int{"pruned": n})
	})

	return web.LocalOnly(mux)
}
