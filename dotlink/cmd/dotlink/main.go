// dotlink: mantém dotfiles em um repositório e os espalha pelo $HOME com links simbólicos.
//
//	dotlink init                      cria manifesto.txt a partir dos arquivos do repositório
//	dotlink status                    mostra o plano, sem alterar nada
//	dotlink apply [--backup]          cria/atualiza os links; --backup move conflitos para backup
//	dotlink unlink                    remove só os links criados pelo dotlink
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AdamGabriel1/go-devtools/dotlink"
)

const versao = "1.0.0"

func main() {
	if err := executar(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func uso() {
	fmt.Fprint(os.Stderr, `dotlink — dotfiles como links simbólicos

Uso:
  dotlink init                  cria manifesto.txt a partir do repositório
  dotlink status                mostra o que seria feito (padrão)
  dotlink apply [--backup]      aplica o plano; --backup move arquivos em conflito
  dotlink unlink                remove os links criados pelo dotlink
  dotlink versao

Opções globais (antes do comando ou por comando):
  -repo        pasta do repositório (padrão: $DOTLINK_REPO ou diretório atual)
  -manifesto   arquivo de regras (padrão: <repo>/manifesto.txt)
`)
}

func executar(args []string) error {
	cmd := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.Usage = uso
	repo := fs.String("repo", padrao("DOTLINK_REPO", "."), "pasta do repositório")
	manifesto := fs.String("manifesto", "", "arquivo de regras")
	backup := fs.Bool("backup", false, "(apply) move arquivos em conflito para ~/.dotlink-backup/<data>/")
	if err := fs.Parse(args); err != nil {
		return err
	}
	repoAbs, err := filepath.Abs(*repo)
	if err != nil {
		return err
	}
	if *manifesto == "" {
		*manifesto = filepath.Join(repoAbs, "manifesto.txt")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	switch cmd {
	case "init":
		p, err := dotlink.Inicializar(repoAbs, home)
		if err != nil {
			return err
		}
		fmt.Println("manifesto criado:", p, "- revise antes de aplicar")
	case "status":
		regras, err := carregar(*manifesto, home)
		if err != nil {
			return err
		}
		imprimir(dotlink.Planejar(repoAbs, regras))
	case "apply":
		regras, err := carregar(*manifesto, home)
		if err != nil {
			return err
		}
		op := dotlink.Opcoes{}
		if *backup {
			op.Backup = filepath.Join(home, ".dotlink-backup")
		}
		falhas := 0
		for _, r := range dotlink.Aplicar(repoAbs, dotlink.Planejar(repoAbs, regras), op) {
			switch {
			case r.Erro != nil:
				falhas++
				fmt.Printf("FALHA       %s: %v\n", r.Acao.Regra.Destino, r.Erro)
			case r.Backup != "":
				fmt.Printf("backup      %s -> %s\n", r.Acao.Regra.Destino, r.Backup)
				fmt.Printf("linkado     %s\n", r.Acao.Regra.Destino)
			case r.Acao.Estado == dotlink.Criar || r.Acao.Estado == dotlink.Substituir:
				fmt.Printf("%-11s %s\n", "linkado", r.Acao.Regra.Destino)
			case r.Acao.Estado == dotlink.Conflito:
				fmt.Printf("conflito    %s (use --backup para mover o arquivo)\n", r.Acao.Regra.Destino)
			}
		}
		if falhas > 0 {
			return fmt.Errorf("%d regra(s) falharam", falhas)
		}
	case "unlink":
		regras, err := carregar(*manifesto, home)
		if err != nil {
			return err
		}
		removidos, err := dotlink.Desfazer(repoAbs, regras)
		for _, r := range removidos {
			fmt.Println("removido", r.Destino)
		}
		if err != nil {
			return err
		}
		fmt.Printf("%d link(s) removido(s)\n", len(removidos))
	case "versao", "--version":
		fmt.Println("dotlink", versao)
	case "ajuda", "-h", "--help":
		uso()
	default:
		uso()
		return errors.New("comando desconhecido: " + cmd)
	}
	return nil
}

func carregar(caminho, home string) ([]dotlink.Regra, error) {
	f, err := os.Open(caminho)
	if err != nil {
		return nil, fmt.Errorf("manifesto: %w (rode 'dotlink init' para criar um)", err)
	}
	defer f.Close()
	return dotlink.Ler(f, home)
}

func imprimir(acoes []dotlink.Acao) {
	for _, a := range acoes {
		fmt.Printf("%-16s %-45s -> %s\n", a.Estado, a.Regra.Destino, a.Regra.Origem)
	}
}

func padrao(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	return def
}
