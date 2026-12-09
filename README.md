# go-devtools

Ferramentas de linha de comando escritas em Go, para o dia a dia de desenvolvimento. Cada pasta é um projeto independente, com seu próprio `go.mod`, e o histórico de cada um foi preservado neste repositório.

## Projetos

| Pasta | O que faz |
|---|---|
| [`devsync`](./devsync) | Versiona e sincroniza dotfiles entre máquinas, com perfis, backup criptografado e resolução de conflitos |
| [`dotlink`](./dotlink) | Gerenciador de dotfiles por links simbólicos, com plano de execução e proteção de arquivos reais |
| [`envguard`](./envguard) | Gerencia arquivos `.env` criptografados por ambiente (`dev`, `staging`, `prod`), com [age](https://age-encryption.org) |
| [`gerenciador-projetos-locais`](./gerenciador-projetos-locais) | Mostra o estado de todos os repositórios Git de uma pasta: alterações, commits não enviados e remotos ausentes |
| [`logscope`](./logscope) | Leitor de logs para o terminal, com filtro por nível e regex, modo `tail -f` e exportação em JSON |
| [`migrakit`](./migrakit) | Migrações de banco SQLite com arquivos `-- +up` / `-- +down`, checksum e transações |

## Como usar

Entre na pasta do projeto e siga o README dele, que descreve a instalação e o uso.

## Testes

```bash
cd <projeto>
go test ./...
```

## Licença

Nem todos os projetos declaram licença. Veja o arquivo `LICENSE` de cada pasta, quando existir.
