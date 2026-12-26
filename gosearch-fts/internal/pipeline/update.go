package pipeline

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
)

// UpdatePaths reindexa caminhos específicos, como os reportados pelo watcher.
// shortcut: não consulta metadados por arquivo, então regrava conteúdo mesmo sem mudança; custo baixo com watcher.
// shortcut: diretório removido não tem seus arquivos varridos aqui, upgrade: prefixo de caminho no store.
func UpdatePaths(ctx context.Context, st *store.Store, paths []string, maxSize int64) (Result, error) {
	start := time.Now()
	if maxSize <= 0 {
		maxSize = 5 << 20
	}

	var b store.Batch
	var r Result
	for _, p := range paths {
		r.Read++
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			b.Deletes = append(b.Deletes, p)
			r.Pruned++
			continue
		}
		it := process(p, store.Meta{}, false, maxSize)
		switch it.kind {
		case kChanged:
			b.Upserts = append(b.Upserts, it.doc)
			r.Updated++
		case kDrop:
			b.Deletes = append(b.Deletes, p)
			r.Skipped++
		default:
			r.Errors++
		}
	}

	if err := st.Apply(ctx, b); err != nil {
		return Result{}, err
	}
	r.Elapsed = time.Since(start)
	return r, nil
}

// Prune remove do índice os arquivos que sumiram do disco e devolve quantos eram.
func Prune(ctx context.Context, st *store.Store) (int, error) {
	snap, err := st.Snapshot(ctx)
	if err != nil {
		return 0, err
	}
	var dels []string
	for p := range snap {
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			dels = append(dels, p)
		}
	}
	return len(dels), st.Apply(ctx, store.Batch{Deletes: dels})
}
