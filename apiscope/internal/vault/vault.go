// Package vault carrega os segredos de um ambiente do SecretVault.
package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Load devolve os segredos ativos do ambiente. Os valores ficam só em memória.
func Load(ctx context.Context, base, token, project, env string) (map[string]string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("a URL do cofre deve ser http(s)")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("fora desta máquina, o cofre precisa ser acessado por https")
	}
	if token == "" {
		return nil, errors.New("defina SECRETVAULT_TOKEN com um token de leitura do ambiente")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	target := fmt.Sprintf("%s/api/v1/projects/%s/envs/%s/export?format=json",
		strings.TrimRight(base, "/"), url.PathEscape(project), url.PathEscape(env))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Vault-Token", token)
	// Um redirecionamento levaria o token para outro endereço.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("acessando o cofre: %w", err)
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, 16<<20)
	if resp.StatusCode != http.StatusOK {
		var p struct{ Detail string }
		_ = json.NewDecoder(body).Decode(&p)
		return nil, fmt.Errorf("o cofre respondeu %d: %s", resp.StatusCode, p.Detail)
	}
	vars := map[string]string{}
	if err := json.NewDecoder(body).Decode(&vars); err != nil {
		return nil, fmt.Errorf("resposta inesperada do cofre: %w", err)
	}
	return vars, nil
}
