// Package webapi expõe a interface web local do apiscope e sua API JSON.
package webapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/diff"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/export"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/httpc"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/runner"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/web"
)

type requestBody struct {
	Name    string            `json:"name"` // só ao salvar em coleção
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// Handler monta o servidor. Ele expande ${VAR} do ambiente em requisições para
// qualquer destino, por isso só pode ser usado em endereço local.
func Handler(st *store.Store, cfg config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", web.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		web.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /api/send", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decode(w, r)
		if !ok {
			return
		}
		if req.Body != "" && !json.Valid([]byte(config.ExpandEnv(req.Body))) {
			web.Error(w, http.StatusUnprocessableEntity, "o corpo não é um JSON válido")
			return
		}
		// Se o navegador abortar, r.Context() cancela a requisição em curso.
		res, id := runner.Execute(r.Context(), st, cfg, req.Method, req.URL, req.Headers, req.Body)
		body := res.Body
		cut := int64(len(body)) > cfg.MaxDisplayBytes()
		if cut {
			body = body[:cfg.MaxDisplayBytes()]
		}
		msg := ""
		if res.Err != nil {
			msg = res.Err.Error()
		}
		web.JSON(w, http.StatusOK, map[string]any{
			"id": id, "status": res.StatusCode, "status_text": res.Status, "duration_ms": res.DurationMS,
			"size_bytes": res.SizeBytes, "headers": res.Headers, "body": string(body), "cut": cut, "error": msg,
		})
	})

	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		items, err := st.ListHistory(200)
		if err != nil {
			storeError(w, err)
			return
		}
		for i := range items {
			items[i].Body, items[i].HeadersJSON = "", "" // a lista não precisa das respostas inteiras
		}
		if items == nil {
			items = []store.HistoryEntry{}
		}
		web.JSON(w, http.StatusOK, items)
	})

	mux.HandleFunc("GET /api/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		if h, ok := entry(w, r, st); ok {
			web.JSON(w, http.StatusOK, h)
		}
	})

	mux.HandleFunc("GET /api/history/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		format := strings.ToLower(r.URL.Query().Get("format"))
		if !export.ValidateFormat(format) {
			web.Error(w, http.StatusUnprocessableEntity, "format deve ser csv ou json")
			return
		}
		h, ok := entry(w, r, st)
		if !ok {
			return
		}
		var out bytes.Buffer // só responde depois de saber se a conversão deu certo
		var err error
		ctype := "application/json"
		if format == export.FormatCSV {
			ctype = "text/csv; charset=utf-8"
			err = export.ExportCSV(&out, []byte(h.Body))
		} else {
			err = export.ExportJSON(&out, []byte(h.Body))
		}
		if err != nil {
			msg := err.Error()
			if int64(len(h.Body)) >= cfg.MaxBodyStoredBytes() {
				msg = fmt.Sprintf("o corpo salvo foi truncado em %d KB; aumente max_body_stored_kb e refaça a requisição", cfg.MaxBodyStored)
			}
			web.Error(w, http.StatusUnprocessableEntity, msg)
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="apiscope-%d.%s"`, h.ID, format))
		_, _ = w.Write(out.Bytes())
	})

	mux.HandleFunc("GET /api/diff/{id}/{other}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := entry(w, r, st)
		if !ok {
			return
		}
		r.SetPathValue("id", r.PathValue("other"))
		b, ok := entry(w, r, st)
		if !ok {
			return
		}
		changes, err := diff.JSON([]byte(a.Body), []byte(b.Body))
		if err != nil {
			web.Error(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		web.JSON(w, http.StatusOK, changes)
	})

	mux.HandleFunc("GET /api/collections", func(w http.ResponseWriter, r *http.Request) {
		items, err := st.ListCollections()
		if err != nil {
			storeError(w, err)
			return
		}
		if items == nil {
			items = []store.Collection{}
		}
		web.JSON(w, http.StatusOK, items)
	})

	mux.HandleFunc("POST /api/collections", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decode(w, r)
		if !ok {
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			web.Error(w, http.StatusUnprocessableEntity, "informe um nome para a coleção")
			return
		}
		headers, _ := json.Marshal(req.Headers) // map[string]string sempre serializa
		id, err := st.InsertCollection(store.Collection{
			Name: name, Method: req.Method, URL: req.URL, HeadersJSON: string(headers), Body: req.Body,
		})
		if err != nil {
			storeError(w, err)
			return
		}
		web.JSON(w, http.StatusCreated, map[string]int64{"id": id})
	})

	mux.HandleFunc("DELETE /api/collections/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := st.DeleteCollection(id); err != nil {
			storeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	return web.LocalOnly(mux)
}

// decode lê a requisição e valida método e URL (depois de expandir ${VAR}).
func decode(w http.ResponseWriter, r *http.Request) (requestBody, bool) {
	req := requestBody{Headers: map[string]string{}}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10<<20)).Decode(&req); err != nil {
		web.Error(w, http.StatusBadRequest, "JSON inválido: "+err.Error())
		return req, false
	}
	req.URL = strings.TrimSpace(req.URL)
	if !httpc.ValidateMethod(req.Method) {
		web.Error(w, http.StatusUnprocessableEntity, "método não suportado")
		return req, false
	}
	// A mensagem do parser pode citar a URL expandida; mostra só o modelo.
	if err := httpc.ValidateURL(config.ExpandEnv(req.URL)); err != nil {
		web.Error(w, http.StatusUnprocessableEntity, "URL inválida: use http:// ou https:// com host")
		return req, false
	}
	return req, true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		web.Error(w, http.StatusNotFound, store.ErrNotFound.Error())
		return 0, false
	}
	return id, true
}

func entry(w http.ResponseWriter, r *http.Request, st *store.Store) (store.HistoryEntry, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.HistoryEntry{}, false
	}
	h, err := st.GetHistory(id)
	if err != nil {
		storeError(w, err)
		return h, false
	}
	return h, true
}

func storeError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		web.Error(w, http.StatusNotFound, err.Error())
		return
	}
	web.Error(w, http.StatusInternalServerError, err.Error())
}
