// Command apiscope é um dashboard interativo de terminal para consultar APIs
// REST: executa requisições HTTP, inspeciona respostas JSON, mantém histórico
// e coleções em SQLite e exporta resultados para CSV ou JSON.
//
// Uso:
//
//	apiscope                                   # abre a TUI
//	apiscope export --id <id> --format csv|json --out <arquivo>
//	apiscope vault --project <p> --env <e> [serve]
//	apiscope diff <id> <id>
//	apiscope collections                       # lista coleções no terminal
//	apiscope version                           # mostra a versão
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/AdamGabriel1/go-devtools/apiscope/internal/config"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/diff"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/export"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/store"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/tui"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/vault"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/web"
	"github.com/AdamGabriel1/go-devtools/apiscope/internal/webapi"
)

const version = "1.0.0"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "export":
			runExport(os.Args[2:])
			return
		case "serve":
			runServe(os.Args[2:])
			return
		case "vault":
			runVault(os.Args[2:])
			return
		case "diff":
			runDiff(os.Args[2:])
			return
		case "collections":
			runCollections()
			return
		case "version", "--version", "-v":
			fmt.Printf("apiscope %s\n", version)
			return
		case "help", "--help", "-h":
			printUsage(os.Stdout)
			return
		default:
			fmt.Fprintf(os.Stderr, "comando desconhecido: %s\n\n", os.Args[1])
			printUsage(os.Stderr)
			os.Exit(2)
		}
	}
	runTUI()
}

// runTUI inicia a interface interativa.
func runTUI() {
	cfg := config.Load()
	st, err := store.Open(cfg.DBFile())
	if err != nil {
		fmt.Fprintf(os.Stderr, "apiscope: não foi possível abrir o banco (%s): %v\n", cfg.DBFile(), err)
		os.Exit(1)
	}
	defer st.Close()

	p := tea.NewProgram(tui.New(st, cfg), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "apiscope: erro na TUI: %v\n", err)
		os.Exit(1)
	}
}

// runExport implementa: apiscope export --id <id> --format csv|json --out <arquivo>
func runExport(args []string) {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	id := fs.Int64("id", 0, "id da entrada do histórico")
	format := fs.String("format", "json", "formato de saída: csv ou json")
	out := fs.String("out", "", "arquivo de saída (obrigatório)")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if *id <= 0 || *out == "" {
		fmt.Fprintln(os.Stderr, "apiscope export: use --id <id> --format csv|json --out <arquivo>")
		fs.PrintDefaults()
		os.Exit(2)
	}
	if !export.ValidateFormat(*format) {
		fmt.Fprintf(os.Stderr, "apiscope export: formato inválido %q (use csv ou json)\n", *format)
		os.Exit(2)
	}

	cfg := config.Load()
	st, err := store.Open(cfg.DBFile())
	if err != nil {
		failF("não foi possível abrir o banco: %v", err)
	}
	defer st.Close()

	h, err := st.GetHistory(*id)
	if err != nil {
		failF("histórico --id %d: %v", *id, err)
	}
	if h.Body == "" {
		failF("a resposta da requisição %d não tem corpo salvo", *id)
	}

	f, err := os.Create(*out)
	if err != nil {
		failF("criando %s: %v", *out, err)
	}
	defer f.Close()

	switch format := *format; format {
	case export.FormatCSV:
		err = export.ExportCSV(f, []byte(h.Body))
	default:
		err = export.ExportJSON(f, []byte(h.Body))
	}
	if err != nil {
		// Remove arquivo parcial em caso de falha.
		_ = os.Remove(*out)
		if int64(len(h.Body)) >= cfg.MaxBodyStoredBytes() {
			failF("o corpo salvo foi truncado em %d KB (max_body_stored_kb), então o export completo não está disponível; aumente o limite em config.json e refaça a requisição", cfg.MaxBodyStored)
		}
		failF("exportação falhou: %v", err)
	}
	fmt.Printf("exportado: %s (%s, %d bytes de resposta)\n", *out, *format, len(h.Body))
}

// runServe implementa: apiscope serve [--addr host:porta]
func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8092", "endereço local da interface web")
	_ = fs.Parse(args) // ExitOnError
	// O servidor expande ${VAR} do ambiente e faz requisições: nunca pode ir para a rede.
	if !web.IsLoopback(*addr) {
		failF("--addr deve ser local (127.0.0.1, ::1 ou localhost), recebido %q", *addr)
	}
	cfg := config.Load()
	st, err := store.Open(cfg.DBFile())
	if err != nil {
		failF("não foi possível abrir o banco: %v", err)
	}
	defer st.Close()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		failF("%v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Printf("apiscope em http://%s (Ctrl+C encerra)\n", ln.Addr())
	if err := web.Serve(ctx, ln, webapi.Handler(st, cfg)); err != nil {
		failF("servidor web: %v", err)
	}
}

