package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
)

func runSearch(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("search", flag.ContinueOnError)
	db := fl.String("db", defaultDB, "caminho do banco SQLite")
	ext := fl.String("ext", "", "filtra por extensões, separadas por vírgula")
	limit := fl.Int("limit", 20, "número máximo de resultados")
	asJSON := fl.Bool("json", false, "saída em JSON")
	noColor := fl.Bool("no-color", false, "desativa cores")
	query, err := splitArgs("search", args, fl)
	if err != nil {
		return err
	}

	st, err := openStore(ctx, *db)
	if err != nil {
		return err
	}
	defer st.Close()

	var exts []string
	for e := range extSet(*ext) {
		exts = append(exts, e)
	}
	sort.Strings(exts)

	hits, err := st.Search(ctx, query, store.SearchOptions{Exts: exts, Limit: *limit})
	if err != nil {
		return err
	}

	if *asJSON {
		if hits == nil {
			hits = []store.Hit{}
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)
	}
	if len(hits) == 0 {
		fmt.Fprintln(out, "nenhum resultado")
		return nil
	}

	on, off := "**", "**"
	if !*noColor && isTerminal(out) {
		on, off = "\x1b[1;33m", "\x1b[0m"
	}
	hl := strings.NewReplacer("[[", on, "]]", off)

	for i, h := range hits {
		fmt.Fprintf(out, "%2d. %s  (relevância %.2f)\n", i+1, h.Path, -h.Score)
		snippet := strings.Join(strings.Fields(h.Snippet), " ")
		fmt.Fprintf(out, "    %s\n", hl.Replace(snippet))
	}
	return nil
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
