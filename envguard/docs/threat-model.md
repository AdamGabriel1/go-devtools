# envguard threat model

This document describes what envguard protects against, what it does not
protect against, and the operational practices required for the threat model
to hold.

## Trust boundaries

```
+-------------------+        git push        +-------------------+
|  Developer host   |  ------------------>  |   Git host (e.g.  |
|                   |                        |   github.com)     |
|  .envguard/keys/  |                        |                   |
|   envguard.key    |                        |  .envguard/envs/  |
|   (0600, NEVER    |                        |   *.enc (public)  |
|    committed)     |                        |                   |
+-------------------+                        |  .envguard/        |
              |                               |   config.yaml     |
              | exec (in-memory)              |   (public)        |
              v                               +-------------------+
+-------------------+                                  |
|  Child process    | <---- pulls .enc + config.yaml -+
|  (npm, docker,    |
|   etc.)           |
+-------------------+
```

**Trust boundary 1: Developer host → Git host.** Secrets cross this boundary
AS CIPHERTEXT. The threat model assumes the git host is untrusted (public
repo, hostile backup provider, MITM on the wire). The `.env.<env>.enc`
files are armored age ciphertext: visible bytes are base64 of the encrypted
payload, not plaintext.

**Trust boundary 2: envguard process → child process.** Secrets cross this
boundary IN MEMORY via `exec.Cmd.Env`. The threat model assumes the child
is the only intended consumer. The parent process (envguard) does not leak
secrets to stdout, stderr, audit log, or temp files.

**Trust boundary 3: envguard → audit log.** Only KEY NAMES (when allowed by
`--verbose`), counts, and exit codes cross this boundary. The audit log
schema (`audit.Event`) is structurally incapable of holding secret values
— there is no `value` field.

## Threats addressed

### T1: Secret leakage via public git repo

**Mitigation:** `.env.*` is in `.gitignore` (added by `init`,
idempotent). Only `.env.<env>.enc` is tracked, and only as age ciphertext.
Even if an attacker clones the repo, they cannot decrypt without an
identity that is one of the listed recipients.

**Verification:** Integration tests assert that:
- `.gitignore` is updated and idempotent.
- Ciphertext content does not contain plaintext values.

### T2: Secret leakage via CI logs

**Mitigation:** envguard never logs values. `exec` audit events record
only `env`, `cmd`, `exit`, `key_count`, and (only when `--verbose`) key
names. The `diff` command hides values by default and refuses
`--show-values` in non-TTY contexts (CI).

**Verification:** `TestExec_AuditLogNoValues` asserts the audit log
does not contain known secret values.

### T3: Secret write to disk via `exec`

**Mitigation:** `exec` decrypts to a `[]byte` in memory, parses via
`dotenv.Parse`, builds the child env slice, and sets `cmd.Env` directly.
No temp file is created. After `cmd.Wait()`, `crypto.Wipe(plain)` is
called (best-effort zero).

**Verification:** `TestExec_InjectsEnvVarsAndExitCode` runs a subprocess
that prints its env, asserting injected values appear. There is no `.env`
file written.

### T4: Production env access without confirmation

