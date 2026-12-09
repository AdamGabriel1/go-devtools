// Package dotlink mantém dotfiles em um repositório e os espalha pelo $HOME
// com links simbólicos, a partir de um manifesto.
//
// Manifesto (uma regra por linha; '#' inicia comentário):
//
//	# origem        destino
//	nvim            ~/.config/nvim
//	bashrc          ~/.bashrc
package dotlink

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Estados possíveis de uma regra.
const (
	Criar         = "criar"
	Ok            = "ok"
	Substituir    = "substituir"
	Conflito      = "conflito"
	OrigemAusente = "origem-ausente"
)

type Regra struct {
	Origem  string // relativo ao diretório do repositório
	Destino string // caminho absoluto, após expansão de ~
}

// Acao descreve o que acontece com uma regra.
type Acao struct {
	Regra  Regra
	Estado string
}

// Ler interpreta o manifesto. home é usado para expandir ~.
func Ler(r io.Reader, home string) ([]Regra, error) {
	var regras []Regra
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		linha := strings.TrimSpace(sc.Text())
		if i := strings.Index(linha, "#"); i >= 0 {
			linha = strings.TrimSpace(linha[:i])
		}
		if linha == "" {
			continue
		}
		campos := strings.Fields(linha)
		if len(campos) != 2 {
			return nil, fmt.Errorf("linha %d: esperado 'origem destino', veio %q", n, linha)
		}
		if strings.Contains(campos[0], "..") || filepath.IsAbs(campos[0]) {
			return nil, fmt.Errorf("linha %d: origem deve ser relativa ao repositório", n)
		}
		destino := campos[1]
		if destino == "~" || strings.HasPrefix(destino, "~/") {
			destino = filepath.Join(home, destino[1:])
		}
		if !filepath.IsAbs(destino) {
			return nil, fmt.Errorf("linha %d: destino deve ser absoluto ou começar com ~/", n)
		}
		regras = append(regras, Regra{Origem: campos[0], Destino: filepath.Clean(destino)})
	}
	return regras, sc.Err()
}

// Planejar compara o disco com as regras, sem alterar nada.
func Planejar(repo string, regras []Regra) []Acao {
	acoes := make([]Acao, 0, len(regras))
	for _, r := range regras {
		origem := filepath.Join(repo, r.Origem)
		if _, err := os.Lstat(origem); err != nil {
			acoes = append(acoes, Acao{r, OrigemAusente})
			continue
		}
		info, err := os.Lstat(r.Destino)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			acoes = append(acoes, Acao{r, Criar})
		case err != nil:
			acoes = append(acoes, Acao{r, Conflito})
		case info.Mode()&os.ModeSymlink != 0:
			if apontaPara(r.Destino, origem) {
				acoes = append(acoes, Acao{r, Ok})
			} else {
				acoes = append(acoes, Acao{r, Substituir})
			}
		default:
			// Arquivo ou pasta real: nunca sobrescrever sem decisão explícita.
			acoes = append(acoes, Acao{r, Conflito})
		}
	}
	return acoes
}

func apontaPara(link, alvo string) bool {
	dest, err := os.Readlink(link)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(link), dest)
	}
	return filepath.Clean(dest) == filepath.Clean(alvo)
}

// Opcoes controla a aplicação.
type Opcoes struct {
	// Backup move arquivos reais em conflito para Backup/<timestamp>/ antes de criar o link.
	Backup string
	Agora  func() time.Time
}

// Resultado registra o que foi feito em cada regra.
type Resultado struct {
	Acao   Acao
	Backup string // caminho do backup, se houve
	Erro   error
}

// Aplicar executa criar e substituir. Com Opcoes.Backup, também resolve conflitos
// movendo o arquivo existente para o backup. Sem backup, conflitos são só relatados.
func Aplicar(repo string, acoes []Acao, op Opcoes) []Resultado {
	if op.Agora == nil {
		op.Agora = time.Now
	}
	var res []Resultado
	for _, a := range acoes {
		r := Resultado{Acao: a}
		origem, err := filepath.Abs(filepath.Join(repo, a.Regra.Origem))
		if err != nil {
			r.Erro = err
			res = append(res, r)
			continue
		}
		switch a.Estado {
		case Criar:
		case Substituir:
			if err := os.Remove(a.Regra.Destino); err != nil {
				r.Erro = err
			}
		case Conflito:
			if op.Backup == "" {
				res = append(res, r)
				continue
			}
			dir := filepath.Join(op.Backup, op.Agora().Format("20060102-150405"))
			dst := filepath.Join(dir, filepath.Base(a.Regra.Destino))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				r.Erro = err
			} else if err := os.Rename(a.Regra.Destino, dst); err != nil {
				r.Erro = err
			} else {
				r.Backup = dst
			}
		default:
			res = append(res, r)
			continue
		}
		if r.Erro == nil {
			if err := os.MkdirAll(filepath.Dir(a.Regra.Destino), 0o755); err != nil {
				r.Erro = err
			} else if err := os.Symlink(origem, a.Regra.Destino); err != nil {
				r.Erro = err
			}
		}
		res = append(res, r)
	}
	return res
}

// Desfazer remove os links criados pelo dotlink que apontam para o repositório.
// Arquivos reais e links de outros lugares nunca são tocados.
func Desfazer(repo string, regras []Regra) ([]Regra, error) {
	var removidos []Regra
	for _, r := range regras {
		origem := filepath.Join(repo, r.Origem)
		info, err := os.Lstat(r.Destino)
		if err != nil || info.Mode()&os.ModeSymlink == 0 || !apontaPara(r.Destino, origem) {
			continue
		}
		if err := os.Remove(r.Destino); err != nil {
			return removidos, err
		}
		removidos = append(removidos, r)
	}
	return removidos, nil
}

// Inicializar cria um manifesto inicial no repositório, listando os dotfiles
// existentes na pasta de origem que ainda não estão no manifesto.
func Inicializar(repo, home string) (string, error) {
	manifesto := filepath.Join(repo, "manifesto.txt")
	if _, err := os.Stat(manifesto); err == nil {
		return "", fmt.Errorf("%s já existe", manifesto)
	}
	entradas, err := os.ReadDir(repo)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# origem        destino\n")
	for _, e := range entradas {
		n := e.Name()
		if ignorado(n) {
			continue
		}
		destino := "~/." + n
		if strings.HasPrefix(n, ".") {
			destino = "~/" + n
		}
		fmt.Fprintf(&b, "%-15s %s\n", n, destino)
	}
	if err := os.WriteFile(manifesto, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return manifesto, nil
}

// ignorado diz quais entradas do repositório nunca entram no manifesto.
func ignorado(nome string) bool {
	switch nome {
	case ".git", "manifesto.txt", "README.md", "LICENSE", "Makefile", ".github":
		return true
	}
	return false
}
