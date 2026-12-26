# migrakit

Ferramenta de migrações de banco de dados em Go, para SQLite. Cada migração é um arquivo SQL versionado com seções `-- +up` e `-- +down`. O histórico fica na tabela `schema_migrations`.

Driver: `modernc.org/sqlite`, implementação em Go puro, sem CGO.

## Instalação

```sh
git clone https://github.com/AdamGabriel1/go-devtools && cd go-devtools/migrakit
go install ./cmd/migrakit
# ou, a partir do código:
make build    # gera ./migrakit
```

## Formato de migração

Arquivo `migrations/0001_criar_usuarios.sql`:

```sql
-- +up
CREATE TABLE usuarios (id INTEGER PRIMARY KEY, nome TEXT);

-- +down
DROP TABLE usuarios;
```

Nomes: `NNNN_nome.sql`, com nome em letras minúsculas, números e `_`.

## Comandos

```sh
migrakit new adicionar_email          # cria o próximo arquivo
migrakit status                       # estado de cada migração
migrakit up -dry-run                  # mostra o SQL que seria executado
migrakit up                           # aplica todas as pendentes
migrakit up -n 1                      # aplica só a próxima
migrakit down                         # desfaz a última aplicada
migrakit down -n 3                    # desfaz as três últimas
migrakit check                        # confere histórico x arquivos (útil no CI)
```

Opções globais, ou variáveis `MIGRAKIT_DB` e `MIGRAKIT_DIR`:

| Opção | Padrão | Descrição |
|---|---|---|
| `-db` | `app.db` | Arquivo SQLite |
| `-dir` | `migrations` | Pasta das migrações |

## Estados

| Estado | Significado |
|---|---|
| `pendente` | Ainda não aplicada |
| `aplicada` | Aplicada e idêntica ao arquivo |
| `alterada` | Aplicada, mas o arquivo mudou depois. `up` e `down` recusam |
| `ausente` | Aplicada no banco, mas o arquivo sumiu da pasta. `up` e `down` recusam |

## Garantias

- Cada migração roda em uma transação. Se houver erro, nada é aplicado e nada é registrado.
- Checksum SHA-256 de cada arquivo: migração já aplicada não pode ser editada em silêncio.
- Versões duplicadas são rejeitadas.
- Uma conexão por processo, com `busy_timeout` de 5 segundos.

## Desenvolvimento

```sh
make test
```

## Licença

MIT. Veja [LICENSE](LICENSE).
