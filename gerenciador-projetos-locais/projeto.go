package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Projeto descreve o estado de uma pasta.
type Projeto struct {
	Nome       string   `json:"nome"`
	Caminho    string   `json:"caminho"`
	EGit       bool     `json:"git"`
	Branch     string   `json:"branch,omitempty"`
	Remote     string   `json:"remote,omitempty"`
	Alteracoes int      `json:"alteracoes"`
	Stashes    int      `json:"stashes"`
	Adiantado  int      `json:"adiantado"` // commits locais não enviados
	Atrasado   int      `json:"atrasado"`  // commits do remoto ainda não baixados
	Problemas  []string `json:"problemas,omitempty"`
	ErroFetch  string   `json:"erro_fetch,omitempty"`
}

// Opcoes controla a inspeção.
type Opcoes struct {
	Fetch   bool          // roda "git fetch" antes, para contagens atualizadas
	Timeout time.Duration // limite por comando git
}

// git executa um comando dentro de dir, com timeout, e devolve stdout sem espaços nas bordas.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0") // nunca pedir senha no meio do scan
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// Inspecionar coleta o estado de um projeto sem alterar o repositório,
// exceto pelo fetch, que só atualiza referências remotas e só roda com Opcoes.Fetch.
func Inspecionar(dir string, op Opcoes) Projeto {
	p := Projeto{Nome: filepath.Base(dir), Caminho: dir}
	if info, err := os.Stat(filepath.Join(dir, ".git")); err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		p.Problemas = append(p.Problemas, "sem Git")
		return p
	}
	p.EGit = true
	timeout := op.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if op.Fetch {
		if _, err := git(ctx, dir, "fetch", "--quiet"); err != nil {
			p.ErroFetch = "falha no fetch (rede ou credencial)"
			p.Problemas = append(p.Problemas, p.ErroFetch)
		}
	}

	p.Branch, _ = git(ctx, dir, "branch", "--show-current")
	if p.Branch == "" {
		p.Problemas = append(p.Problemas, "HEAD destacado (sem branch)")
	}
	if r, err := git(ctx, dir, "remote", "get-url", "origin"); err == nil {
		p.Remote = r
	} else {
		p.Problemas = append(p.Problemas, "sem remote origin")
	}
	if s, err := git(ctx, dir, "status", "--porcelain"); err == nil && s != "" {
		p.Alteracoes = len(strings.Split(s, "\n"))
		p.Problemas = append(p.Problemas, fmt.Sprintf("%d alteração(ões) não commitada(s)", p.Alteracoes))
	}
	if s, err := git(ctx, dir, "stash", "list"); err == nil && s != "" {
		p.Stashes = len(strings.Split(s, "\n"))
	}
	if counts, err := git(ctx, dir, "rev-list", "--left-right", "--count", "@{u}...HEAD"); err == nil {
		if campos := strings.Fields(counts); len(campos) == 2 {
			p.Atrasado, _ = strconv.Atoi(campos[0])
			p.Adiantado, _ = strconv.Atoi(campos[1])
		}
	} else if p.Remote != "" && p.Branch != "" {
		p.Problemas = append(p.Problemas, "branch sem upstream")
	}
	if p.Adiantado > 0 {
		p.Problemas = append(p.Problemas, fmt.Sprintf("%d commit(s) não enviado(s)", p.Adiantado))
	}
	if p.Atrasado > 0 {
		p.Problemas = append(p.Problemas, fmt.Sprintf("%d commit(s) atrás do remoto", p.Atrasado))
	}
	return p
}

// Ocupado diz se o projeto precisa de atenção.
func (p Projeto) Ocupado() bool { return len(p.Problemas) > 0 }
