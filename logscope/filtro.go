package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Níveis reconhecidos, do mais grave para o menos grave.
var niveis = []string{"FATAL", "ERROR", "WARN", "INFO", "DEBUG", "TRACE"}

var nivelRe = regexp.MustCompile(`\b(FATAL|ERROR|WARN|WARNING|INFO|DEBUG|TRACE)\b`)

// Nivel devolve o nível da linha em maiúsculas (WARNING vira WARN), ou "" se não houver.
func Nivel(linha string) string {
	m := nivelRe.FindString(strings.ToUpper(linha))
	if m == "WARNING" {
		return "WARN"
	}
	return m
}

func nivelValido(n string) bool {
	return ordem(n) > 0
}

// nivelAtinge diz se o nível da linha é igual ou mais grave que o mínimo.
func nivelAtinge(nivel, minimo string) bool {
	if minimo == "" {
		return true
	}
	return ordem(nivel) > 0 && ordem(nivel) >= ordem(minimo)
}

// Filtro combina nível mínimo e expressão regular.
type Filtro struct {
	NivelMinimo string
	Padrao      *regexp.Regexp
}

// NovoFiltro valida as opções. nivel vazio = sem filtro; padrao vazio = sem regex.
func NovoFiltro(nivel, padrao string) (*Filtro, error) {
	f := &Filtro{NivelMinimo: strings.ToUpper(nivel)}
	if f.NivelMinimo == "WARNING" {
		f.NivelMinimo = "WARN"
	}
	if f.NivelMinimo != "" && !nivelValido(f.NivelMinimo) {
		return nil, fmt.Errorf("nível inválido: %q (use FATAL, ERROR, WARN, INFO, DEBUG ou TRACE)", nivel)
	}
	if padrao != "" {
		re, err := regexp.Compile(padrao)
		if err != nil {
			return nil, fmt.Errorf("expressão regular inválida: %w", err)
		}
		f.Padrao = re
	}
	return f, nil
}

// Aceita diz se a linha passa pelo filtro.
func (f *Filtro) Aceita(linha string) bool {
	if f.NivelMinimo != "" && !nivelAtinge(Nivel(linha), f.NivelMinimo) {
		return false
	}
	if f.Padrao != nil && !f.Padrao.MatchString(linha) {
		return false
	}
	return true
}
