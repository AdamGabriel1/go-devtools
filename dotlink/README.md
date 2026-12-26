# dotlink

Gerenciador de dotfiles por links simbólicos. Você guarda as configurações em um repositório e o `dotlink` cria os links no `$HOME` a partir de um manifesto.

Segurança por padrão: nada é alterado sem `apply`, arquivos reais nunca são sobrescritos sem `--backup`, e `unlink` remove apenas os links que apontam para o seu repositório.

## Instalação

```sh
git clone https://github.com/AdamGabriel1/go-devtools && cd go-devtools/dotlink
go install ./cmd/dotlink
# ou, a partir do código:
make build    # gera ./dotlink
```

## Fluxo de uso

```sh
cd ~/dotfiles
dotlink init                 # cria manifesto.txt com os arquivos do repositório
$EDITOR manifesto.txt        # ajuste os destinos
dotlink status               # mostra o plano, sem alterar nada
dotlink apply --backup       # cria os links; arquivos existentes vão para ~/.dotlink-backup/
dotlink unlink               # desfaz: remove só os links do repositório
```

## Manifesto

```
# origem        destino
nvim            ~/.config/nvim
bashrc          ~/.bashrc
```

- `origem` é relativa ao repositório e não pode sair dele (`..` e caminhos absolutos são recusados).
- `destino` é absoluto ou começa com `~/`.
- `#` inicia comentário.

## Estados do plano

| Estado | Significado | Ação com `apply` |
|---|---|---|
| `criar` | O destino não existe | Cria o link |
| `ok` | O link já aponta para o lugar certo | Nada |
| `substituir` | Existe um link apontando para outro lugar | Troca o link |
| `conflito` | Existe arquivo ou pasta real no destino | Só com `--backup`: move para `~/.dotlink-backup/<data>/` |
| `origem-ausente` | O arquivo não existe no repositório | Ignorado |

## Opções

| Opção | Comando | Descrição |
|---|---|---|
| `-repo` | todos | Pasta do repositório (padrão: `$DOTLINK_REPO` ou diretório atual) |
| `-manifesto` | todos | Arquivo de regras (padrão: `<repo>/manifesto.txt`) |
| `--backup` | `apply` | Move arquivos em conflito para o backup antes de linkar |

## Desenvolvimento

```sh
make test
```

## Licença

MIT. Veja [LICENSE](LICENSE).
