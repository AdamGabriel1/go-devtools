# envguard audit log format

The audit log is at `.envguard/audit.log` and is JSONL (one JSON object
per line). It is append-only and mode `0600` (readable only by the owning
user). It is **never rotated automatically** — set up `logrotate` or ship
it to your SIEM if you need retention beyond what fits on disk.

## Schema

Each line is a JSON object with the following fields:

| Field      | Type     | Always present? | Description |
|------------|----------|-----------------|-------------|
| `kind`     | string   | yes             | Event kind. One of: `init`, `encrypt`, `decrypt`, `exec`, `rotate`, `key_add`, `key_list`. |
| `env`      | string   | no              | Env name operated on (e.g. `"prod"`). Empty for global events like `init`. |
| `key_names`| []string | no              | List of env-var NAMES affected (e.g. `["DATABASE_URL","API_KEY"]`). **NAMES ONLY — never values.** Only populated when `--verbose` is set for `exec`/`decrypt`; always populated for `encrypt`. |
| `key_count`| int      | no              | Total count of keys processed. Useful when `key_names` is omitted. |
| `cmd`      | string   | no              | For `exec` events: the shell command run by the child (e.g. `"npm start"`). For `rotate`: a summary like `"old=age1xyxy… new=age1xyxy…"`. **NOT** the env vars themselves. |
| `exit`     | int      | no              | For `exec` events: the child's exit code. 0 if the child exited cleanly. |
| `err`      | string   | no              | Short error string if the operation failed. Callers MUST redact values before passing in. |
| `user`     | string   | yes             | The OS user who ran envguard (from `$USER` / `$USERNAME`). |
| `ts`       | string   | yes             | RFC3339 UTC timestamp. |

## Redaction policy

The schema **structurally** cannot hold secret values:

- There is no `value` field. Adding one would require changing the `audit.Event`
  Go struct, which is reviewed by maintainers.
- `key_names` holds env-var names only. The parser does not write to this
  field from values.
- `cmd` holds shell commands. envguard's `exec` builds the audit event
  AFTER parsing the child command, so values from the `.env` file do
  not leak into `cmd`.
- `err` is short (≤80 chars) and truncated by `Redact()` to defend
  against callers accidentally passing long error strings that might
  contain values.

## Example events

```jsonl
{"kind":"init","env":"dev","user":"alice","ts":"2026-01-15T10:23:01Z"}
{"kind":"encrypt","env":"dev","key_count":4,"key_names":["DATABASE_URL","API_KEY","REDIS_URL","FEATURE_FLAG_NEW_UI"],"user":"alice","ts":"2026-01-15T10:24:15Z"}
{"kind":"decrypt","env":"dev","key_count":4,"key_names":["DATABASE_URL","API_KEY","REDIS_URL","FEATURE_FLAG_NEW_UI"],"user":"alice","ts":"2026-01-15T10:25:03Z"}
{"kind":"exec","env":"dev","cmd":"npm start","exit":0,"key_count":4,"user":"alice","ts":"2026-01-15T10:25:30Z"}
{"kind":"exec","env":"prod","cmd":"docker compose up","exit":0,"key_count":12,"user":"alice","ts":"2026-01-15T11:01:00Z"}
{"kind":"rotate","env":"prod","cmd":"old=age1xyxy… new=age1xyxy…","user":"alice","ts":"2026-01-15T11:30:00Z"}
{"kind":"key_add","env":"staging","cmd":"bob.pub","user":"alice","ts":"2026-01-15T12:00:00Z"}
{"kind":"key_list","user":"alice","ts":"2026-01-15T12:01:00Z"}
```

## Reading the audit log

### Pretty-print (default)

```bash
envguard audit
```

Output is one event per line, space-separated:

```
2026-01-15T10:23:01Z init env=dev
2026-01-15T10:24:15Z encrypt env=dev keys=4
2026-01-15T10:25:30Z exec env=dev cmd=npm start keys=4 exit=0
```

With `--verbose`, `key_names` is appended:

```
2026-01-15T10:24:15Z encrypt env=dev keys=4 names=[API_KEY,DATABASE_URL,FEATURE_FLAG_NEW_UI,REDIS_URL]
```

### Filter by date

```bash
envguard audit --since 2026-01-01
```

### JSONL output (for SIEM ingestion)

```bash
envguard audit --json
```

Each line is a valid JSON object. Pipe into `jq` for filtering:

```bash
envguard audit --json | jq 'select(.kind == "exec" and .env == "prod")'
```

## File permissions and rotation

- File mode: `0600` (read/write by owner only).
- envguard opens the file with `O_APPEND | O_CREATE | O_WRONLY` so it
  never truncates existing content.
- envguard does **not** rotate the log automatically. The user manages
  retention (logrotate, SIEM forwarder, or manual cleanup).

## Trust model

The audit log is **best-effort**: if an attacker has write access to
`.envguard/audit.log`, they can delete entries or forge new ones. The
audit log defends against accidental exposure and helps incident
response — it is **not** a tamper-evident log.

For tamper-evident audit, pipe `envguard audit --json` to a remote
SIEM (Splunk, Elastic, Loki, CloudWatch Logs) on each invocation:

```bash
envguard audit --json | fluent-bit --parser=jsonl --output=...
```

Or ship the file with a forwarder (Filebeat, Vector) that reads in
near-real-time.
