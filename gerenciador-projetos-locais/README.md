# gerenciador-projetos-locais (`gpl`)

CLI em Go que escaneia uma pasta de projetos e mostra o estado de cada repositório Git: branch, alterações não commitadas, stashes, commits não enviados, commits atrás do remoto, remote ausente, HEAD destacado e pastas sem Git. Usa a biblioteca padrão e o binário `git`.

## Instalação

```sh
git clone https://github.com/AdamGabriel1/go-devtools && cd go-devtools/gerenciador-projetos-locais
go install .
# ou, a partir do código:
make build    # gera ./gpl
```

Requer `git` no PATH.

## Uso

```sh
gpl -dir ~/projetos                      # tabela com todos
gpl -dir ~/projetos -problemas           # só os que precisam de atenção
gpl -dir ~/projetos -fetch -problemas    # atualiza os remotos antes de comparar
gpl -dir ~/projetos -profundidade 2      # procura repositórios também um nível abaixo
gpl -dir ~/projetos -ignorar node_modules,vendor
gpl -dir ~/projetos -json | jq '.[] | select(.alteracoes > 0)'
gpl -dir ~/projetos -check               # código 1 se houver problemas (útil no cron/CI)
```

## Opções

| Opção | Padrão | Descrição |
|---|---|---|
| `-dir` | `.` | Pasta que contém os projetos |
| `-profundidade` | `1` | Níveis de pasta a procurar. Um repositório não é descido |
| `-ignorar` | (vazio) | Nomes de pastas a pular, separados por vírgula. Pastas ocultas já são puladas |
| `-fetch` | `false` | Roda `git fetch` antes. É a única operação que toca a rede, e só atualiza referências |
| `-problemas` | `false` | Mostra só os projetos com problemas |
| `-json` | `false` | Saída em JSON |
| `-check` | `false` | Sai com código 1 se houver algum problema |

Cada comando `git` tem timeout de 30 segundos e nunca pede credenciais no terminal (`GIT_TERMINAL_PROMPT=0`).

## Desenvolvimento

```sh
make test
```

Os testes criam repositórios Git temporários e cobrem alterações, stash, HEAD destacado, commits não enviados, profundidade, ignorar e código de saída.

## Licença

MIT. Veja [LICENSE](LICENSE).