// runVault implementa: apiscope vault --project <p> --env <e> [--url <u>] [serve ...]
func runVault(args []string) {
	fs := flag.NewFlagSet("vault", flag.ExitOnError)
	base := os.Getenv("SECRETVAULT_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	fs.StringVar(&base, "url", base, "endereço do SecretVault (ou SECRETVAULT_URL)")
	project := fs.String("project", "", "projeto no cofre")
	env := fs.String("env", "dev", "ambiente: dev, staging ou prod")
	_ = fs.Parse(args) // ExitOnError
	rest := fs.Args()
	if *project == "" || (len(rest) > 0 && rest[0] != "serve") {
		fmt.Fprintln(os.Stderr, "apiscope vault: use --project <p> --env <e> [--url <u>] [serve --addr ...], com SECRETVAULT_TOKEN no ambiente")
		os.Exit(2)
	}
	vars, err := vault.Load(context.Background(), base, os.Getenv("SECRETVAULT_TOKEN"), *project, *env)
	if err != nil {
		failF("%v", err)
	}
	config.SetVars(vars)
	fmt.Fprintf(os.Stderr, "apiscope: %d segredos de %s/%s disponíveis como ${CHAVE}\n", len(vars), *project, *env)
	if len(rest) > 0 {
		runServe(rest[1:])
		return
	}
	runTUI()
}

// runDiff implementa: apiscope diff <id> <id>. Sai com 1 quando há diferença,
// para uso em testes de regressão.
func runDiff(args []string) {
	var ids [2]int64
	ok := len(args) == 2
	for i := 0; ok && i < 2; i++ {
		var err error
		ids[i], err = strconv.ParseInt(args[i], 10, 64)
		ok = err == nil
	}
	if !ok {
		fmt.Fprintln(os.Stderr, "apiscope diff: use diff <id> <id>, com ids do histórico")
		os.Exit(2)
	}
	cfg := config.Load()
	st, err := store.Open(cfg.DBFile())
	if err != nil {
		failDiff(err)
	}
	defer st.Close()
	var h [2]store.HistoryEntry
	for i, id := range ids {
		if h[i], err = st.GetHistory(id); err != nil {
			failDiff(fmt.Errorf("histórico %d: %w", id, err))
		}
	}
	changes, err := diff.JSON([]byte(h[0].Body), []byte(h[1].Body))
	if err != nil {
		failDiff(err)
	}
	if h[0].Status != h[1].Status {
		fmt.Printf("~ status: %d -> %d\n", h[0].Status, h[1].Status)
	}
	for _, c := range changes {
		switch c.Kind {
		case diff.Added:
			fmt.Printf("+ %s: %s\n", c.Path, c.New)
		case diff.Removed:
			fmt.Printf("- %s: %s\n", c.Path, c.Old)
		default:
			fmt.Printf("~ %s: %s -> %s\n", c.Path, c.Old, c.New)
		}
	}
	if len(changes) > 0 || h[0].Status != h[1].Status {
		st.Close()
		os.Exit(1)
	}
	fmt.Println("sem diferenças")
}

// failDiff usa 2, como o diff do sistema: 1 significa "são diferentes".
func failDiff(err error) {
	fmt.Fprintf(os.Stderr, "apiscope diff: %v\n", err)
	os.Exit(2)
}

// runCollections lista as coleções salvas no terminal.
func runCollections() {
	cfg := config.Load()
	st, err := store.Open(cfg.DBFile())
	if err != nil {
		failF("não foi possível abrir o banco: %v", err)
	}
	defer st.Close()

	cols, err := st.ListCollections()
	if err != nil {
		failF("listando coleções: %v", err)
	}
	if len(cols) == 0 {
		fmt.Println("nenhuma coleção salva — favorite na TUI com ctrl+f na aba History")
		return
	}
	for _, c := range cols {
		fmt.Printf("%4d  %-16s %-7s %s\n", c.ID, c.Name, c.Method, c.URL)
	}
}

func failF(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "apiscope: "+format+"\n", args...)
	os.Exit(1)
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `apiscope — dashboard de terminal para APIs REST

Uso:
  apiscope                                   abre a TUI interativa
  apiscope export --id <id> --format csv|json --out <arquivo>
                                             exporta uma resposta do histórico
  apiscope collections                       lista as coleções salvas
  apiscope serve [--addr 127.0.0.1:8092]     abre a interface web local
  apiscope vault --project <p> --env <e> [--url <u>] [serve]
                                             usa os segredos do SecretVault como ${CHAVE}
                                             (token em SECRETVAULT_TOKEN)
  apiscope diff <id> <id>                    compara duas respostas (sai com 1 se diferem)
  apiscope version                           mostra a versão
`)
}
