package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Options configura a observação.
type Options struct {
	Root     string
	Exts     map[string]bool // vazio aceita todas
	Exclude  []string        // nomes de diretórios ou arquivos ignorados
	Debounce time.Duration   // padrão: 300 ms
}

// Run observa Root recursivamente e chama onBatch com os caminhos alterados
// depois de um período sem novos eventos. Retorna ao cancelar o contexto.
func Run(ctx context.Context, opt Options, onBatch func(paths []string) error) error {
	root, err := filepath.Abs(opt.Root)
	if err != nil {
		return err
	}
	if opt.Debounce <= 0 {
		opt.Debounce = 300 * time.Millisecond
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("criar watcher: %w", err)
	}
	defer w.Close()

	ignored := func(p string) bool {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return false
		}
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			for _, ex := range opt.Exclude {
				if part == ex {
					return true
				}
			}
		}
		return false
	}
	accepted := func(p string) bool {
		return len(opt.Exts) == 0 || opt.Exts[strings.ToLower(filepath.Ext(p))]
	}

	// addTree registra os diretórios sob dir e devolve os arquivos aceitos encontrados.
	addTree := func(dir string) []string {
		var files []string
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ignored(p) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				_ = w.Add(p)
				return nil
			}
			if d.Type().IsRegular() && accepted(p) {
				files = append(files, p)
			}
			return nil
		})
		return files
	}

	pending := make(map[string]struct{})
	addTree(root) // a indexação inicial já cuidou dos arquivos existentes

	var timer *time.Timer
	var fire <-chan time.Time
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		paths := make([]string, 0, len(pending))
		for p := range pending {
			paths = append(paths, p)
		}
		clear(pending)
		return onBatch(paths)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			fmt.Fprintln(os.Stderr, "watcher:", err)

		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Op == fsnotify.Chmod || ignored(ev.Name) {
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
					for _, f := range addTree(ev.Name) {
						pending[f] = struct{}{}
					}
				}
			}
			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 || accepted(ev.Name) {
				pending[ev.Name] = struct{}{}
			}

			if timer == nil {
				timer = time.NewTimer(opt.Debounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(opt.Debounce)
			}
			fire = timer.C

		case <-fire:
			fire = nil
			if err := flush(); err != nil {
				fmt.Fprintln(os.Stderr, "erro ao atualizar:", err)
			}
		}
	}
}
