package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"

	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/web"
	"github.com/AdamGabriel1/go-devtools/gosearch-fts/internal/webapi"
)

func runServe(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("serve", flag.ContinueOnError)
	db := fl.String("db", defaultDB, "caminho do banco SQLite")
	addr := fl.String("addr", "127.0.0.1:8091", "endereço local da interface web")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if !web.IsLoopback(*addr) {
		return fmt.Errorf("--addr deve ser local (127.0.0.1, ::1 ou localhost), recebido %q", *addr)
	}

	st, err := openStore(ctx, *db)
	if err != nil {
		return err
	}
	defer st.Close()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "gosearch em http://%s (Ctrl+C encerra)\n", ln.Addr())
	def := webapi.Defaults{Exts: defaultExts, Exclude: defaultExclude, MaxFileSize: 5 << 20}
	return web.Serve(ctx, ln, webapi.Handler(st, def, extSet, parseList))
}
