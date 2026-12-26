package pipeline

import (
	"bytes"
	"context"
	"hash/fnv"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/walker"
)

// Config define a execução de uma indexação.
type Config struct {
	Root        string
	Walk        walker.Options
	MaxFileSize int64 // bytes; arquivos maiores são ignorados. Padrão: 5 MiB
	Workers     int   // padrão: runtime.NumCPU()
	BatchSize   int   // alterações por transação. Padrão: 200
}

// Result é o resumo de uma execução.
type Result struct {
	Read      int64 // arquivos examinados
	Updated   int64 // conteúdo novo ou alterado gravado
	Unchanged int64 // mtime e tamanho iguais, ou só metadados atualizados
	Skipped   int64 // binários ou grandes demais; removidos do índice se estavam lá
	Errors    int64 // falhas de leitura; o índice anterior do arquivo é mantido
	Pruned    int64 // removidos do índice porque sumiram do disco
	Elapsed   time.Duration
}

type kind int

const (
	kUnchanged kind = iota
	kTouch          // hash igual, só mtime/tamanho mudaram
	kChanged        // conteúdo novo: reindexa
	kDrop           // binário ou grande demais: remove do índice
	kError
)

type item struct {
	kind kind
	doc  store.Doc
}

type counters struct {
	read, updated, unchanged, skipped, errors atomic.Int64
}

// Run indexa a árvore em cfg.Root de forma incremental.
func Run(ctx context.Context, st *store.Store, cfg Config) (Result, error) {
	start := time.Now()
	if cfg.Workers <= 0 {
		cfg.Workers = runtime.NumCPU()
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 200
	}
	if cfg.MaxFileSize <= 0 {
		cfg.MaxFileSize = 5 << 20
	}

	abs, err := filepath.Abs(cfg.Root)
	if err != nil {
		return Result{}, err
	}
	snap, err := st.Snapshot(ctx)
	if err != nil {
		return Result{}, err
	}

	var c counters
	seen := make(map[string]bool) // só o writer escreve aqui
	paths := make(chan string, 256)
	items := make(chan item, 256)

	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		defer close(paths)
		return walker.Walk(gctx, abs, cfg.Walk, paths)
	})

	var workers sync.WaitGroup
	for i := 0; i < cfg.Workers; i++ {
		workers.Add(1)
		g.Go(func() error {
			defer workers.Done()
			for p := range paths {
				old, known := snap[p]
				it := process(p, old, known, cfg.MaxFileSize)
				select {
				case items <- it:
				case <-gctx.Done():
					return gctx.Err()
				}
			}
			return nil
		})
	}
	go func() {
		workers.Wait()
		close(items)
	}()

	g.Go(func() error {
		var b store.Batch
		flush := func() error {
			if err := st.Apply(gctx, b); err != nil {
				return err
			}
			b = store.Batch{}
			return nil
		}
		for it := range items {
			seen[it.doc.Path] = true
			c.read.Add(1)
			switch it.kind {
			case kChanged:
				b.Upserts = append(b.Upserts, it.doc)
				c.updated.Add(1)
			case kTouch:
				b.Touches = append(b.Touches, it.doc)
				c.unchanged.Add(1)
			case kUnchanged:
				c.unchanged.Add(1)
			case kDrop:
				b.Deletes = append(b.Deletes, it.doc.Path)
				c.skipped.Add(1)
			case kError:
				c.errors.Add(1)
			}
			if len(b.Upserts)+len(b.Touches)+len(b.Deletes) >= cfg.BatchSize {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		return flush()
	})

	if err := g.Wait(); err != nil {
		// Sem poda: uma travessia incompleta apagaria arquivos ainda não vistos.
		return Result{}, err
	}

	prefix := abs + string(filepath.Separator)
	var dels []string
	for p := range snap {
		if strings.HasPrefix(p, prefix) && !seen[p] {
			dels = append(dels, p)
		}
	}
	if err := st.Apply(ctx, store.Batch{Deletes: dels}); err != nil {
		return Result{}, err
	}

	return Result{
		Read:      c.read.Load(),
		Updated:   c.updated.Load(),
		Unchanged: c.unchanged.Load(),
		Skipped:   c.skipped.Load(),
		Errors:    c.errors.Load(),
		Pruned:    int64(len(dels)),
		Elapsed:   time.Since(start),
	}, nil
}

// process decide o que fazer com um arquivo, sem tocar no banco.
func process(path string, old store.Meta, known bool, maxSize int64) item {
	fail := item{kind: kError, doc: store.Doc{Path: path}}

	fi, err := os.Stat(path)
	if err != nil {
		return fail
	}
	size, mt := fi.Size(), fi.ModTime().UnixNano()
	if known && old.Size == size && old.MtimeNS == mt {
		return item{kind: kUnchanged, doc: store.Doc{Path: path}}
	}
	if size > maxSize {
		return item{kind: kDrop, doc: store.Doc{Path: path}}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fail
	}
	if isBinary(data) {
		return item{kind: kDrop, doc: store.Doc{Path: path}}
	}

	h := fnv.New64a()
	h.Write(data)
	sum := h.Sum64()

	doc := store.Doc{
		Path:    path,
		Ext:     strings.ToLower(filepath.Ext(path)),
		Size:    size,
		MtimeNS: mt,
		Hash:    sum,
	}
	if known && old.Hash == int64(sum) {
		return item{kind: kTouch, doc: doc}
	}
	doc.Content = string(data)
	return item{kind: kChanged, doc: doc}
}

// isBinary considera binário um byte nulo nos primeiros 512 bytes.
func isBinary(data []byte) bool {
	n := len(data)
	if n > 512 {
		n = 512
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}
