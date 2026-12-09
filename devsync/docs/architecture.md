# devsync architecture

This document describes the on-disk data layout, the pull/push/sync flow, and the conflict-resolution model used by devsync.

## 1. Data layout

```
~/.devsync/
├── config.yaml          # remote (git URL), active profile, age recipient, machine-id
├── profiles/            # profile manifests (profiles/<name>.yaml)
│   └── personal.yaml
├── store/               # canonical source of truth (the local git working tree)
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

### Roles of each component

| Path | Role |
| --- | --- |
| `config.yaml` | Holds the remote URL/branch, the active profile name, the age identity file path + recipient (public key), and the machine-id. Written atomically (temp + rename). |
| `profiles/<name>.yaml` | Declarative manifest: list of (source, target, sensitive) tuples, optional hooks, optional host filters. |
| `store/` | The **canonical source of truth** for dotfiles. It is itself a git working tree whose `origin` is the configured remote. Sensitive files are stored encrypted with a `.age` suffix; non-sensitive files are stored plaintext. |
| `state.json` | Per-machine record of the last-known hash of each target file, plus the timestamp and machine-id of the last write. Used by `status` to classify files as up-to-date/modified/out-of-sync/missing. |
| `backups/<ts>/` | Snapshot of each target file taken immediately before `restore` overwrites it. Used for rollback. Each restore run creates its own timestamped subdir. |
| `keys/age.key` | The age X25519 identity (private + public key, mode 0600). **Never** uploaded to the remote. Used by `restore` to decrypt sensitive files and by `push` to encrypt them. |
| `devsync.log` | JSON-structured log of every mutating operation (push, pull, restore, sync). Rotated by size (1 MiB max, 3 backups kept). |

## 2. Component diagram

```
   ┌───────────────────────────────┐
   │            cmd/                │   Cobra commands (init, profile, status, pull, push, sync, diff, restore, hook, machine-id, version)
   └────────────────┬───────────────┘
                    │
                    ▼
   ┌───────────────────────────────┐
   │          internal/app/          │   High-level operations: App.Status, App.Pull, App.Push, App.Sync, App.Restore, App.Diff, App.ImportLocal
   └────────────────┬───────────────┘
                    │
       ┌────────────┼────────────┬────────────┬────────────┬────────────┐
       ▼            ▼            ▼            ▼            ▼            ▼
   ┌────────┐  ┌─────────┐  ┌────────┐  ┌────────┐  ┌────────┐  ┌─────────┐
   │ config │  │ profile │  │ store  │  │ crypto │  │ remote │  │  state  │
   └────────┘  └─────────┘  └────────┘  └────────┘  └────────┘  └─────────┘
                                                       ▲
                                                       │
                                              ┌────────────────┐
                                              │  remote.Git    │  shells out to `git`
                                              └────────────────┘

   ┌──────────┐  ┌──────┐  ┌───────────┐
   │   log    │  │  ui   │  │   diff     │   cross-cutting concerns
   └──────────┘  └──────┘  └───────────┘
