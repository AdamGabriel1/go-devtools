package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"time"
)

func runStats(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("stats", flag.ContinueOnError)
	db := fl.String("db", defaultDB, "caminho do banco SQLite")
	if err := fl.Parse(args); err != nil {
		return err
	}

	st, err := openStore(ctx, *db)
	if err != nil {
		return err
	}
	defer st.Close()

	s, err := st.Stats(ctx)
	if err != nil {
		return err
	}

	last := "nunca"
	if !s.LastIndexed.IsZero() {
		last = s.LastIndexed.Format(time.DateTime)
	}
	fmt.Fprintf(out, "arquivos indexados: %d\ntamanho dos arquivos: %s\ntamanho do índice em disco: %s\núltima indexação: %s\n",
		s.Files, humanBytes(s.SourceBytes), humanBytes(s.IndexBytes), last)

	exts := make([]string, 0, len(s.ByExt))
	for e := range s.ByExt {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	if len(exts) > 0 {
		fmt.Fprintln(out, "por extensão:")
	}
	for _, e := range exts {
		fmt.Fprintf(out, "  %-8s %d\n", e, s.ByExt[e])
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
