// Package httpc implementa o cliente HTTP do apiscope: timeout configurável,
// cancelamento via context.Context e medição de latência. O corpo da resposta
// é limitado a MaxBodyBytes para impedir que respostas gigantes consumam
// toda a memória da TUI.
package httpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxBodyBytes é o limite físico de leitura do corpo da resposta (20 MB).
const MaxBodyBytes int64 = 20 << 20

// ErrTooLarge indica que a resposta excedeu MaxBodyBytes e foi truncada.
var ErrTooLarge = errors.New("resposta excede o limite de leitura e foi truncada")

// Result é o resultado normalizado de uma requisição executada.
type Result struct {
	Method     string
	URL        string
	StatusCode int
	Status     string
	DurationMS int64
	SizeBytes  int64
	Headers    http.Header
	Body       []byte
	Truncated  bool
	Err        error
}

// Client é um wrapper fino sobre http.Client com timeout embutido.
type Client struct {
	Timeout time.Duration
	HTTP    *http.Client
}

// New cria um Client com o timeout informado (<=0 assume 30s).
func New(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		Timeout: timeout,
		HTTP:    &http.Client{Timeout: timeout},
	}
}

var allowedMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true,
	http.MethodPatch: true, http.MethodDelete: true,
}

// ValidateMethod verifica se o método está entre os suportados.
func ValidateMethod(m string) bool {
	return allowedMethods[strings.ToUpper(strings.TrimSpace(m))]
}

// ValidateURL checa se a URL é uma URL HTTP(S) absoluta e válida.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("URL inválida: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("esquema não suportado: %q (use http ou https)", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("URL sem host")
	}
	return nil
}

// Do executa a requisição. Nunca retorna nil e nunca entra em pânico: erros
// de rede, timeout ou cancelamento são carregados em Result.Err.
func (c *Client) Do(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) *Result {
	res := &Result{Method: strings.ToUpper(strings.TrimSpace(method)), URL: rawURL}

	if ctx == nil {
		ctx = context.Background()
	}
	if !ValidateMethod(res.Method) {
		res.Err = fmt.Errorf("método não suportado: %q", method)
		return res
	}
	if err := ValidateURL(rawURL); err != nil {
		res.Err = err
		return res
	}

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, res.Method, rawURL, reader)
	if err != nil {
		res.Err = fmt.Errorf("falha ao montar requisição: %w", err)
		return res
	}
	for k, v := range headers {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	if len(body) > 0 && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := c.HTTP.Do(req)
	res.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		if ctx.Err() == context.Canceled {
			res.Err = errors.New("requisição cancelada")
		} else if errors.Is(err, context.DeadlineExceeded) {
			res.Err = fmt.Errorf("timeout após %s", c.Timeout)
		} else {
			res.Err = fmt.Errorf("erro de rede: %w", err)
		}
		return res
	}
	defer resp.Body.Close()

	res.StatusCode = resp.StatusCode
	res.Status = resp.Status
	res.Headers = resp.Header

	limited := io.LimitReader(resp.Body, MaxBodyBytes+1)
	data, readErr := io.ReadAll(limited)
	if readErr != nil {
		res.Err = fmt.Errorf("erro ao ler corpo da resposta: %w", readErr)
		if len(data) == 0 {
			return res
		}
	}
	if int64(len(data)) > MaxBodyBytes {
		data = data[:MaxBodyBytes]
		res.Truncated = true
	}
	res.Body = data
	res.SizeBytes = int64(len(data))
	if res.Truncated {
		res.Err = ErrTooLarge
	}
	return res
}