```

## 3. The pull / push / sync flow

### 3.1 `devsync pull`

1. Ensure `store/` is a git repo with `origin` set to `config.yaml`'s `remote.url`.
2. `git fetch origin refs/heads/<branch>` (writes into `FETCH_HEAD`; we use `FETCH_HEAD` rather than `origin/<branch>` because some repos created via `git init` rather than `git clone` don't have a configured `remote.origin.fetch` refspec, so `origin/<branch>` would be stale).
3. Compare `HEAD` with `FETCH_HEAD`:
   - If equal: no-op.
   - If local is behind: `git merge --ff-only FETCH_HEAD`.
   - If local is ahead (local has commits remote doesn't): no-op (we'll push later).
   - If diverged (both have unique commits): return `ErrConflict` so `sync` can drive 3-way resolution.

### 3.2 `devsync push`

1. For each file in the active profile's manifest, import the local target file into `store/`:
   - **Plaintext files**: write bytes verbatim.
   - **Sensitive files**: encrypt with the age recipient before writing (store path gets a `.age` suffix).
2. `git add -A` in the store dir.
3. If there's nothing staged AND local HEAD equals origin's last known commit, return `ErrNothingToCommit`.
4. Otherwise `git commit -m <msg>` and `git push -u origin <branch>`.
5. Update `state.json` with the new local hash for each pushed file.

### 3.3 `devsync sync`

`sync` is pull + diff + conflict resolution + push in one step. Concretely:

1. `ImportLocal` (write local target files into the store, encrypting sensitive ones).
2. `commitIfDirty` (`git add -A; git commit -m "devsync: stage local changes for sync"`) so the working tree is clean and `git merge --ff-only` won't refuse.
3. `Pull` (see 3.1). Three outcomes:
   - **No change, no conflict**: fall through to step 4.
   - **Fast-forwarded**: local now matches remote; fall through to step 4.
   - **Conflict** (`ErrConflict`): call `resolveConflict` (see §4).
4. `Push` (see 3.2) to send any remaining local commits.

## 4. Conflict resolution model

A conflict is defined as: both the local and the remote have commits that the other side doesn't, and they share a common ancestor that is neither HEAD nor `origin/<branch>`.

```
            ┌─────────────┐
            │ common base │  (merge-base of HEAD and FETCH_HEAD)
            └──────┬──────┘
                   │
       ┌───────────┴───────────┐
       ▼                       ▼
   ┌─────────┐             ┌─────────────┐
   │  local  │             │   remote    │
   │ commit X│             │  commit Y   │
   └─────────┘             └─────────────┘
```

For each file in the active profile's manifest, `sync` asks the user (or, with `--yes`, auto-picks `local`):

```
conflict on ssh_config
  local:  /home/u/.ssh/config
  store:  ssh_config (your last pushed)
  remote: origin/main:ssh_config
keep [local|remote|abort]:
```

### Choices

- **`local`**: Reset the store to `origin/<branch>` (dropping our conflicting local commit), re-import the local target file into the store, commit, and **force-push** (`--force-with-lease` so we don't accidentally clobber a third party's push).
- **`remote`**: `git reset --hard origin/<branch>` so the store matches the remote. Then refresh the local target file from the store (best-effort; failure is non-fatal).
- **`abort` (or anything else)**: Return an error so the user can resolve manually in the store directory and rerun `devsync sync`.

### Why force-push on `local`?

When both sides have diverged, the local commit cannot be merged with the remote commit without a 3-way merge — and the user has just told us they want their local version to win. Force-pushing is the only way to make the remote match the user's choice. `--force-with-lease` (instead of plain `--force`) refuses to push if someone else pushed since our last fetch, which prevents accidental clobbering.

### Why we don't do automatic 3-way merges

A dotfile-level 3-way merge would need to be file-format-aware (you can't merge `.bashrc` and `.vimrc` the same way). For now, devsync punts to the user and offers `local` / `remote` / `manual`. A future version could shell out to `git merge-file` for plaintext entries and fall back to the prompt for sensitive ones.

## 5. Drift detection (`status`)

For each file in the active profile, `devsync status` computes three hashes:

| Hash | Source | Used to detect |
| --- | --- | --- |
| `local` | sha256 of the file at the target path on the local machine. | `missing` (if empty) and `modified` (if differs from `last`). |
| `last` | sha256 stored in `state.json` (the hash of the file the last time `restore`/`push` touched it). | `modified` (if `local != last`) and `out-of-sync` (if `last != store`). |
| `store` | sha256 of the file in `~/.devsync/store/`. For sensitive files, the ciphertext is decrypted first and the **plaintext** hash is computed, so the comparison is meaningful. | `out-of-sync` (if `last != store`). |

State transitions:

```
                                  ┌─────────────┐
                                  │   missing   │  local file absent
                                  └─────────────┘
                                          ▲
                                          │ (file deleted locally)
                                          │
   ┌─────────────────┐                ┌────────┐
   │   up-to-date    │ ─── edit ───► │modified│  local != last
   │ local==last==   │                └────────┘
   │   store         │                       │
   └─────────────────┘                       │
          ▲ ▲                                │
          │ │ (push or                       │
          │ │  restore)                      │
          │ │                                ▼
          │ │                          ┌─────────────┐
          │ │                          │ out-of-sync │  last != store
          │ │                          └─────────────┘
          │ │                                  │
          │ └────── pull / restore ────────────┘
          │
          └─────── edit + push ───────────── (local edited again, then pushed → up-to-date)
