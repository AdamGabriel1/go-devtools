// logscope: leitor de logs para o terminal. Filtra por nível e regex, mostra contexto,
// acompanha arquivos em tempo real, gera resumo e saída JSON.
//
//	logscope -nivel ERROR app.log
//	logscope -nivel WARN -grep timeout -C 2 app.log api.log
//	logscope -f -nivel INFO app.log
//	logscope -resumo app.log
//	cat app.log | logscope -json -nivel ERROR
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const (
	corReset = "\033[0m"
	corVerm  = "\033[31m"
	corAmar  = "\033[33m"
	corAzul  = "\033[36m"
	corCinza = "\033[90m"
)

var coresNivel = map[string]string{"FATAL": corVerm, "ERROR": corVerm, "WARN": corAmar, "INFO": corAzul, "DEBUG": corCinza, "TRACE": corCinza}

func colorir(texto, nivel string) string {
	cor, ok := coresNivel[nivel]
	if !ok {
		return texto
	}
	return cor + texto + corReset
}

func main() {
	if err := executar(os.Args[1:], os.Stdout, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(2)
	}
}

func executar(args []string, out io.Writer, in io.Reader) error {
	fs := flag.NewFlagSet("logscope", flag.ContinueOnError)
	nivel := fs.String("nivel", "", "nível mínimo: FATAL, ERROR, WARN, INFO, DEBUG, TRACE")
	grep := fs.String("grep", "", "expressão regular que a linha deve casar")
	inverter := fs.Bool("v", false, "inverte: mostra as linhas que NÃO casam")
	contexto := fs.Int("C", 0, "linhas de contexto antes e depois de cada casamento")
	seguir := fs.Bool("f", false, "acompanha o arquivo (como tail -f); um arquivo ou stdin")
	resumo := fs.Bool("resumo", false, "mostra só a contagem de linhas por nível")
	json := fs.Bool("json", false, "saída em JSON Lines")
	semCor := fs.Bool("sem-cor", false, "desliga as cores")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *contexto < 0 {
		return errors.New("-C não pode ser negativo")
	}

	filtro, err := NovoFiltro(*nivel, *grep)
	if err != nil {
		return err
	}
	esc := &Escritor{W: out, Cor: !*semCor && !*json && !*resumo && ehTerminal(out), JSON: *json, Nomes: fs.NArg() > 1}
	res := NovoResumo()

	fontes := fs.Args()
	if len(fontes) == 0 {
		fontes = []string{"-"}
	}
	if *seguir && len(fontes) > 1 {
		return errors.New("-f aceita um arquivo por vez")
	}

	for _, nome := range fontes {
		janela := NovaJanela(filtro, *inverter, *contexto)
		var r io.Reader = in
		var arq *os.File
		if nome != "-" {
			arq, err = os.Open(nome)
			if err != nil {
				return err
			}
			r = arq
		}
		if *seguir && arq != nil {
			r = &seguidor{arq: arq}
		}
		err := processar(r, nome, janela, esc, res, *resumo, *seguir)
		if arq != nil {
			arq.Close()
		}
		if err != nil {
			return err
		}
	}
	if *resumo {
		res.Imprimir(out)
	}
	return nil
}

func processar(r io.Reader, nome string, j *Janela, esc *Escritor, res *Resumo, soResumo, seguir bool) error {
	leitor := bufio.NewReader(r)
	n := 0
	for {
		linha, err := leitor.ReadString('\n')
		if len(linha) > 0 {
			n++
			for _, s := range j.Empurrar(n, trimFim(linha)) {
				res.Adicionar(s)
				if soResumo {
					continue
				}
				if err := esc.Escrever(nome, s); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) && !seguir {
			return nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
}

func trimFim(s string) string {
	return strings.TrimRight(s, "\r\n")
}

// seguidor lê o arquivo e, no fim, espera novas linhas em vez de encerrar.
type seguidor struct{ arq *os.File }

func (s *seguidor) Read(p []byte) (int, error) {
	for {
		n, err := s.arq.Read(p)
		if n > 0 || (err != nil && !errors.Is(err, io.EOF)) {
			return n, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func ehTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
