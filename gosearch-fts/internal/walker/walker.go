package walker

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Options define o que a travessia considera.
type Options struct {
	Exts    map[string]bool // extensões com ponto e minúsculas, ex.: ".md"; vazio aceita todas
	Exclude []string        // nomes de arquivos ou diretórios ignorados
}

// Walk percorre root e envia caminhos absolutos dos arquivos elegíveis para out.
// Ao terminar, quem chama fecha out (aqui não fecha, para o chamador decidir).
// shortcut: .gitignore só com padrões de nome simples (sem negação "!" e sem barras no meio),
// upgrade para uma lib de gitignore completa se precisar de padrões com caminho.
func Walk(ctx context.Context, root string, opt Options, out chan<- string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	ignores := append(append([]string{}, opt.Exclude...), readGitignore(abs)...)

	return filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if p == abs {
				return err // raiz inacessível é erro de verdade
			}
			return nil // entrada ilegível: segue sem abortar
		}
		if p != abs && matchAny(d.Name(), ignores) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil // symlinks e dispositivos ficam de fora
		}
		if len(opt.Exts) > 0 && !opt.Exts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		select {
		case out <- p:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// readGitignore lê os padrões simples do .gitignore da raiz.
func readGitignore(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return nil
	}
	var pats []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "/"))
		if line == "" || strings.HasPrefix(line, "#") || strings.ContainsAny(line, "/!") {
			continue
		}
		pats = append(pats, line)
	}
	return pats
}

func matchAny(name string, pats []string) bool {
	for _, p := range pats {
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}
