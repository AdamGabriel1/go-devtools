# apiscope

Dashboard interativo de terminal (CLI/TUI) para consultar APIs REST: execute
requisições HTTP, inspecione respostas JSON com destaque de sintaxe, mantenha
histórico e coleções de favoritos em SQLite e exporte resultados para CSV ou
JSON — tudo em um binário único, sem CGO.

## Recursos

- Requisições `GET`, `POST`, `PUT`, `PATCH`, `DELETE` com edição de URL,
  headers (ex.: `Authorization: Bearer ${API_TOKEN}`), query params na URL e
  body JSON.
- Execução não bloqueante (`tea.Cmd`) com spinner e cancelamento via
  `context.Context` (`esc` durante o loading).
- Exibição de status code (colorido), tempo em ms, tamanho do payload e todos
  os headers recebidos (aba Headers).
- Pretty-print e destaque de sintaxe JSON; busca/filtro incremental (`ctrl+s`).
- Histórico completo em SQLite (WAL): timestamp, método, URL, status, duração,
  tamanho e corpo salvo.
- Favoritar qualquer requisição do histórico em uma coleção nomeada
  (`ctrl+f`) e reexecutá-la com `enter` ou `ctrl+r`.
- Exportação que achata (*flatten*) arrays JSON para CSV com notação de ponto
  (`user.address.city`). Os registros são achatados em memória; a escrita é
  linha a linha. Chaves que colidem no mesmo nome de coluna geram erro.
- Respostas maiores que 5 MB são truncadas na exibição (com aviso). O corpo
  salvo no histórico é limitado por `max_body_stored_kb` (padrão 1 MB); acima
  disso o export completo não é possível (a CLI avisa).
- Nunca entra em pânico: JSON inválido, timeout e erros de rede aparecem na
  barra de status com mensagens claras.

## Build

Requer Go 1.22+.

```bash
CGO_ENABLED=0 go build -o apiscope ./cmd/apiscope
go test ./...      # testes unitários (httptest + SQLite temporário)
```

## Uso

```bash
apiscope                                   # abre a TUI interativa
apiscope export --id 42 --format csv --out resultado.csv
apiscope export --id 42 --format json --out resultado.json
apiscope collections                       # lista coleções no terminal
apiscope version
```

Arquivos gerenciados em `~/.apiscope/`:

| Arquivo       | Função                                          |
| ------------- | ----------------------------------------------- |
| `apiscope.db` | Banco SQLite (histórico + coleções, modo WAL), 0600 |
| `config.json` | Configuração opcional (veja abaixo)             |

Exemplo de `config.json`:

```json
{
  "timeout_seconds": 30,
  "max_display_mb": 5,
  "max_body_stored_kb": 1024,
  "default_headers": { "Accept": "application/json" },
  "db_path": ""
}
```

Variáveis de ambiente podem ser interpoladas em URL, headers e body com a
sintaxe `${VAR}` (ex.: `Authorization: Bearer ${API_TOKEN}`). O histórico e as
coleções guardam o modelo com `${VAR}`, não o valor, e o valor é lido do
ambiente a cada execução. Reexecutar usa a requisição original (URL, headers e
body enviados), não a resposta. Entradas de versões anteriores não têm
headers/body salvos e são reexecutadas só com a URL.

Arquivos do banco são criados com permissão 0600. Headers `Set-Cookie` da
resposta não são gravados no histórico.

### Interface web

```bash
apiscope serve --addr 127.0.0.1:8092
```

Abra <http://127.0.0.1:8092/>. Usa o mesmo histórico e as mesmas coleções da TUI. Só aceita endereço de loopback, porque envia requisições com as suas variáveis de ambiente.

### Segredos do SecretVault

    export SECRETVAULT_TOKEN=sv_...
    apiscope vault --project loja --env dev --url http://localhost:8084          # TUI
    apiscope vault --project loja --env dev --url http://localhost:8084 serve    # web

Cada segredo vira `${CHAVE}` nas requisições e fica só em memória; o histórico guarda o modelo com `${CHAVE}`.
Chaves com `.` ou `-` não são reconhecidas. Fora desta máquina, a URL do cofre precisa ser https.

### Comparar respostas

`apiscope diff <id> <id>` compara dois itens do histórico campo a campo e sai com 0 (iguais), 1 (diferentes)
ou 2 (erro). Na web, marque dois itens no Histórico. Só JSON; listas são comparadas por posição.