```

## 6. Encryption details

devsync uses the [age](https://age-encryption.org) library (`filippo.io/age`) with X25519 identities.

- **Identity file** format (compatible with `age-keygen`):
  ```
  # created: devsync
  # public key: age1...
  AGE-SECRET-KEY-1...
  ```
- **Encryption**: ASCII-armored (`age --armor`) so ciphertexts survive git's line-ending normalisation and remain diffable (the header lines are stable, only the body changes when content changes).
- **Recipient**: the public key stored in `config.yaml`. Used by `push` to encrypt sensitive files before they reach the store.
- **Identity**: the private key at `~/.devsync/keys/age.key`. Used by `restore` and `diff` to decrypt sensitive files on demand.

### Why encrypt at rest in the store?

Keeping the ciphertext in `store/` (rather than plaintext) means the store directory on disk is byte-for-byte identical to what's on the remote. That makes `pull` trivial (`git pull`) and means a leaked store directory doesn't immediately expose sensitive secrets.

## 7. Hook execution

`hooks.post_restore` (currently the only supported hook) runs after `restore --all`. The hook is invoked via `sh -c <path>` so it can be a script with a shebang or a one-liner. Two environment variables are injected so the hook can branch on context:

- `DEVSYNC_ACTIVE_PROFILE` — the name of the active profile.
- `DEVSYNC_MACHINE_ID` — the UUID of this machine.

Hooks are resolved relative to `~/.devsync/profiles/` if the path isn't absolute, so users can ship hook scripts alongside their manifests.

## 8. Backups and rollback

Every `restore` call snapshots the local target file to `~/.devsync/backups/<UTC-timestamp>/<source>` (mode `0600`) **before** overwriting it. Missing files are not an error (no backup entry is created).

To roll back a restore:

```bash
# Find the most recent backup of bashrc.
ls -t ~/.devsync/backups/*/bashrc | head -1
# Copy it back to the target path.
cp ~/.devsync/backups/20260101-120000/bashrc ~/.bashrc
```

A future version may add a `devsync rollback <timestamp>` command to formalise this.

## 9. Logging

All mutating operations (`push`, `pull`, `restore`, `sync`, `init`, `profile use`) log a JSON-structured entry to `~/.devsync/devsync.log`. Each entry has:

```json
{"ts":"2026-01-01T12:00:00.000Z","level":"INFO","msg":"pushed to git","caller":"app/app.go:264"}
```

The log rotates when it exceeds 1 MiB, keeping 3 backups (`devsync.log.1`, `devsync.log.2`, `devsync.log.3`). Older entries are discarded.

## 10. Future work

- **S3 backend**: the `Remote` interface is already abstract; an `S3` implementation would slot in alongside `Git`.
- **`devsync rollback <ts>`**: formalise the backup-restore flow.
- **Automatic 3-way merge** for plaintext files via `git merge-file`.
- **Per-profile age recipients**: today the whole tree shares one recipient; that's fine for single-user setups but limiting for teams.
- **Sync watch / daemon**: out of scope for this version, but the building blocks (pull/push/sync) are composable enough that a file-watcher daemon could be layered on top.
