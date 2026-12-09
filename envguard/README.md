# envguard

**Encrypted .env manager with profiles — age-based, multi-recipient, offline.**

`envguard` encrypts `.env` files per environment (`dev`, `staging`, `prod`) using
[age](https://filippo.io/age) public-key encryption, runs commands with secrets
injected into the **child process environment only** (never touching disk), and
keeps a local audit log of sensitive operations. It is designed for teams that
need to share encrypted `.env` files via git without exposing secrets in the
repository, backups, or CI logs.

- **age-based encryption** (no GPG/PGP) — modern, auditable, single-purpose.
- **Multi-recipient** — every team member's public key encrypts each env file.
- **Profile-aware** — `dev`, `staging`, `prod` (and any custom name) get
  independent recipient lists; `prod` can require explicit `--force`.
- **`exec` injects in memory** — secrets are never written to disk, temp
  files, swap, or the parent process environment.
- **Audit log** — JSONL append-only record of `decrypt`/`exec`/`rotate`
  events. **Never** logs secret values; only env names, key names (when
  allowed), counts, and exit codes.
- **Offline by design** — zero network calls at runtime. No telemetry, no
  key-fetch, no auto-update.
- **Cross-platform** — Linux, macOS, Windows (amd64/arm64).
- **Idempotent init** — running `envguard init` twice does not regenerate
  keys, duplicate `.gitignore` entries, or wipe existing config.

---

## Installation

### `go install`

```bash
go install github.com/AdamGabriel1/envguard/cmd/envguard@latest
```

### Homebrew (after tapping the project tap)

```bash
brew tap AdamGabriel1/envguard
brew install envguard
```

### From source (any platform)

```bash
git clone https://github.com/AdamGabriel1/envguard
cd envguard
make build      # outputs ./bin/envguard
# or: make install  # installs into $GOPATH/bin
```

### Pre-built binaries

See the [Releases](../../releases) page for Linux/macOS/Windows binaries.
Verify checksums via the `checksums.txt` artifact attached to each release.

---

## Quickstart (5 lines)

```bash
envguard init --name alice                    # generates .envguard/, key pair, .gitignore
echo 'DATABASE_URL=postgres://...' > .env
envguard encrypt .env --env=dev               # writes .envguard/envs/dev.env.enc
envguard exec --env=dev -- npm start          # injects secrets into npm's env (in-memory)
git add .envguard/config.yaml .envguard/envs/dev.env.enc .gitignore
git commit -m "chore: bootstrap envguard for dev"
```

**What just happened:**

- A new age keypair was generated at `.envguard/keys/envguard.key` (mode
  0600, NEVER committed) and `.envguard/keys/alice.pub`.
- `.gitignore` was updated to keep `.env`, `.env.*`, and `*.key` OUT of git
  but ALLOW `.envguard/envs/*.enc` to be tracked.
- `config.yaml` was created mapping env `dev` to its recipients (initially
  just `alice`).
- `.env` was encrypted for all `dev` recipients and written as armored age
  text (readable in `git diff`).
- `exec` decrypted the env in memory, set the vars in the child process
  environment only, ran `npm start`, and wiped the secret bytes afterwards.

---

## Multi-dev workflow

### Adding a teammate

```bash
# Bob generates his own keypair on his machine:
envguard init --name bob

# Bob sends his .envguard/keys/bob.pub to Alice (over any channel; it's
# a public key — email, Slack, git PR all fine).

# Alice registers Bob's pubkey as a recipient for an env:
envguard key add bob.pub --env=dev

# Alice re-encrypts the .env so Bob can decrypt it:
envguard encrypt .env --env=dev
git commit -am "feat: add bob to dev recipients"

# Bob pulls, runs:
envguard exec --env=dev -- npm start
```

### Rotating a teammate out

When Bob leaves the team:

```bash
# Generate a new local keypair and re-encrypt all envs (excluding the old
# recipient):
envguard rotate --yes

# The old key (envguard.key.old.<timestamp>) can decrypt OLDER .enc files
# but NOT the freshly rotated ones.
git add .envguard/
git commit -m "chore: rotate keys (Bob left)"

# Coordinate with remaining teammates to ensure they each re-encrypt any
# local .env files with the new key (using the post-rotate instructions
# envguard prints).
```

See `docs/threat-model.md` for details on what rotation does and does not
protect against.

---

## Command reference

| Command | Description |
|---|---|
| `envguard init [--name <name>]` | Create `.envguard/`, generate keypair, update `.gitignore` (idempotent). |
| `envguard key add <file.pub> [--env <env>]` | Register a teammate's public key as a recipient. Without `--env`, adds to ALL envs. |
| `envguard key list [--env <env>]` | List recipients per env with fingerprint + comment. |
| `envguard encrypt <file.env> --env=<env> [--stdout]` | Encrypt for all env recipients. Writes `.envguard/envs/<env>.env.enc` (armored). |
| `envguard decrypt <file.env.enc> [--env=<env>] [--out <path>] [--stdout]` | Decrypt to file (0600) or stdout. Prod/require_confirm envs need `--force` in CI. |
| `envguard exec --env=<env> -- <cmd> [args...]` | Decrypt in memory, inject into child env, propagate signals, propagate exit code. |
| `envguard diff <a> <b> [--show-values]` | Compare two `.env` or `.enc` files. Default shows only KEY NAMES. `--show-values` requires confirmation + TTY. |
| `envguard rotate [--env=<env>] [--new-identity=<path>]` | Generate new keypair, re-encrypt envs, atomically swap keys. |
| `envguard audit [--since <date>] [--json]` | Read audit log. Use `--json` for JSONL output. |
| `envguard list` | List configured envs, recipients per env, and whether the local key is accepted. |
| `envguard version` | Print version (set via ldflags in release builds). |

### Transversal flags

| Flag | Description |
|---|---|
| `--env <env>` | Target environment (default: `default_env` from config). |
| `--stdout` | Emit ciphertext/plaintext to stdout. No file written, no confirmation asked. |
| `--out <path>` | Output path for `decrypt` (default: `./.env`). |
| `--yes` / `-y` | Skip confirmations. **NOT** sufficient for `prod`/`require_confirm` envs without `--force`. |
| `--force` | Override `require_confirm` for an env. Required for prod in non-TTY context (paired with `--yes`). |
| `--dry-run` | Report what would happen without side effects. |
| `--verbose` / `-v` | Verbose output: key NAMES processed (never values). |
| `--no-color` | Disable ANSI colors (also respected when `NO_COLOR` env var is set). |
| `--strict` | (`exec` only) Fail if `.enc` vars would override existing shell vars. |

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Generic error. |
| 2 | Validation / config error (missing config, invalid recipient, unknown env). |
| 3 | Crypto failure (key missing, ciphertext corrupt, recipient not recognized). |
| 4 | Confirmation denied, or non-interactive context for an env that needs `--force`. |
| 5 | `exec` child failure. Propagates the child's exit code when known; uses 5 for signal-induced death. |

---

## Examples

### `exec` with `npm start`

```bash
envguard exec --env=dev -- npm start
```

Decrypted vars are visible to `npm` (and its children) only. After `npm`
exits, the secret bytes are best-effort zeroed. SIGINT/SIGTERM/SIGWINCH
are forwarded so Ctrl+C and terminal resize work as expected.

### `exec` with `docker compose`

```bash
envguard exec --env=prod --force --yes -- docker compose up
```

Note the `--force --yes`: required for `prod` (or any env with
`require_confirm: true`) in non-interactive contexts (CI, detached shells).

### Decrypt to stdout and pipe

```bash
envguard decrypt .envguard/envs/dev.env.enc --stdout | grep -v '^#'
```

`--stdout` skips the overwrite confirmation (no file is written). The
plaintext flows through stdout; nothing is persisted.

### Diff two env files (no values leak)

```bash
envguard diff .envguard/envs/dev.env.enc .envguard/envs/staging.env.enc
```

Output:

```
KEY                   LOCAL   REMOTE  NOTE
DATABASE_URL          y       -       only in LOCAL
API_KEY               y       y       value differs
STRIPE_SECRET         -       y       only in REMOTE
```

To see masked values (last 4 chars only):

```bash
envguard diff a.env b.env --show-values
# → prompts: "diff will display masked secret values (last 4 chars). Continue? [y/N]"
```

`--show-values` is **refused** in non-TTY contexts to prevent accidental
exposure in CI logs.

---

## Configuration reference

`.envguard/config.yaml`:

```yaml
version: 1
default_env: dev
envs:
  dev:
    file: envs/dev.env.enc
    recipients:
      - "age1alice..."
      - "age1bob..."
  staging:
    file: envs/staging.env.enc
    recipients:
      - "age1alice..."
      - "age1bob..."
  prod:
    file: envs/prod.env.enc
    recipients:
      - "age1alicelead..."
    require_confirm: true      # decrypt/exec require --force in CI
audit:
  enabled: true
  redact: true                 # never log values, only names + counts
revoked_recipients: []         # populated by `envguard rotate`
```

The `config.yaml` itself is **not** sensitive (it lists only public keys).
Commit it alongside the `.env.<env>.enc` files.

---

## `.envguard/` layout

```
.envguard/
├── keys/
│   ├── alice.pub           # public keys (recipients per env)
│   ├── bob.pub
│   ├── envguard.key        # private key (0600, NEVER committed)
│   └── envguard.key.old.<ts>  # rotated-out private keys (kept until team migrates)
├── envs/
│   ├── dev.env.enc         # armored age ciphertext (legible in git diff)
│   ├── staging.env.enc
│   └── prod.env.enc
├── config.yaml             # env → recipients mapping
└── audit.log               # append-only JSONL (0600)
```

`.gitignore` (managed by `init`, idempotent):

```
.env
.env.*
!.env.*.enc
!.envguard/envs/*.enc
.envguard/keys/*.key
```

---

## Security: what envguard IS and IS NOT

### What it protects against

- **Public repo leakage** — `.env.<env>.enc` files are ciphertext; committing
  them to a public GitHub repo does not expose secrets.
- **Backup leakage** — cloud-provider backups of your repo contain only
  encrypted blobs.
- **CI log scraping** — secrets are only ever in the child process env;
  envguard itself never prints values (except with `--show-values` + TTY).
- **Accidental write to disk** — `exec` never writes temp files; `decrypt`
  uses temp+rename for atomic 0600 writes.
- **Local key disclosure via git** — `.envguard/keys/*.key` is in
  `.gitignore` by default.

### What it does NOT protect against

- **Compromised host** — if an attacker has your user account, they can read
  `.envguard/keys/envguard.key`, decrypt everything, intercept `exec` child
  memory, etc. envguard assumes a trusted host (like ssh-agent does).
- **Malicious team member with key access** — anyone whose pubkey is a
  recipient can decrypt the file. They can leak values deliberately.
  envguard cannot prevent insider threat.
- **Process memory inspection** — while the decrypted bytes are
  best-effort zeroed, Go's GC may have copied them; ptrace or core dumps
  during `exec` can still extract values.
- **Cold-boot attacks** — RAM contents can be recovered after power loss on
  some hardware. Use full-disk encryption (LUKS, FileVault, BitLocker).

### What envguard is NOT a replacement for

- **Vault, AWS Secrets Manager, 1Password, Doppler, etc.** — envguard has no
  network backend, no ACLs beyond recipient lists, no automatic rotation,
  no audit log shipping to SIEM, no per-secret versioning. For
  production-scale secret management with policy enforcement, use a real
  secrets manager.
- **A password manager** — envguard encrypts `.env` files for a team; it is
  not designed to store individual credentials.

### Recovering access if you lose your private key

**There is no recovery.** If you lose `envguard.key`:

1. The old `.env.<env>.enc` files (encrypted for your old pubkey) are
   **unrecoverable** unless another teammate still has their key (and is
   still a recipient).
2. To re-establish access: ask a current recipient to remove your old
   pubkey from `config.yaml`, ask them to add your new pubkey (after you
   run `envguard init` again), and ask them to re-encrypt.
3. After they push, you can `git pull` and decrypt the new `.enc` files.

This is by design: age keys have no escrow. If you want escrow, age
supports [shamir secret sharing via plugins](https://github.com/ageapp/age-plugin-sss)
— envguard does not implement this directly but the file format is
compatible with the upstream `age` tool.

---

## Development

```bash
make build         # ./bin/envguard
make test          # go test -race ./...
make test-cover    # coverage.out + per-package report
make lint          # golangci-lint run ./...
make cross-build   # dist/envguard-{linux,darwin,windows}-{amd64,arm64}
make release       # goreleaser release --clean  (requires git tag + GITHUB_TOKEN)
```

### Coverage floor

Tests enforce ≥ 80% coverage on the crypto and exec code paths:

- `internal/crypto`: ~85%
- `internal/execenv`: ~98%
- `internal/dotenv`: ~88%
- `internal/config`: ~84%
- `internal/audit`: ~85%
- `internal/confirm`: ~86%
- `internal/gitignore`: ~82%

CI (`.github/workflows/ci.yml`) fails the build if any of these drop below
80%. `cmd/` is exercised via integration tests (subprocess) and unit tests;
its coverage is lower because the binary is run end-to-end.

### Updating golden files

Golden files (`testdata/*.golden`) are checked in. To regenerate after a
parser change:

```bash
UPDATE_GOLDEN=1 go test ./internal/dotenv/...
```

---

## License

MIT. See `LICENSE`.

## Acknowledgments

- [`filippo.io/age`](https://filippo.io/age) — the encryption library
  that makes this project possible.
- [`spf13/cobra`](https://github.com/spf13/cobra) — CLI framework.
