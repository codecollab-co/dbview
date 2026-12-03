# JSON output

With `--json` every command prints exactly one document on stdout. Progress and warnings go to stderr.
Raw-text commands (`logs`, `completions` on success) print text, so do not parse them.

**Layout.** When stdout is not a terminal (a pipe, a file, an agent) the document is one compact line. On a terminal it is
indented. `--compact` and `--pretty` force one or the other (not both). Only whitespace differs; parse it as JSON and
never match on spaces. `sql query --format json` (without `--json`) is always indented.

## Envelope

```json
{ "ok": true,  "data": { }, "meta": { "requestId": "...", "durationMs": 12 } }
{ "ok": false, "error": { "code": "READONLY_BLOCKED", "message": "...", "hint": "...", "nextAction": "change_mode",
                          "risk": "write", "retryable": false }, "meta": { } }
```

A listing cut into pages (`connections list` and `meta tables` with `--page-size`) keeps `data` a plain array and adds
`meta.page`: `{ "no": 2, "size": 50, "total": 120, "hasNext": true }`. Without `--page-size` the list is complete and has no `page`.

- Fields are only added within one contract version; never rely on field order or on spaces.
- `error.code` is stable. `message`, `hint` and `detail` are display text.
- `error.nextAction`: `change_mode`, `confirm`, `use_force`. `error.risk`: the kind of statement that was blocked.
- On some failures `data` is present next to `error` (a connection test's steps, the results of statements that ran
  before the failing one).
- Secrets never appear.

## Exit codes

| Code | Meaning | Error codes |
|---|---|---|
| 0 | ok | |
| 1 | other error | `INTERNAL`, `DATABASE_ERROR`, `CONFLICT`, `SYNTAX_ERROR`, `SESSION_BUSY`, `NOT_SUPPORTED`, `SECRET_UNAVAILABLE`, ... |
| 2 | invalid arguments | `INVALID_ARGUMENT` |
| 3 | connection or tunnel failure | `CONN_FAILED`, `AUTH_FAILED`, `TUNNEL_FAILED`, `DRIVER_MISSING`, `JAVA_MISSING` |
| 4 | blocked by policy | `READONLY_BLOCKED`, `NEEDS_APPROVAL`, `PERMISSION_DENIED` |
| 5 | not found | `NOT_FOUND` |
| 6 | cancelled or timed out | `CANCELLED`, `TIMEOUT` |

## What to do for each code

| Code | Do |
|---|---|
| `INVALID_ARGUMENT` | fix the command from `error.message` and `hint`; do not retry unchanged |
| `NOT_FOUND` | list first (`connections list`, `meta tables`); names are matched ignoring case |
| `CONN_FAILED`, `AUTH_FAILED` | `connections test <name> --json`, read `data.steps`; report to the user; do not guess passwords |
| `READONLY_BLOCKED`, `PERMISSION_DENIED` | stop and tell the user; see safety.md |
| `NEEDS_APPROVAL` | ask the user; re-run with `--allow-write --yes` (SQL) or `--yes` only after they agree |
| `SYNTAX_ERROR`, `DATABASE_ERROR` | read `message`, fix the SQL |
| `TIMEOUT` | `retryable` is true; narrow the query or raise `--timeout` |
| `CANCELLED` | the user or a signal stopped it; do not retry on your own |
| `NOT_SUPPORTED` | this database or build cannot do it; read the hint, do not try to emulate it with other statements |
| `DRIVER_MISSING` | a SQL Server or Oracle driver jar is not installed: tell the user (`dbview drivers list`); do not download on your own |
| `CONFLICT` | name already used, or the record changed; read the hint |
| `SECRET_UNAVAILABLE` | the system keychain is locked or missing; tell the user |

## Data shapes

`sql query`:

```json
{ "statements": [ { "index": 1, "sql": "SELECT ...", "kind": "read", "verdict": "allow", "executed": true,
    "columns": [ { "position": 1, "name": "id", "typeName": "int8" } ],
    "rows": [ [ 1 ] ], "rowCount": 1, "hasMore": false, "page": { "no": 1, "size": 200, "hasNext": false, "firstRow": 1 },
    "rowsAffected": null, "durationMs": 3 } ],
  "warnings": [ ] }
```

`page` appears in paged mode only; `hasMore` is for streamed mode. A dry run has `"dryRun": true` and `executed: false`.
A column also has `table`, `schema` and `sourceName` when the database tells which table a column comes from (not for
expressions). A statement that needed approval and ran has `"verdict": "allow"`, `"approved": true`, `"executed": true`
(its `reason` still says why approval was needed); one that did not run keeps `"verdict": "needs-approval"`, `"executed": false`.
`sql count`: `{ "count": 42, "durationMs": 3 }`. `meta table`: `{ ref, columns[], primaryKey[] }`.
`connections *`: the connection plus `hasPassword`. `connections test`: `{ ok, steps[], server }`.
