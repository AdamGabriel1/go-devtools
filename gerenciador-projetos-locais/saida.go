package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// ImprimirTabela mostra uma linha por projeto.
func ImprimirTabela(w io.Writer, projetos []Projeto, raiz string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PROJETO\tBRANCH\tSTATUS\tPROBLEMAS")
	for _, p := range projetos {
		status := "ok"
		if p.Ocupado() {
			status = "atenção"
		}
		branch := p.Branch
		if branch == "" {
			branch = "-"
		}
		nome := p.Nome
		if rel := relativo(raiz, p.Caminho); rel != p.Nome {
			nome = rel
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", nome, branch, status, strings.Join(p.Problemas, "; "))
	}
	tw.Flush()
}

// ImprimirJSON grava a lista como JSON formatado.
func ImprimirJSON(w io.Writer, projetos []Projeto) error {
	if projetos == nil {
		projetos = []Projeto{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(projetos)
}

// Resumo conta projetos com e sem problemas.
func Resumo(projetos []Projeto) (ok, atencao int) {
	for _, p := range projetos {
		if p.Ocupado() {
			atencao++
		} else {
			ok++
		}
	}
	return
}

func relativo(raiz, caminho string) string {
	if !strings.HasPrefix(caminho, raiz+"/") {
		return caminho
	}
	return strings.TrimPrefix(caminho, raiz+"/")
}
