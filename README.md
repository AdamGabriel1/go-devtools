# go-devtools

Ferramentas de linha de comando em Go para o dia a dia de desenvolvimento. Cada pasta é um projeto independente, com o histórico de commits preservado.

## Projetos

| Pasta | O que faz | Como rodar (dentro da pasta) |
|---|---|---|
| [`apiscope`](./apiscope) | Cliente de APIs REST no terminal, com histórico, coleções e exportação em CSV ou JSON | `go run ./cmd/apiscope` |
| [`devsync`](./devsync) | Versiona e sincroniza dotfiles entre máquinas, com perfis e backup criptografado | `go build .`<br>`./devsync --help` |
| [`dotlink`](./dotlink) | Gerencia dotfiles por links simbólicos, mostrando o plano antes de aplicar | `make build`<br>`./dotlink status` |
| [`envguard`](./envguard) | Arquivos `.env` criptografados por ambiente, com age | `go build ./cmd/envguard` |
| [`gerenciador-projetos-locais`](./gerenciador-projetos-locais) | Mostra o estado de todos os repositórios Git de uma pasta | `make build`<br>`./gpl -dir ~/projetos` |
| [`gosearch-fts`](./gosearch-fts) | Indexa e busca texto local (SQLite FTS5), com ranking e modo watch | `go build -o gosearch ./cmd/gosearch`<br>`./gosearch index ~/notas` |
| [`logscope`](./logscope) | Leitor de logs com filtro por nível e regex e modo `tail -f` | `make build`<br>`./logscope app.log` |
| [`migrakit`](./migrakit) | Migrações de banco SQLite com checksum e transações | `make build` |

O README de cada pasta traz os detalhes de instalação, uso e testes. Com Go instalado, também dá para instalar um projeto direto: `go install github.com/AdamGabriel1/go-devtools/<pasta>@latest` (em alguns, o programa fica em `<pasta>/cmd/<nome>`).

## Baixar só um projeto

```bash
git clone --filter=blob:none --sparse https://github.com/AdamGabriel1/go-devtools
cd go-devtools
git sparse-checkout set apiscope
```

Troque `apiscope` pela pasta que você quer.

## Licença

MIT. Veja [LICENSE](LICENSE).
