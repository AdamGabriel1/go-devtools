package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/walker"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func writeFile(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func index(t *testing.T, st *store.Store, root string) Result {
	t.Helper()
	res, err := Run(context.Background(), st, Config{
		Root: root,
		Walk: walker.Options{
			Exts:    map[string]bool{".md": true, ".txt": true},
			Exclude: []string{"node_modules"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func count(t *testing.T, st *store.Store, q string) int {
	t.Helper()
	hits, err := st.Search(context.Background(), q, store.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return len(hits)
}

func TestIncrementalIndexing(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	a := writeFile(t, root, "a.md", []byte("alpha conteudo"))
	writeFile(t, root, "b.md", []byte("beta conteudo"))

	if r := index(t, st, root); r.Updated != 2 {
		t.Fatalf("primeira execução: %+v", r)
	}
	if r := index(t, st, root); r.Updated != 0 || r.Unchanged != 2 {
		t.Fatalf("sem mudanças deveria pular tudo: %+v", r)
	}

	if err := os.WriteFile(a, []byte("gamma conteudo novo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := index(t, st, root); r.Updated != 1 {
		t.Fatalf("arquivo alterado: %+v", r)
	}
	if count(t, st, "gamma") != 1 || count(t, st, "alpha") != 0 {
		t.Fatal("índice não refletiu o conteúdo novo")
	}

	// Mesmo conteúdo com mtime novo: só metadados, sem reindexar.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(a, future, future); err != nil {
		t.Fatal(err)
	}
	if r := index(t, st, root); r.Updated != 0 {
		t.Fatalf("touch não deveria reindexar: %+v", r)
	}
}

func TestBinaryFileIsDroppedFromIndex(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	p := writeFile(t, root, "b.txt", []byte("palavra secreta"))
	index(t, st, root)
	if count(t, st, "secreta") != 1 {
		t.Fatal("texto não indexado")
	}

	if err := os.WriteFile(p, []byte("bin\x00ario"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := index(t, st, root); r.Skipped != 1 {
		t.Fatalf("binário deveria ser ignorado: %+v", r)
	}
	if count(t, st, "secreta") != 0 {
		t.Fatal("versão binária continuou no índice")
	}
}

func TestDeletedFileIsPruned(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	a := writeFile(t, root, "a.md", []byte("removivel"))
	writeFile(t, root, "b.md", []byte("fica"))
	index(t, st, root)

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if r := index(t, st, root); r.Pruned != 1 {
		t.Fatalf("poda: %+v", r)
	}
	if count(t, st, "removivel") != 0 {
		t.Fatal("arquivo apagado continuou na busca")
	}
	s, err := st.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Files != 1 {
		t.Fatalf("esperava 1 arquivo, got %d", s.Files)
	}
}

func TestExcludedAndUnknownExtensionsAreIgnored(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	writeFile(t, root, "ok.md", []byte("visivel"))
	writeFile(t, root, "lixo.exe", []byte("visivel"))
	writeFile(t, root, "node_modules/pkg.md", []byte("visivel"))

	index(t, st, root)
	if n := count(t, st, "visivel"); n != 1 {
		t.Fatalf("esperava só ok.md, got %d resultados", n)
	}
}

func TestCancelledRunNeverPrunes(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	a := writeFile(t, root, "a.md", []byte("guardado"))
	index(t, st, root)
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, st, Config{
		Root: root,
		Walk: walker.Options{Exts: map[string]bool{".md": true}},
	})
	if err == nil {
		t.Fatal("esperava erro de cancelamento")
	}
	if count(t, st, "guardado") != 1 {
		t.Fatal("execução cancelada apagou entradas do índice")
	}
}

func TestUpdatePathsIndexesAndRemoves(t *testing.T) {
	root := t.TempDir()
	st := newStore(t)
	ctx := context.Background()

	a := writeFile(t, root, "a.md", []byte("novo termo"))
	r, err := UpdatePaths(ctx, st, []string{a}, 0)
	if err != nil || r.Updated != 1 {
		t.Fatalf("indexar caminho: %+v, %v", r, err)
	}
	if count(t, st, "novo") != 1 {
		t.Fatal("caminho atualizado não aparece na busca")
	}

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	r, err = UpdatePaths(ctx, st, []string{a}, 0)
	if err != nil || r.Pruned != 1 {
		t.Fatalf("remover caminho: %+v, %v", r, err)
	}
	if count(t, st, "novo") != 0 {
		t.Fatal("caminho removido continuou na busca")
	}
}
