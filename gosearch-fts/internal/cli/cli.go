package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/pipeline"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/store"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/walker"
)

const usage = `uso: gosearch <comando> [argumentos] [opções]

comandos:
  index <dir>      indexa a árvore de forma incremental
  search <termo>   busca no índice
  watch <dir>      indexa e mantém o índice atualizado em tempo real
  stats            mostra o estado do índice
  prune            remove do índice arquivos que sumiram do disco
  serve            abre a interface web local

o argumento posicional vem antes das opções, ex.: gosearch index ./docs --db x.db
`

const (
	defaultExts    = ".md,.txt,.go,.py,.cs,.json,.csv,.log"
	defaultExclude = ".git,node_modules"
	defaultDB      = "gosearch.db"
)

// Run despacha o comando escolhido.
func Run(ctx context.Context, args []string, out, errw io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(errw, usage)
		return errors.New("comando ausente")
	}
	switch args[0] {
	case "index":
		return runIndex(ctx, args[1:], out)
	case "search":
		return runSearch(ctx, args[1:], out)
	case "watch":
		return runWatch(ctx, args[1:], out)
	case "stats":
		return runStats(ctx, args[1:], out)
	case "prune":
		return runPrune(ctx, args[1:], out)
	case "serve":
		return runServe(ctx, args[1:], out)
	case "-h", "--help", "help":
		fmt.Fprint(out, usage)
		return nil
	default:
		fmt.Fprint(errw, usage)
		return fmt.Errorf("comando desconhecido: %q", args[0])
	}
}

// common agrupa as opções compartilhadas por index e watch.
type common struct {
	db      string
	exts    string
	exclude string
	maxSize int64
	workers int
}

func addCommon(fl *flag.FlagSet, c *common) {
	fl.StringVar(&c.db, "db", defaultDB, "caminho do banco SQLite")
	fl.StringVar(&c.exts, "ext", defaultExts, "extensões indexadas, separadas por vírgula")
	fl.StringVar(&c.exclude, "exclude", defaultExclude, "nomes ignorados, separados por vírgula")
	fl.Int64Var(&c.maxSize, "max-file-size", 5<<20, "tamanho máximo do arquivo em bytes")
	fl.IntVar(&c.workers, "workers", 0, "workers concorrentes (0 = núcleos)")
}

func (c *common) pipelineConfig(root string) pipeline.Config {
	return pipeline.Config{
		Root:        root,
		Walk:        walker.Options{Exts: extSet(c.exts), Exclude: parseList(c.exclude)},
		MaxFileSize: c.maxSize,
		Workers:     c.workers,
	}
}

// splitArgs separa o argumento posicional das opções.
func splitArgs(name string, args []string, fl *flag.FlagSet) (string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", fmt.Errorf("%s: argumento obrigatório", name)
	}
	if err := fl.Parse(args[1:]); err != nil {
		return "", err
	}
	return args[0], nil
}

func parseList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// extSet normaliza extensões para minúsculas e com ponto, ex.: "md" vira ".md".
func extSet(s string) map[string]bool {
	m := make(map[string]bool)
	for _, e := range parseList(s) {
		e = strings.ToLower(e)
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		m[e] = true
	}
	return m
}

func openStore(ctx context.Context, db string) (*store.Store, error) {
	abs, err := filepath.Abs(db)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, abs)
}

func printResult(w io.Writer, r pipeline.Result) {
	fmt.Fprintf(w,
		"lidos: %d\natualizados: %d\nsem alteração: %d\nignorados: %d\nerros: %d\nremovidos do índice: %d\ntempo total: %s\n",
		r.Read, r.Updated, r.Unchanged, r.Skipped, r.Errors, r.Pruned, r.Elapsed.Round(time.Millisecond))
}

func runIndex(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("index", flag.ContinueOnError)
	var c common
	addCommon(fl, &c)
	dir, err := splitArgs("index", args, fl)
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
	return nil
}

func runPrune(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("prune", flag.ContinueOnError)
	db := fl.String("db", defaultDB, "caminho do banco SQLite")
	if err := fl.Parse(args); err != nil {
		return err
	}

	st, err := openStore(ctx, *db)
	if err != nil {
		return err
	}
	defer st.Close()

	n, err := pipeline.Prune(ctx, st)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "removidos do índice: %d\n", n)
	return nil
}