**Mitigation:** envs with `require_confirm: true` (typically `prod`)
enforce:
- Interactive TTY: prompt `y/N`.
- Non-interactive (CI): require BOTH `--force` AND `--yes`.
- `--yes` alone is rejected for prod (per spec: "proibido para prod sem
  --force").

**Verification:** `TestDecrypt_ProdNonInteractiveWithoutForce_FailsCode4`
and `TestExec_ProdNonInteractiveFailsCode4` assert exit code 4 in CI
without `--force`.

### T5: Stale team-member access

**Mitigation:** `envguard rotate` generates a new keypair, re-encrypts all
envs to include the new pubkey and exclude the old one, and atomically
swaps the private key. The old key is moved to `envguard.key.old.<ts>` and
the old pubkey is added to `revoked_recipients` in `config.yaml`. The old
key can no longer decrypt the freshly rotated `.enc` files.

**Verification:** `TestRotate_KeyOldNoLongerDecrypts` asserts the old
identity returns `ErrNoIdentityMatch` on the new ciphertext.

### T6: Partial `.env` write on crash

**Mitigation:** `decrypt` writes via `.env.tmp-<rand>` + `os.Rename` (via
`atomicWriteFile`). Same for `encrypt` and `config.yaml` saves. A
crash mid-write leaves either the old file or the new file, never a
partial.

**Verification:** `atomicWriteFile` is unit-tested with size and perm
assertions.

## Threats NOT addressed

### N1: Compromised host

If an attacker has root or your user account, they can:
- Read `envguard.key` and decrypt everything.
- Use `ptrace` to inspect the `exec` child's memory.
- Replace `envguard` binary with a malicious one.

envguard cannot defend against this. Mitigation is host hardening (use
full-disk encryption, don't run as root, use ssh-agent-style key
isolation).

### N2: Malicious insider with recipient access

Any user whose pubkey is a recipient can decrypt the file. If they
deliberately leak values, envguard has no way to detect or prevent this.
The audit log records `decrypt`/`exec` events with the user, but
post-hoc detection is not prevention.

**Operational mitigation:** Keep recipient lists tight. Rotate keys when
team members leave. Use `prod` env with restricted recipients (e.g., only
leads) for the most sensitive secrets.

### N3: Memory disclosure via core dump, ptrace, or swap

Go's GC may copy the decrypted `[]byte`. `crypto.Wipe` zeros the slice
we hold, but other copies in the runtime may persist. On Linux,
`/proc/<pid>/mem` is readable by the same user; core dumps may capture
the bytes if `ulimit -c` is nonzero and a crash occurs during `exec`.

**Operational mitigation:**
- Disable core dumps for envguard-running shells (`ulimit -c 0`).
- Use full-disk encryption (mitigates swap-file disclosure on hosts that
  swap).
- For high-security workflows, run envguard inside a container/VM that
  has no swap and is rebooted after use.

### N4: Side-channel attacks (timing, power, EM)

envguard inherits age's protections (which use constant-time Curve25519
and X25519), but does not add additional side-channel hardening.

### N5: Cold-boot attacks

RAM contents can sometimes be recovered after power-off. envguard's
in-memory secrets are short-lived (seconds during `exec`), but cold-boot
is still a theoretical risk. Full-disk encryption + memory encryption
(TXT, SEV) help; envguard does not implement these.

## Rotation: what it does and does not do

### What rotate DOES

- Generates a new age identity (Curve25519 keypair).
- Re-encrypts each `.env.<env>.enc` for the new recipient list (old pubkey
  removed, new pubkey added).
- Atomically swaps the private key (rename) — old key is moved to
  `envguard.key.old.<ts>`, NOT deleted (in case rollback is needed).
- Marks the old pubkey as `revoked_recipients` in `config.yaml`.
- Logs the rotation to `audit.log`.

### What rotate DOES NOT do

- **Delete the old `.enc` files** — they're overwritten in place with the
  new ciphertext. The OLD ciphertext bytes are gone (replaced by rename),
  but if you have a git history of `.env.<env>.enc`, the old ciphertext
  remains recoverable from older commits. **The old key can still decrypt
  those.** For full hygiene, you'd need to rebase / purge git history
  (out of scope for envguard).
- **Force teammates to update** — team members must each `git pull` to
  get the new `.enc` files. Until they do, they can still decrypt OLD
  `.enc` files with their old key (if they have it cached locally).
- **Rotate non-local keys** — envguard rotates YOUR key and re-encrypts
  the files. It does not push new keys to teammates; they must share
  their pubkey via `key add` for you to include them in the next
  rotation.

## Operational recommendations

1. **Keep recipient lists tight.** For `prod`, restrict to leads/ops only.
   `dev` and `staging` can be wider.
2. **Rotate quarterly** (or on every team member departure). Document the
   rotation in `docs/rotations.md` (project-local).
3. **Use `prod` with `require_confirm: true` always.** Don't disable this
   for "convenience".
4. **CI runs should pass `--force --yes`** explicitly. Don't bake these
   into a wrapper script that runs against non-prod envs without
   intervention.
5. **Audit log retention:** envguard does NOT rotate the audit log. Set
   up `logrotate` or ship the JSONL to your SIEM via Filebeat/Vector.
6. **Host hardening:** Use full-disk encryption. Disable core dumps for
   shells that run envguard. Don't run envguard on shared multi-user
   hosts (other users may ptrace you).
7. **`.envguard/keys/*.key.old.*` files:** Delete these once ALL
   teammates confirm they can decrypt with their new keys. Until then,
   keep them on a secure drive (not git, not cloud).
