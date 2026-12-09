// gerenciador-projetos-locais: escaneia uma pasta de projetos e mostra o estado
// de cada um: branch, alterações, stashes, commits não enviados ou atrasados,
// remote ausente, HEAD destacado e pastas sem Git.
//
//	gpl -dir ~/projetos                     tabela de todos
//	gpl -dir ~/projetos -problemas          só os que precisam de atenção
//	gpl -dir ~/projetos -fetch -problemas   atualiza remotos antes (rede)
//	gpl -dir ~/projetos -check              código de saída 1 se houver problemas (CI, scripts)
//	gpl -dir ~/projetos -json               saída em JSON
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const versao = "1.0.0"

// codigoAtencao é o código de saída de -check quando há projetos com problemas.
const codigoAtencao = 1

func main() {
	codigo, err := executar(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(2)
	}
	os.Exit(codigo)
}

func executar(args []string, out io.Writer) (int, error) {
	fs := flag.NewFlagSet("gpl", flag.ContinueOnError)
	dir := fs.String("dir", ".", "pasta que contém os projetos")
	profundidade := fs.Int("profundidade", 1, "níveis de pasta a procurar por repositórios")
	ignorar := fs.String("ignorar", "", "nomes de pastas a pular, separados por vírgula")
	fetch := fs.Bool("fetch", false, "roda git fetch antes de comparar com o remoto")
	problemas := fs.Bool("problemas", false, "mostra só os projetos com problemas")
	asJSON := fs.Bool("json", false, "saída em JSON")
	check := fs.Bool("check", false, "sai com código 1 se houver problemas")
	mostrarVersao := fs.Bool("versao", false, "mostra a versão")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if *mostrarVersao {
		fmt.Fprintln(out, "gpl", versao)
		return 0, nil
	}
	if *profundidade < 1 {
		return 2, errors.New("-profundidade deve ser pelo menos 1")
	}
	if _, err := exec.LookPath("git"); err != nil {
		return 2, errors.New("git não encontrado no PATH")
	}

	raiz, err := filepath.Abs(*dir)
	if err != nil {
		return 2, err
	}
	lista := map[string]bool{}
	for _, n := range strings.Split(*ignorar, ",") {
		if n = strings.TrimSpace(n); n != "" {
			lista[n] = true
		}
	}

	projetos, err := Varrer(raiz, *profundidade, lista, Opcoes{Fetch: *fetch, Timeout: 30 * time.Second})
	if err != nil {
		return 2, err
	}
	if *problemas {
		var filtrados []Projeto
		for _, p := range projetos {
			if p.Ocupado() {
				filtrados = append(filtrados, p)
			}
		}
		projetos = filtrados
	}

	if *asJSON {
		if err := ImprimirJSON(out, projetos); err != nil {
			return 2, err
		}
	} else {
		ImprimirTabela(out, projetos, raiz)
		ok, atencao := Resumo(projetos)
		fmt.Fprintf(out, "\n%d ok, %d com atenção\n", ok, atencao)
	}

	if *check {
		if _, atencao := Resumo(projetos); atencao > 0 {
			return codigoAtencao, nil
		}
	}
	return 0, nil
}
