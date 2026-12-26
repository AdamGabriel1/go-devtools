package watcher

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWatcherReportsNewFile(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got := make(chan []string, 1)
	go Run(ctx, Options{
		Root:     root,
		Exts:     map[string]bool{".md": true},
		Debounce: 50 * time.Millisecond,
	}, func(paths []string) error {
		select {
		case got <- paths:
		default:
		}
		return nil
	})

	// shortcut: sleep para dar tempo de registrar os watches; upgrade: sinal de "pronto" do watcher.
	time.Sleep(200 * time.Millisecond)

	p := filepath.Join(root, "novo.md")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case paths := <-got:
		if !slices.Contains(paths, p) {
			t.Fatalf("caminho esperado %s, recebido %v", p, paths)
		}
	case <-ctx.Done():
		t.Fatal("nenhum evento em 5 s")
	}
}
