package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/walker"
)

const benchFiles = 5000

func benchTree(b *testing.B) string {
	b.Helper()
	root := b.TempDir()
	body := strings.Repeat("lorem ipsum dolor sit amet ", 40)
	for i := 0; i < benchFiles; i++ {
		dir := filepath.Join(root, fmt.Sprintf("d%02d", i%20))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		content := fmt.Sprintf("nota %d sobre gopher e sqlite\n%s", i, body)
		name := filepath.Join(dir, fmt.Sprintf("f%05d.md", i))
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func benchConfig(root string) Config {
	return Config{Root: root, Walk: walker.Options{Exts: map[string]bool{".md": true}}}
}

func openBench(b *testing.B, path string) *store.Store {
	b.Helper()
	st, err := store.Open(context.Background(), path)
	if err != nil {
		b.Fatal(err)
	}
	return st
}

// BenchmarkColdIndex mede a primeira indexação, com banco vazio a cada iteração.
func BenchmarkColdIndex(b *testing.B) {
	root := benchTree(b)
	cfg := benchConfig(root)
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		st := openBench(b, filepath.Join(b.TempDir(), "idx.db"))
		b.StartTimer()
		if _, err := Run(context.Background(), st, cfg); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		st.Close()
	}
	b.ReportMetric(float64(benchFiles*b.N)/b.Elapsed().Seconds(), "arquivos/s")
}

// BenchmarkWarmIndex mede a reexecução incremental, sem mudanças no disco.
func BenchmarkWarmIndex(b *testing.B) {
	root := benchTree(b)
	cfg := benchConfig(root)
	st := openBench(b, filepath.Join(b.TempDir(), "idx.db"))
	b.Cleanup(func() { st.Close() })

	if _, err := Run(context.Background(), st, cfg); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Run(context.Background(), st, cfg); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSearch mede a busca bm25 com snippet sobre o índice completo.
func BenchmarkSearch(b *testing.B) {
	root := benchTree(b)
	st := openBench(b, filepath.Join(b.TempDir(), "idx.db"))
	b.Cleanup(func() { st.Close() })

	ctx := context.Background()
	if _, err := Run(ctx, st, benchConfig(root)); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := st.Search(ctx, "gopher sqlite", store.SearchOptions{Limit: 20})
		if err != nil {
			b.Fatal(err)
		}
		if len(hits) != 20 {
			b.Fatalf("esperava 20 resultados, veio %d", len(hits))
		}
	}
}
