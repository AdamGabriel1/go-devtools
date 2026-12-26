package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/pipeline"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/watcher"
)

func runWatch(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("watch", flag.ContinueOnError)
	var c common
	addCommon(fl, &c)
	dir, err := splitArgs("watch", args, fl)
	if err != nil {
		return err
	}

	st, err := openStore(ctx, c.db)
	if err != nil {
		return err
	}
	defer st.Close()

	res, err := pipeline.Run(ctx, st, c.pipelineConfig(dir))
	if err != nil {
		return err
	}
	printResult(out, res)
	fmt.Fprintln(out, "observando alterações (Ctrl+C para sair)")

	err = watcher.Run(ctx, watcher.Options{
		Root:     dir,
		Exts:     extSet(c.exts),
		Exclude:  parseList(c.exclude),
		Debounce: 300 * time.Millisecond,
	}, func(paths []string) error {
		r, err := pipeline.UpdatePaths(ctx, st, paths, c.maxSize)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d atualizados, %d removidos, %d ignorados\n",
			time.Now().Format(time.TimeOnly), r.Updated, r.Pruned, r.Skipped)
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
