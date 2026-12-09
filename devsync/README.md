# devsync

> Version and sync your dotfiles across machines, with profile-based contexts, encrypted backup of sensitive files, and bidirectional sync with conflict resolution.

`devsync` is a single-binary CLI written in Go that keeps your dotfiles versioned and in sync across multiple machines. It supports:

- **Profile-based contexts** (work / personal / server) so you can have different dotfiles per role.
- **Encrypted backup of sensitive files** via [age](https://age-encryption.org) — secrets never leave your machine in plaintext.
- **Bidirectional sync** with a git remote, including 3-way conflict resolution.
- **Atomic, backup-before-restore** writes so you can always roll back.
- **Cross-platform** binaries (Linux/macOS/Windows on amd64/arm64) with no runtime dependencies beyond `git`.

---

## Installation

### Homebrew (recommended on macOS/Linux)

```bash
brew tap AdamGabriel1/devsync
brew install devsync
```

### `go install`

```bash
go install github.com/AdamGabriel1/devsync@latest
```

The binary lands in `$GOBIN` (or `$GOPATH/bin`). Make sure that's on your `$PATH`.

### Pre-built binaries

Download the latest archive for your platform from the [releases page](https://github.com/AdamGabriel1/devsync/releases) and extract `devsync` somewhere on your `$PATH`.

### Build from source

```bash
git clone https://github.com/AdamGabriel1/devsync.git
cd devsync
make build
# binary is at ./bin/devsync
```

### Requirements

- `git` on your `$PATH` (used for the git remote backend).
- Go 1.22+ only if you're building from source.

---

## Quickstart

```bash
# 1. Initialise the ~/.devsync tree and generate an age identity.
devsync init

# 2. (Optional) Point devsync at your dotfiles remote.
devsync init --remote git@github.com:me/dotfiles.git

# 3. Pick a profile (init seeds an example `personal` profile).
devsync profile use personal

# 4. Edit ~/.devsync/profiles/personal.yaml to list your dotfiles, then:
devsync push                                  # send local files to the remote
devsync pull                                  # fetch remote changes into the store
devsync restore --all --yes                   # materialise store files onto your home dir
```

### Multi-machine flow

On a second machine:

```bash
# Use the same remote so both machines share the canonical store.
devsync init --remote git@github.com:me/dotfiles.git
devsync profile use personal

# Pull what the first machine pushed, then restore onto this machine.
devsync pull
devsync restore --all --yes
```

### Sensitive files

Sensitive files (e.g. SSH configs) are encrypted with age before they leave your machine. The age identity lives at `~/.devsync/keys/age.key` (mode `0600`) and **never** goes to the remote. To share a sensitive file across machines, copy the age identity to the other machine via a separate secure channel (e.g. 1Password, age-encrypted USB stick, etc.).

Profile manifest example with a sensitive file:

```yaml
files:
  - source: bashrc
    target: ~/.bashrc
  - source: ssh_config
    target: ~/.ssh/config
    sensitive: true
hooks:
  post_restore: post_restore.sh
```

---

## Profile manifests

A profile is a YAML file at `~/.devsync/profiles/<name>.yaml` describing which dotfiles belong to it, where they should be installed, whether they are sensitive, and optional hooks.

### Example: `profiles/work.yaml`

```yaml
files:
  - source: bashrc
    target: ~/.bashrc
  - source: vimrc
    target: ~/.vimrc
  - source: ssh_config
    target: ~/.ssh/config
    sensitive: true
  - source: vscode/settings.json
    target: ~/Library/Application Support/Code/User/settings.json
hooks:
  post_restore: scripts/post_restore.sh
hosts:
  include: ["work-laptop", "work-desktop"]
  exclude: ["personal-laptop"]
```

| Field | Description |
| --- | --- |
| `files[].source` | Path inside `~/.devsync/store/` (relative). |
| `files[].target` | Absolute path on disk; `~` is expanded to the user's home. |
| `files[].sensitive` | If `true`, the file is age-encrypted in the store and on the remote. |
| `hooks.post_restore` | Shell script to run after `restore --all`. Resolved relative to `~/.devsync/profiles/` if not absolute. |
| `hosts.include` / `hosts.exclude` | Optional hostname filters. An empty `hosts:` block means "applies everywhere". |

---

## Commands

Every command honours `--help`, `--verbose` (`-v`), `--no-color`, and (where applicable) `--dry-run`.

| Command | Behaviour |
| --- | --- |
| `devsync init [--remote <url>] [--branch <b>]` | Create `~/.devsync/`, generate machine-id + age identity, write `config.yaml`, seed an example `personal` profile. |
| `devsync profile list` | List available profiles, marking the active one with `*`. |
| `devsync profile use [<name>]` | Set the active profile. With no arg, opens an interactive TUI. |
| `devsync profile show <name>` | Print the resolved manifest (with hostname applicability). |
| `devsync status` | Classify each file as `up-to-date` / `modified` / `out-of-sync` / `missing`. |
| `devsync pull [--file <source>]` | Fetch the remote into the store. Does NOT touch local target files. |
| `devsync push [--file <source>] [-m <msg>]` | Import local files into the store (encrypting sensitive ones), commit, push. |
| `devsync sync [--yes]` | Pull + diff + resolve conflicts + push in one step. `--yes` auto-accepts prompts. |
| `devsync diff <file>` | Unified diff between the local file and the store version. |
| `devsync restore [<file>] [--all] [--yes]` | Restore one file (or `--all`). Backs up the local file first; chmod `0600` for sensitive. |
| `devsync hook run <name>` | Run a named hook from the active profile (e.g. `post_restore`). |
| `devsync machine-id` | Print this machine's UUID. |
| `devsync version` | Print the devsync version. |

### Examples

```bash
# Show what would happen if you restored everything.
devsync restore --all --dry-run

# Push only one file with a custom commit message.
devsync push --file ssh_config -m "rotate SSH config"

# Inspect drift before syncing.
devsync status
devsync diff ~/.bashrc

# Resolve a conflict non-interactively (prefer local).
devsync sync --yes
```

---

## Data layout

```
~/.devsync/
├── config.yaml          # remote (git URL), active profile, age recipient, machine-id
├── profiles/            # profile manifests (profiles/<name>.yaml)
│   └── personal.yaml
├── store/               # canonical source of truth for dotfiles
│   ├── bashrc           # plaintext files stored as-is
│   └── ssh_config.age   # sensitive files stored encrypted at rest
├── state.json           # per-file hashes + timestamps + machine-id (drift detection)
├── backups/             # pre-restore snapshots, one subdir per restore run
│   └── 20260101-120000/
│       └── bashrc
├── keys/
│   └── age.key          # private age identity (mode 0600)
└── devsync.log          # rotated log of all mutating operations
```

---

## Security model

- **Sensitive files** (those with `sensitive: true` in the manifest) are encrypted with the age recipient stored in `config.yaml` *before* they ever reach the store or the remote. The store on disk holds the ciphertext (with a `.age` suffix).
- **The age identity** at `~/.devsync/keys/age.key` (mode `0600`, parent dir `0700`) is the only thing that can decrypt those files. It is never uploaded to the remote.
- **Restored sensitive files** are written with permission `0600`.
- **state.json** stores sha256 of plaintext content (after decryption) so drift detection works correctly for sensitive files.
- **Backups** under `backups/<timestamp>/` are written with `0600`.

If your `~/.devsync/keys/age.key` is lost, your sensitive files on the remote become unrecoverable. Back the identity up via a separate secure channel.

---

## Configuration reference

`~/.devsync/config.yaml`:

```yaml
remote:
  type: git            # only "git" is implemented in this version
  url: git@github.com:me/dotfiles.git
  branch: main
active_profile: personal
age:
  identity_file: ~/.devsync/keys/age.key
  recipient: age1...   # public key used to encrypt sensitive files
machine_id: auto-generated-uuid
```

---

## Development

```bash
make build      # compile the binary into ./bin/devsync
make test       # run all tests with -race
make cover      # run tests with coverage and open coverage.html
make lint       # golangci-lint
make release    # goreleaser snapshot (no upload)
make install    # go install into $GOBIN
```

### Architecture

See [`docs/architecture.md`](docs/architecture.md) for the data layout, the pull/push/sync flow, and the conflict-resolution model.

---

## License

MIT. See [LICENSE](LICENSE).
