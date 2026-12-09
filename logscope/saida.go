package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Escritor formata as linhas emitidas.
type Escritor struct {
	W     io.Writer
	Cor   bool
	JSON  bool
	Nomes bool // prefixa com o nome do arquivo
}

type registroJSON struct {
	Arquivo string `json:"arquivo,omitempty"`
	Linha   int    `json:"linha"`
	Nivel   string `json:"nivel"`
	Texto   string `json:"texto"`
	Casou   bool   `json:"casou"`
}

func (e *Escritor) Escrever(arquivo string, s Saida) error {
	if e.JSON {
		reg := registroJSON{Linha: s.Numero, Nivel: s.Nivel, Texto: s.Texto, Casou: s.Casou}
		if e.Nomes {
			reg.Arquivo = arquivo
		}
		return json.NewEncoder(e.W).Encode(reg)
	}
	texto := s.Texto
	if e.Cor && s.Casou {
		texto = colorir(texto, s.Nivel)
	} else if e.Cor {
		texto = corCinza + texto + corReset
	}
	prefixo := ""
	if e.Nomes {
		prefixo = arquivo + ":"
	}
	_, err := fmt.Fprintln(e.W, prefixo+texto)
	return err
}

// Resumo conta linhas por nível.
type Resumo struct {
	Total    int
	PorNivel map[string]int
}

func NovoResumo() *Resumo { return &Resumo{PorNivel: map[string]int{}} }

func (r *Resumo) Adicionar(s Saida) {
	if !s.Casou {
		return
	}
	r.Total++
	nivel := s.Nivel
	if nivel == "" {
		nivel = "(sem nível)"
	}
	r.PorNivel[nivel]++
}

func (r *Resumo) Imprimir(w io.Writer) {
	fmt.Fprintf(w, "linhas: %d\n", r.Total)
	chaves := make([]string, 0, len(r.PorNivel))
	for k := range r.PorNivel {
		chaves = append(chaves, k)
	}
	sort.Slice(chaves, func(i, j int) bool { return ordem(chaves[i]) > ordem(chaves[j]) })
	for _, k := range chaves {
		fmt.Fprintf(w, "  %-12s %d\n", strings.ToUpper(k), r.PorNivel[k])
	}
}

func ordem(nivel string) int {
	for i, n := range niveis {
		if n == nivel {
			return len(niveis) - i
		}
	}
	return 0
}