## Atalhos de teclado (TUI)

### Global

| Tecla     | Ação                                             |
| --------- | ------------------------------------------------ |
| `1`–`4`   | Abas Response / Headers / History / Collections  |
| `tab` / `shift+tab` | Próxima / aba anterior                 |
| `ctrl+n`  | Novo formulário de requisição                    |
| `ctrl+e`  | Executa a requisição do formulário               |
| `ctrl+s`  | Busca incremental na resposta (aba Response)     |
| `ctrl+f`  | Favorita a requisição selecionada (aba History)  |
| `enter` / `ctrl+r` | Reexecuta a coleção selecionada (aba Collections); `enter` também reexecuta no History |
| `esc`     | Cancela requisição em curso / fecha busca        |
| `q` / `ctrl+q` | Sai (apenas fora do loading)                |
| `↑` `↓` / `pgup` `pgdn` | Navega tabelas e rola o viewport   |

### Formulário (ctrl+n)

| Tecla     | Ação                                    |
| --------- | --------------------------------------- |
| `ctrl+o`  | Alterna método (GET → POST → PUT → PATCH → DELETE) |
| `tab` / `shift+tab` | Alterna entre URL / Headers / Body |
| `ctrl+e`  | Executa                                 |
| `esc`     | Fecha o formulário                      |

### Busca e favoritos

| Tecla     | Ação                                            |
| --------- | ----------------------------------------------- |
| digitar   | Filtra as linhas da resposta em tempo real      |
| `esc` / `enter` | Fecha a busca (restaura a resposta completa) |
| `enter`   | Confirma o nome da coleção ao favoritar         |
| `esc`     | Descarta o favorito                             |

## Arquitetura

```
apiscope/
├── cmd/apiscope/main.go      # entrada: TUI, subcomandos export/collections
└── internal/
    ├── config/config.go      # configuração (~/.apiscope/config.json) e ${VAR}
    ├── httpc/httpc.go        # cliente HTTP: timeout, cancelamento, latência,
    │                         # leitura limitada a 20 MB com truncamento
    ├── store/store.go        # SQLite puro-Go (modernc.org/sqlite), WAL,
    │                         # tabelas history e collections
    ├── export/export.go      # JSON → CSV (flatten, colisões) e JSON pretty
    └── tui/                  # Bubble Tea (Model/Update/View), estilos,
                              # destaque JSON, keybindings, tabelas, viewport
```

### Esquema SQLite

```sql
CREATE TABLE IF NOT EXISTS history (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    ts           DATETIME NOT NULL,
    method       TEXT    NOT NULL,
    url          TEXT    NOT NULL,
    status       INTEGER NOT NULL DEFAULT 0,
    duration_ms  INTEGER NOT NULL DEFAULT 0,
    size_bytes   INTEGER NOT NULL DEFAULT 0,
    body_preview TEXT    NOT NULL DEFAULT '',
    body         TEXT    NOT NULL DEFAULT '',          -- resposta recebida
    headers_json TEXT    NOT NULL DEFAULT '{}',        -- headers da resposta
    req_headers_json TEXT NOT NULL DEFAULT '{}',       -- headers da requisição (modelo, ${VAR})
    req_body     TEXT    NOT NULL DEFAULT ''           -- corpo da requisição (modelo, ${VAR})
);

CREATE TABLE IF NOT EXISTS collections (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL,
    method       TEXT NOT NULL,
    url          TEXT NOT NULL,
    headers_json TEXT NOT NULL DEFAULT '{}',
    body         TEXT NOT NULL DEFAULT '',
    created_at   DATETIME NOT NULL
);
```

## Testes

```bash
go test ./... -v
```

- `internal/httpc`: GET/POST com `httptest`, headers, métodos e URLs
  inválidos, cancelamento de contexto, timeout e truncamento de respostas
  acima de 20 MB.
- `internal/store`: CRUD de histórico e coleções em banco temporário, ordem
  de listagem, `ErrNotFound` e verificação do modo WAL.
- `internal/export`: flatten de arrays e objetos aninhados, null → célula
  vazia, raízes objeto/escalar, erros de JSON inválido, colisão de colunas e 5.000
  registros.
- `internal/tui`: navegação de abas e modos, ciclo de métodos, foco do
  formulário, validações de execução, filtro incremental, destaque JSON e
  sincronização das tabelas.
