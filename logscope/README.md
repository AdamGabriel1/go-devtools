# logscope

Leitor de logs para o terminal. Filtra por nível e expressão regular, mostra contexto ao redor das linhas, acompanha arquivos em tempo real, gera resumos por nível e exporta JSON para outras ferramentas.

## Instalação

```sh
git clone https://github.com/AdamGabriel1/go-devtools && cd go-devtools/logscope
go install .
# ou, a partir do código:
make build    # gera ./logscope
```

## Uso

```sh
logscope -nivel ERROR app.log                  # ERROR, FATAL
logscope -nivel WARN -grep 'timeout' app.log   # WARN+ que contenham "timeout"
logscope -grep 'timeout' -C 2 app.log          # 2 linhas de contexto antes e depois
logscope -v -grep healthcheck app.log          # tudo que NÃO casa
logscope -f -nivel INFO app.log                # acompanha como tail -f
logscope -resumo app.log                       # contagem por nível
logscope -json -nivel ERROR app.log | jq .     # JSON Lines
logscope -nivel ERROR api.log worker.log       # vários arquivos, com prefixo do nome
cat app.log | logscope -nivel DEBUG           # entrada padrão
```

## Opções

| Opção | Descrição |
|---|---|
| `-nivel` | Nível mínimo. O nível inclui os mais graves: `-nivel WARN` mostra WARN, ERROR e FATAL |
| `-grep` | Expressão regular (sintaxe RE2) |
| `-v` | Inverte o filtro |
| `-C N` | Mostra N linhas de contexto antes e depois de cada casamento |
| `-f` | Acompanha um arquivo (espera novas linhas no fim) |
| `-resumo` | Só a contagem de linhas por nível |
| `-json` | Saída em JSON Lines: `arquivo`, `linha`, `nivel`, `texto`, `casou` |
| `-sem-cor` | Desliga as cores. Sem terminal, as cores já ficam desligadas |

Linhas sem nível reconhecido só passam quando não há filtro de nível. Os níveis são reconhecidos como palavras inteiras, em qualquer caixa; `WARNING` é tratado como `WARN`.

## Desenvolvimento

```sh
make test
```

## Licença

MIT. Veja [LICENSE](LICENSE).
