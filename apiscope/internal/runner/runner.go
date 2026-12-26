// Package runner executa requisições e grava o histórico. É usado pela TUI e pela interface web.
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/httpc"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
)

// Execute roda a requisição e grava o histórico, devolvendo o id gerado. urlTpl,
// headersTpl e bodyTpl são os modelos como digitados (com ${VAR}): só são expandidos
// aqui, e o histórico guarda os modelos, sem segredos expandidos.
func Execute(ctx context.Context, st *store.Store, cfg config.Config, method, urlTpl string, headersTpl map[string]string, bodyTpl string) (*httpc.Result, int64) {
	client := httpc.New(time.Duration(cfg.TimeoutSeconds) * time.Second)
	headers := expandHeaders(withDefaults(headersTpl, cfg.DefaultHeaders))

	res := client.Do(ctx, method, config.ExpandEnv(urlTpl), headers, []byte(config.ExpandEnv(bodyTpl)))
	res.URL = urlTpl
	id, err := st.InsertHistory(store.HistoryEntry{
		TS:             time.Now(),
		Method:         res.Method,
		URL:            urlTpl,
		Status:         res.StatusCode,
		DurationMS:     res.DurationMS,
		SizeBytes:      res.SizeBytes,
		BodyPreview:    bodyPreview(res.Body, 200),
		Body:           truncateBody(res.Body, cfg.MaxBodyStoredBytes()),
		HeadersJSON:    marshalHeaders(res.Headers),
		ReqHeadersJSON: marshalStrMap(headersTpl),
		ReqBody:        bodyTpl,
	})
	if err != nil && res.Err == nil {
		res.Err = fmt.Errorf("falha ao salvar histórico: %w", err)
	}
	return res, id
}

func bodyPreview(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func truncateBody(b []byte, max int64) string {
	if int64(len(b)) <= max {
		return string(b)
	}
	return string(b[:max])
}

// marshalHeaders grava os headers da resposta, sem Set-Cookie (credencial do servidor).
func marshalHeaders(h map[string][]string) string {
	out := map[string][]string{}
	for k, v := range h {
		if strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		out[k] = v
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// marshalStrMap grava um mapa de headers da requisição.
func marshalStrMap(m map[string]string) string {
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// UnmarshalHeaders lê os headers de uma coleção; JSON inválido vira mapa vazio.
func UnmarshalHeaders(s string) map[string]string {
	out := map[string]string{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return map[string]string{}
	}
	return out
}

// withDefaults soma os headers padrão da configuração sem sobrescrever os do usuário.
func withDefaults(h, defaults map[string]string) map[string]string {
	out := make(map[string]string, len(h)+len(defaults))
	for k, v := range h {
		out[k] = v
	}
	for k, v := range defaults {
		if _, exists := out[k]; !exists {
			out[k] = v
		}
	}
	return out
}

// expandHeaders expande ${VAR} nos valores dos headers.
func expandHeaders(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = config.ExpandEnv(v)
	}
	return out
}
