package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sh(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repoLimpo cria um repositório com um commit e branch main.
func repoLimpo(t *testing.T, caminho string) {
	t.Helper()
	os.MkdirAll(caminho, 0o755)
	sh(t, caminho, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(caminho, "a.txt"), []byte("a"), 0o644)
	sh(t, caminho, "add", ".")
	sh(t, caminho, "commit", "-q", "-m", "inicial")
}

func TestProjetoLimpoEOk(t *testing.T) {
	raiz := t.TempDir()
	repoLimpo(t, filepath.Join(raiz, "limpo"))
	p := Inspecionar(filepath.Join(raiz, "limpo"), Opcoes{})
	if !p.EGit || p.Branch != "main" {
		t.Fatalf("git/branch: %+v", p)
	}
	// O único problema esperado é a falta de remote; o resto está limpo.
	if len(p.Problemas) != 1 || !contem(p.Problemas, "sem remote origin") {
		t.Fatalf("problemas inesperados: %v", p.Problemas)
	}
}

func TestAlteracoesEStash(t *testing.T) {
	raiz := t.TempDir()
	caminho := filepath.Join(raiz, "suj")
	repoLimpo(t, caminho)
	os.WriteFile(filepath.Join(caminho, "novo.txt"), []byte("x"), 0o644)
	p := Inspecionar(caminho, Opcoes{})
	if p.Alteracoes != 1 || !contem(p.Problemas, "1 alteração") {
		t.Fatalf("alterações: %+v", p)
	}
	sh(t, caminho, "add", ".")
	sh(t, caminho, "stash")
	if p = Inspecionar(caminho, Opcoes{}); p.Stashes != 1 {
		t.Fatalf("stashes: %d", p.Stashes)
	}
}

func TestHeadDestacadoEhProblema(t *testing.T) {
	raiz := t.TempDir()
	caminho := filepath.Join(raiz, "dest")
	repoLimpo(t, caminho)
	sh(t, caminho, "checkout", "-q", "--detach")
	p := Inspecionar(caminho, Opcoes{})
	if !contem(p.Problemas, "HEAD destacado") {
		t.Fatalf("esperava HEAD destacado: %v", p.Problemas)
	}
}

func TestCommitNaoEnviadoEAtrasado(t *testing.T) {
	raiz := t.TempDir()
	remoto := filepath.Join(raiz, "remoto.git")
	sh(t, raiz, "init", "-q", "--bare", "-b", "main", remoto)
	caminho := filepath.Join(raiz, "proj")
	repoLimpo(t, caminho)
	sh(t, caminho, "remote", "add", "origin", remoto)
	sh(t, caminho, "push", "-q", "-u", "origin", "main")

	os.WriteFile(filepath.Join(caminho, "b.txt"), []byte("b"), 0o644)
	sh(t, caminho, "add", ".")
	sh(t, caminho, "commit", "-q", "-m", "local")
	p := Inspecionar(caminho, Opcoes{})
	if p.Adiantado != 1 || !contem(p.Problemas, "não enviado") {
		t.Fatalf("adiantado: %+v", p)
	}
}

func TestVarrerRespeitaProfundidadeEIgnorar(t *testing.T) {
	raiz := t.TempDir()
	repoLimpo(t, filepath.Join(raiz, "um"))
	repoLimpo(t, filepath.Join(raiz, "grupo", "dois"))
	os.MkdirAll(filepath.Join(raiz, "semgit"), 0o755)
	os.MkdirAll(filepath.Join(raiz, ".oculto"), 0o755)

	raso, _ := Varrer(raiz, 1, nil, Opcoes{})
	if len(raso) != 3 { // um, grupo (sem git), semgit
		t.Fatalf("profundidade 1: %d projetos", len(raso))
	}
	fundo, _ := Varrer(raiz, 2, nil, Opcoes{})
	if !achou(fundo, "dois") {
		t.Fatal("profundidade 2 deveria achar grupo/dois")
	}
	ign, _ := Varrer(raiz, 2, map[string]bool{"um": true}, Opcoes{})
	if achou(ign, "um") {
		t.Fatal("-ignorar não funcionou")
	}
}

func TestExecutarCheckRetornaCodigo(t *testing.T) {
	raiz := t.TempDir()
	os.MkdirAll(filepath.Join(raiz, "semgit"), 0o755)
	var out bytes.Buffer
	codigo, err := executar([]string{"-dir", raiz, "-check"}, &out)
	if err != nil || codigo != codigoAtencao {
		t.Fatalf("-check com problema: código %d, erro %v", codigo, err)
	}
	if !strings.Contains(out.String(), "sem Git") {
		t.Fatalf("saída:\n%s", out.String())
	}
}

func TestSaidaJSON(t *testing.T) {
	raiz := t.TempDir()
	repoLimpo(t, filepath.Join(raiz, "p"))
	var out bytes.Buffer
	if _, err := executar([]string{"-dir", raiz, "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var lista []Projeto
	if err := json.Unmarshal(out.Bytes(), &lista); err != nil || len(lista) != 1 {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
}

func contem(lista []string, trecho string) bool {
	for _, s := range lista {
		if strings.Contains(s, trecho) {
			return true
		}
	}
	return false
}

func achou(ps []Projeto, nome string) bool {
	for _, p := range ps {
		if p.Nome == nome {
			return true
		}
	}
	return false
}
