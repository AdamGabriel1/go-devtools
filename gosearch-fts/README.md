# gosearch-fts

Indexador e buscador full-text local para arquivos de texto. Varre uma árvore de diretórios, indexa em SQLite FTS5 de forma incremental e busca com ranking bm25 e trechos destacados.

## Recursos

- Indexação concorrente (caminhar → ler → hashear → gravar em lotes)
- Incremental: compara tamanho e `mtime`, e só reindexa quando o hash muda
- Poda automática de arquivos apagados do disco
- Ignora binários (byte nulo nos primeiros 512 bytes) e arquivos acima de `--max-file-size`
- Busca com `bm25()` para relevância e `snippet()` para trechos com destaque
- Saída colorida no terminal ou JSON com `--json`
- Modo `watch` com `fsnotify` e debounce de 300 ms
- Cancelamento limpo com Ctrl+C

## Requisitos

- Go 1.22 ou superior
- Não precisa de CGO: o driver `modernc.org/sqlite` é puro Go e já inclui FTS5

## Instalação

```bash
go mod tidy
go build -o gosearch ./cmd/gosearch
```

## Uso

### Indexar

```bash
./gosearch index ~/notas --db ~/.gosearch.db
```

Saída de exemplo:

```
lidos: 1243
atualizados: 1240
sem alteração: 0
ignorados: 3
erros: 0
removidos do índice: 0
tempo total: 412ms
```

Opções:

| Flag | Padrão | Descrição |
|------|--------|-----------|
| `--db` | `gosearch.db` | Caminho do banco |
| `--ext` | `.md,.txt,.go,.py,.cs,.json,.csv,.log` | Extensões indexadas |
| `--exclude` | `.git,node_modules` | Nomes de diretórios ou arquivos ignorados |
| `--max-file-size` | `5242880` (5 MiB) | Tamanho máximo em bytes |
| `--workers` | núcleos da máquina | Workers concorrentes |

Na raiz, o `.gitignore` também é lido. Só os padrões simples de nome são aplicados: linhas com `/` no meio e negações com `!` são ignoradas.

### Buscar

```bash
./gosearch search "fts5 bm25" --db ~/.gosearch.db --limit 10
./gosearch search "erro de conexão" --ext .log,.txt
./gosearch search "snapshot" --json
```

Saída no terminal (o trecho destacado aparece em cor):

```
 1. /home/ana/notas/sqlite.md  (relevância 3.41)
    Aprendi que [[FTS5]] com [[bm25]] ordena melhor do que ...
```

Saída com `--json`:

```json
[
  {
    "Path": "/home/ana/notas/sqlite.md",
    "Ext": ".md",
    "Score": -3.41,
    "Snippet": "Aprendi que [[FTS5]] com [[bm25]] ordena melhor do que ..."
  }
]
```

Em `--json`, `Score` é o valor bruto do bm25. Valores menores são mais relevantes, por isso a versão de terminal mostra o oposto como relevância.

Consultas são tratadas como termos livres. Cada palavra vira um termo entre aspas e os termos se combinam com AND. Caracteres como `-`, `:` ou `(` digitados pelo usuário não quebram a busca.

### Observar

```bash
./gosearch watch ~/notas --db ~/.gosearch.db
```

Faz uma indexação inicial e depois registra cada criação, edição, remoção e renomeação. Os eventos são agrupados por 300 ms. Ctrl+C encerra sem erro.

### Estatísticas

```bash
./gosearch stats --db ~/.gosearch.db
```

```
arquivos indexados: 1243
tamanho dos arquivos: 18.4 MB
tamanho do índice em disco: 41.2 MB
última indexação: 2026-12-21 16:20:03
por extensão:
  .csv     12
  .md      1034
  .txt     197
```

### Interface web

```bash
gosearch serve --addr 127.0.0.1:8091
```

Abra <http://127.0.0.1:8091/> para buscar, abrir o conteúdo indexado, indexar pastas e podar. Só aceita endereço de loopback, porque a interface lê arquivos do seu usuário. Use `--db` para escolher outro índice.

### Podar

```bash
./gosearch prune --db ~/.gosearch.db
```

Remove do índice os caminhos que não existem mais no disco, sem percorrer diretórios. Use depois de mover ou apagar pastas inteiras com o `watch` desligado.

## Arquitetura

```
cmd/gosearch/          ponto de entrada, cancelamento com signal.NotifyContext
internal/cli/          comandos index, search, watch, stats, prune
internal/walker/       travessia com exclusões, .gitignore simples e filtro de extensão
internal/pipeline/     indexação concorrente: caminhar → processar → gravar em lotes
internal/store/        SQLite (WAL) com FTS5, esquema e consultas
internal/watcher/      fsnotify recursivo com debounce
```

### Esquema

- `files`: caminho único, extensão, tamanho, `mtime`, hash FNV-1a 64 bits, conteúdo e data da indexação.
- `files_fts`: tabela virtual FTS5 em modo *external content*, lendo de `files`. O tokenizador `unicode61 remove_diacritics 2` torna a busca insensível a acentos.
- Três triggers mantêm o FTS sincronizado. O trigger de UPDATE dispara só quando `content` ou `path` mudam. Assim, uma alteração de `mtime` não reconstrói o índice de texto.

### Decisões de segurança

- A poda só acontece depois de uma travessia completa. Se a execução for cancelada no meio, nada é apagado.
- Erro de leitura de um arquivo mantém o índice anterior dele. Só binário ou arquivo grande demais sai do índice.
- A conexão do SQLite é única (`SetMaxOpenConns(1)`), o que serializa as escritas dentro do processo.

## Limitações conhecidas

- **Conteúdo duplicado:** o texto fica na tabela `files` e também no índice FTS. O banco é maior que um índice puro.
- **Remoção de diretório no `watch`:** os arquivos dentro de uma pasta apagada de uma vez podem continuar no índice até o próximo `index` ou `prune`.
- **`.gitignore` simplificado:** não há suporte a padrões com barra, `**` ou negação.
- **Caminho do banco:** caminhos com `?` ou `#` quebram o DSN do SQLite.
- **Idiomas sem separação por espaço** (chinês, japonês) não são segmentados pelo `unicode61`.

## Testes

```bash
go test ./... -count=1
go test -race ./internal/... -count=1
go vet ./...
```

## Benchmark

```bash
go test ./internal/pipeline -run '^$' -bench . -benchmem -benchtime=3x
```

Os benchmarks usam 5.000 arquivos sintéticos de 1 KB:

- `BenchmarkColdIndex`: indexação completa, com banco vazio. Reporta `arquivos/s`.
- `BenchmarkWarmIndex`: reexecução sem mudanças. Mostra o custo da varredura incremental.
- `BenchmarkSearch`: busca `gopher sqlite` com limite de 20 resultados.

Os resultados dependem da máquina, do disco e do sistema de arquivos. Meça na sua máquina antes de comparar com outros números.
