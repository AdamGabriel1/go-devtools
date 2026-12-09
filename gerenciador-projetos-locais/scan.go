package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Varrer percorre root até a profundidade indicada. Profundidade 1 = subpastas diretas.
// Uma pasta que é repositório Git não é descida: seus subdiretórios não são projetos.
// Pastas ocultas e as da lista ignorar são puladas.
func Varrer(root string, profundidade int, ignorar map[string]bool, op Opcoes) ([]Projeto, error) {
	var out []Projeto
	var caminhar func(dir string, nivel int) error
	caminhar = func(dir string, nivel int) error {
		entradas, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entradas {
			nome := e.Name()
			if !e.IsDir() || strings.HasPrefix(nome, ".") || ignorar[nome] {
				continue
			}
			caminho := filepath.Join(dir, nome)
			if ehRepositorio(caminho) || nivel >= profundidade {
				out = append(out, Inspecionar(caminho, op))
				continue
			}
			if err := caminhar(caminho, nivel+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := caminhar(root, 1); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Caminho < out[j].Caminho })
	return out, nil
}

func ehRepositorio(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}
