// migrakit: gerencia migrações SQL de um banco SQLite.
//
//	migrakit status
//	migrakit up [-n N] [-dry-run]
//	migrakit down [-n N] [-dry-run]
//	migrakit check
//	migrakit new nome_da_migracao
//
// Variáveis de ambiente: MIGRAKIT_DB (padrão app.db), MIGRAKIT_DIR (padrão migrations).
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/AdamGabriel1/go-devtools/migrakit/migrakit"
)

const versao = "1.0.0"

func main() {
	if err := executar(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func uso() {
	fmt.Fprint(os.Stderr, `migrakit — migrações SQL para SQLite

Comandos:
  status                  mostra o estado de cada migração
  up   [-n N] [-dry-run]  aplica as pendentes (ou as N primeiras)
  down [-n N] [-dry-run]  desfaz as últimas N aplicadas (padrão 1)
  check                   confere se o histórico bate com os arquivos
  new  <nome>             cria o próximo arquivo de migração
  versao                  mostra a versão

Opções globais: -db arquivo.db  -dir pasta/
`)
}

func env(nome, padrao string) string {
	if v := os.Getenv(nome); v != "" {
		return v
	}
	return padrao
}

func executar(args []string) error {
	if len(args) == 0 {
		uso()
		return errors.New("informe um comando")
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.Usage = uso
	db := fs.String("db", env("MIGRAKIT_DB", "app.db"), "arquivo SQLite")
	dir := fs.String("dir", env("MIGRAKIT_DIR", "migrations"), "pasta das migrações")
	n := fs.Int("n", 0, "quantidade de migrações (up/down)")
	dry := fs.Bool("dry-run", false, "mostra o SQL sem executar")
	if err := fs.Parse(reordenar(args[1:])); err != nil {
		return err
	}

	switch cmd {
	case "new":
		if fs.NArg() != 1 {
			return errors.New("uso: migrakit new <nome>")
		}
		arq, err := migrakit.Nova(*dir, fs.Arg(0))
		if err != nil {
			return err
		}
		fmt.Println("criada:", arq)
		return nil
	case "versao", "--version":
		fmt.Println("migrakit", versao)
		return nil
	case "status", "up", "down", "check":
		migs, err := migrakit.Carregar(*dir)
		if err != nil {
			return err
		}
		banco, err := migrakit.Abrir(*db)
		if err != nil {
			return err
		}
		defer banco.Fechar()
		return comando(cmd, banco, migs, *n, *dry)
	default:
		uso()
		return fmt.Errorf("comando desconhecido: %s", cmd)
	}
}

func comando(cmd string, banco *migrakit.Banco, migs []migrakit.Migracao, n int, dry bool) error {
	switch cmd {
	case "status":
		sit, err := banco.Situacoes(migs)
		if err != nil {
			return err
		}
		for _, s := range sit {
			nome := ""
			if s.Migracao != nil {
				nome = s.Migracao.Arquivo
			} else {
				nome = fmt.Sprintf("%04d_%s.sql", s.Registro.Versao, s.Registro.Nome)
			}
			em := ""
			if s.Registro != nil {
				em = s.Registro.AplicadaEm.Local().Format("2006-01-02 15:04")
			}
			fmt.Printf("%-10s %-32s %s\n", s.Estado, nome, em)
		}
		return nil
	case "check":
		if err := banco.Verificar(migs); err != nil {
			return err
		}
		fmt.Println("ok: histórico bate com os arquivos")
		return nil
	case "up":
		if dry {
			plano, err := banco.Planejar(migs, "up", n)
			if err != nil {
				return err
			}
			imprimirPlano("up", plano)
			return nil
		}
		feitas, err := banco.Up(migs, n)
		for _, m := range feitas {
			fmt.Println("aplicada:", m.Arquivo)
		}
		if len(feitas) == 0 && err == nil {
			fmt.Println("nada a aplicar")
		}
		return err
	case "down":
		if dry {
			plano, err := banco.Planejar(migs, "down", n)
			if err != nil {
				return err
			}
			imprimirPlano("down", plano)
			return nil
		}
		revertidas, err := banco.Down(migs, n)
		for _, m := range revertidas {
			fmt.Println("revertida:", m.Arquivo)
		}
		if len(revertidas) == 0 && err == nil {
			fmt.Println("nenhuma migração para desfazer")
		}
		return err
	}
	return nil
}

func imprimirPlano(direcao string, migs []migrakit.Migracao) {
	if len(migs) == 0 {
		fmt.Println("nada a", direcao)
		return
	}
	for _, m := range migs {
		sql := m.Up
		if direcao == "down" {
			sql = m.Down
		}
		fmt.Printf("-- %s %s\n%s\n\n", direcao, m.Arquivo, strings.TrimSpace(sql))
	}
}

// reordenar aceita flags depois dos argumentos posicionais.
func reordenar(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") && len(args[i]) > 1 {
			flags = append(flags, args[i])
			if (args[i] == "-n" || args[i] == "-db" || args[i] == "-dir") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, args[i])
		}
	}
	return append(flags, pos...)
}
