# CLI, MCP and agent skill design

The command line is for scripts and AI agents. It is one more adapter over the core (`cmd/dbview`), built from the same module as the app.

## 1. Modes

| Mode | When | How |
|---|---|---|
| Headless (default) | no app running | the CLI loads the core in its own process, opens connections on demand, closes them when the command ends |
| Attached | the app or the `runtime` is running with its control socket enabled | the CLI sends the call to the app over the socket, using the stored token, so tunnels and sessions are shared |

`dbview` picks attached mode if the socket answers, otherwise headless. `--headless` forces the second. There is no edition concept and no login.

As built: the commands that go through `runtime.Core` (types, connections list/get/create/update/delete/test of a saved connection, meta databases/schemas/tables/table, sql query, history list) use the runtime when one answers (`app.svc` fills `Services.Core` with a `runtime.Client`, or with `runtime.Local` over the in-process services). The rest (ddl, search, count, explain, format, saved queries, settings, import/export, unsaved test, `--dry-run` checks, tunnel secrets) always run in this process against the same data folder and open their own sessions. `status` shows whether a runtime answers. A runtime that refuses the contract version stops the command with the contract error (C16); `status` reports it instead of failing. `tests/cli/attached_test.go` runs 16 commands both ways and compares the output.

## 2. Command tree

```
dbview version
dbview status                              app, socket, MCP, driver and Java status
dbview app start | stop | restart | status   the desktop window (dbview-app next to dbview, or DBVIEW_APP)
dbview runtime start | stop | status        background core without a window (holds tunnels and sessions)

dbview types                                 list supported database types
dbview connections list [--page-no N --page-size M]
dbview connections get <id|name>
dbview connections test <id|name>          or test with --type --host --port ...
dbview connections create --name N --type T --host H --port P --database D --user U [--url URL] [--password-stdin]
                          [--option key=value]... [--tunnel-password-stdin] [--dry-run]
dbview connections update <id|name> [flags] [--option k=v] [--unset-option k] [--clear-password] [--yes]
dbview connections delete <id|name> --yes [--dry-run]
dbview connections groups list | create <name> [--colour C] | rename <group> [new-name] [--colour C] | delete <group> --yes
dbview connections export [name...] [--file f] [--force]     no passwords, no ids
dbview connections import --file f [--on-conflict skip|rename|replace] [--dry-run] [--yes]

dbview meta databases <conn>
dbview meta schemas   <conn> --database D
dbview meta tables    <conn> [--database D] [--schema S] [--kind table|view|sequence] [--search text] [--page-no N --page-size M]
dbview meta table     <conn> <name> [--database D] [--schema S]
dbview meta ddl       <conn> <name> [--kind table|view]
dbview meta search    <conn> <text> [--kind ...]

dbview sql query <conn> --sql "..." | --file f   [--database D --schema S]
                 [--page-no n --page-size n] [--result-set n] [--no-row-number]
                 [--format table|json|csv] [--limit n] [--timeout 30s]
                 [--allow-write --yes] [--dry-run]
dbview sql count   <conn> --sql "SELECT ..."
dbview sql explain <conn> --sql "..." [--analyze [--allow-write --yes]]
dbview sql format  [conn] --sql "..." [--dialect postgres|mysql|mariadb|sqlite]
dbview sql query <conn> --manual [--session name] ...    run in a manual transaction (needs the runtime)
dbview txn commit | rollback | status <conn> [--session name]
dbview txn savepoint | rollback-to | release <conn> <name>
dbview txn list
dbview data apply [conn] --file changes.json|- [--dry-run] [--yes]
dbview data generate <conn> --table T --rows N [--seed S] [--rule col=gen[:arg]]... [--null-ratio R] [--dry-run] [--yes]
dbview data copy-as <conn> --sql "SELECT ..." --format insert|update|delete|in|csv|tsv|json|markdown|values
                    [--key cols] [--table T] [--limit n] [--no-header]
dbview history list [--connection c] [--limit n]
dbview queries list | get <name> | save --name N --sql S [--folder F --connection C --overwrite] | delete <name> --yes
dbview settings get [key] | set <key> <value> | unset <key>     keys: query.limit, query.pageSize, query.timeout

dbview mcp enable | disable | restart | status | tools | config [--connection id]
dbview mcp call <tool> --args-json '{...}' [--dry-run]
dbview mcp policy <connection> [none|read|write-with-approval]
dbview mcp serve [--stdio | --http addr | --socket path]

dbview drivers list | upload <driver> <jar> --yes | download <driver> | delete <driver> [jar] --yes
dbview commands                                every command and its flags (the tree, for scripts and agents)

dbview skill install --client claude-code|codex [--dir path] [--dry-run] [--force --yes]
dbview skill update | uninstall | status

dbview completions [bash|zsh|fish|powershell] [--install [--yes] | --print-path]   # no argument: the shell of $SHELL
dbview logs [cli|app] [-n lines] [--follow]
```

Connections can be addressed by id or by unique name. Passwords are never taken as a flag value in the documented form; `--password-stdin` and the keychain are used so they stay out of shell history. A `--password` flag exists only for scripts and prints a warning.

`runtime start` is optional. Without it every command is self-contained; with it, tunnels, logins and the Java bridge stay up between commands and an idle timeout shuts it down. The CLI and agent skill tell agents to start it before a batch of work (`status` reports whether it is running).

Not copied from the reference CLI, on purpose: installing or updating the app or the CLI itself, account login and logout, and edition selection. DBView is built from source and has one edition.

## 3. Output

Human output is a readable table or text. `--json` prints exactly one JSON document on stdout; logs and progress go to stderr.

**Layout of the JSON**: one rule, in `envelope.go` (`indentJSON`). `--pretty` indents; `--compact` prints one line; with neither, the document is indented when stdout is a terminal and printed on one line otherwise (a pipe, a file, an agent). Compact output costs about 40 % fewer characters. Only whitespace differs, never the data; the two flags exclude each other (`INVALID_ARGUMENT`). `sql query --format json` (the rows alone, without `--json`) is always indented.

```json
{
  "ok": true,
  "data": { },
  "meta": { "requestId": "…", "durationMs": 12 }
}
```
```json
{
  "ok": false,
  "error": {
    "code": "READONLY_BLOCKED",
    "message": "This connection is read-only.",
    "detail": "…",
    "hint": "Run on a replica, or set the connection mode to ask.",
    "nextAction": "change_mode",
    "retryable": false,
    "risk": "write"
  }
}
```

Rules:
- Fields are only added, never renamed, within contract version 1.
- `error.code` is the contract code from the API doc; scripts branch on it.
- `retryable: false` means do not repeat the same command.
- Secrets never appear. `connections get` shows `hasPassword`.

**Exit codes**: 0 ok; 1 general error; 2 invalid arguments; 3 connection or tunnel failure; 4 blocked by policy (read-only, approval needed, a missing `--yes`); 5 not found; 6 cancelled or timed out. A failed command can still carry `data` (a connection test keeps its steps; a failed batch keeps the statements that ran). `sql query --json` returns `data.statements[]`, one entry per statement with `kind`, `verdict`, `executed`, `columns`, `rows`, `rowCount`, `hasMore` and `durationMs`. A statement that needed approval and ran because of `--allow-write --yes` shows `verdict: allow` and `approved: true`, and its `reason` still says why approval was needed; a statement that did not run keeps `needs-approval`. A column carries `table`, `schema` and `sourceName` when the database reports them. Times in output are UTC.

## 4. Safety flags

| Flag | Meaning |
|---|---|
| `--dry-run` | for create, update, delete, writes and plans: show what would happen, change nothing |
| `--yes` | confirm a destructive or write action; without it the command fails with `NEEDS_APPROVAL` (exit 4), `nextAction: confirm`, and says what it needs |
| `--dry-run` | on `sql query`: classify each statement and show the decision (kind, allow / needs-approval / block, reason); open no session and write no history |
| `--allow-write` | on `sql query`, allow statements the Guard classifies as write, and only if the connection mode permits them |

The CLI follows the same Guard as the app. A CLI run is a `cli` caller with the connection's agent policy; `--allow-write` cannot override a `read-only` connection.

## 5. SQL paging

`--page-no` and `--page-size` apply to the first statement's result (paged mode). The statement entry reports `page {no, size, hasNext, firstRow}`, `columns` and `rows`; row numbers are added unless `--no-row-number`. A multi-statement input returns `statements[]`, and `--result-set n` keeps one. Without paging flags the CLI streams up to `--limit` rows (default 1,000) and says if more exist. The defaults come from the settings `query.limit`, `query.pageSize` and `query.timeout`; a flag wins. `--result-set` filters JSON output too. Ctrl-C cancels the running statement and exits 6 (a second Ctrl-C kills the process).

## 6. MCP

- `mcp serve --stdio` is the standard way for an agent client to start DBView as a tool server; it uses headless mode.
- `mcp enable` turns on the app's local endpoint (loopback or socket, token required); `mcp config` prints a client config containing the token and warns that it is a secret.
- `mcp tools` lists the tools; `mcp call` invokes one for testing.

Tools (read-oriented by design):

| Tool | Notes |
|---|---|
| `list_connections` | id, name, type, environment, mode; only connections whose agent policy is not `none` |
| `get_connection` | non-secret details |
| `list_databases`, `list_schemas`, `list_tables` | metadata |
| `describe_table` | columns, keys, indexes |
| `get_ddl` | |
| `run_query` | one statement; row cap; Guard applies; write needs approval |
| `explain_query` | |
| `describe_capabilities` | contract version, supported database types, limits |

Creating, updating or deleting connections is **not** exposed over MCP: an agent that can create connections can point the app at any host with stored credentials. These stay CLI-only and need `--yes`.

## 7. Agent skill bundle

A skill is a folder an AI coding tool loads to learn how to use a program.

```
skill/dbview/
  SKILL.md              when to use, first commands, safety rules, common commands
  references/
    commands.md         full command shapes
    json-output.md      the envelope and codes
    safety.md           read-only, approvals, secrets
    troubleshooting.md  tunnel, driver, Java problems
```

`SKILL.md` rules for the agent:
1. Run `dbview status --json` first and read `data.summary` and `error.nextAction`.
2. Prefer `meta` and `sql` commands; do not open the app unless asked.
3. Branch on `error.code`, never on message text.
4. Never retry an unchanged command when `retryable` is false.
5. Use `--dry-run` before writes with unclear impact; use `--yes` only for explicit destructive intent.
6. Never print or log passwords or tokens; treat `mcp config` output as a secret.
7. Respect `read-only`: if blocked, say so and suggest the user changes the mode; do not look for a way around it.

`dbview skill install --client claude-code|codex` copies the folder to `~/.claude/skills/dbview` or `~/.codex/skills/dbview` (or `<dir>/dbview` with `--dir`) and writes `.dbview-skill.json` (skill version, CLI version, file hashes). The bundle is embedded in the binary: the source is `skill/dbview/`, copied to `backend/internal/cli/skillbundle/` by `go generate ./internal/cli`, and a test fails when the copy is stale. A folder without the manifest, a symlink, or a folder whose files were edited is a CONFLICT; `--force --yes` replaces it after moving the old folder aside to a backup. `update` and `uninstall` follow the same rules; `status` lists both clients; installing an unchanged skill reports `unchanged`. The install scripts (`scripts/install-cli.sh`, `scripts/install-cli.ps1`) verify a SHA-256 checksum, take the download address from `--base-url` or `DBVIEW_RELEASE_URL` (none is built in), and can run `skill install` with `--skill`.

## 8. Other behaviour

- Completions for bash, zsh, fish and PowerShell are generated from the command tree.
- `dbview logs` prints `cli` (default) or `app` log lines (text, so never `--json`). Every command appends one line (time, exit code, command words, error code) to `<data folder>/logs/cli.log`; arguments, SQL and passwords are never written. The file moves to `cli.log.1` at 1 MiB. `logs --follow` stops on Ctrl-C.
- Other command groups (runtime, mcp, approvals, ai) register themselves through `registerGroup` in `init()`.
- `completions --install` writes the script to the standard per-user folder of the shell (bash: `$XDG_DATA_HOME/bash-completion/completions/dbview`; zsh: `~/.zfunc/_dbview`; fish: `$XDG_CONFIG_HOME/fish/completions/dbview.fish`; PowerShell: `$XDG_CONFIG_HOME/dbview/completions/dbview.ps1`). It prints the path and asks `[y/N]` first (`--yes` skips the question; with `--json` and no `--yes` it fails with `NEEDS_APPROVAL` instead of asking). It never edits a shell profile: for zsh and PowerShell it prints the one line to add. `--print-path` only shows the path.
- `app`: `start` launches `dbview-app` (next to the `dbview` binary, or the path in `DBVIEW_APP`) detached, with `DBVIEW_HOME` set to the CLI's data folder, and waits until the app writes `msg=started` to `<data folder>/logs/dbview.log` (the app has no control socket yet; this line is its health signal). It keeps `<data folder>/app/app.json` (pid, program, start time) and checks on every call that the pid is still that program. `stop` sends SIGTERM (a graceful quit) and waits `--timeout` (10 s); `--force` kills. `restart` is both; all three are idempotent. A missing program is `NOT_FOUND` with a hint (`make app`, `DBVIEW_APP`). On Windows `stop` ends the process (best effort). `status` and `dbview status` report installed, running, pid. A window opened by hand (not through the CLI) is not known to the CLI.
- `drivers` manages the JDBC jars of the bridge databases (SQL Server, Oracle) in `<data folder>/drivers/<driver>/` (`DBVIEW_DRIVERS_DIR` overrides it). `download` fetches the pinned Maven Central jar and refuses a different SHA-256; `upload` copies a jar you have (it must be a zip archive, 256 MiB at most, and needs `--yes` because a jar is code that DBView loads); `delete` needs `--yes`; all have `--dry-run` where they change something.
- `mcp restart` restarts the endpoint inside the runtime (and starts the runtime if it is not running); `mcp call --dry-run` looks the tool up, lists missing required arguments and sends nothing.
- `dbview commands` lists every runnable command with its flags and whether it has examples; the tests and `scripts/cli-smoke.sh` walk it, so a new command is covered by the table tests without editing them.
- `connections groups list|create|rename|delete [--colour]` manage the groups the app tree shows; `connections update --group` and `connections list --group` take a group name (ignoring case) or id, `""` or `none` for no group. `groups delete` needs `--yes`; its connections stay, ungrouped. The `position` of a connection in the JSON is its place inside its group (counted from 0, in tree order), also for a connection that was never dragged.
- `drivers` live in `<data folder>/drivers` (`DBVIEW_HOME`), so a throwaway home isolates upload and delete. A driver that has no jar there is read from the old `~/.dbview/drivers` when that has one; `drivers list` says so (`legacy: true`, a note line). `DBVIEW_DRIVERS_DIR` still overrides both.
- `app start` stops the program it launched when the start times out (the whole process group, so helpers go too) and forgets it; Ctrl-C while waiting leaves it running and tracked, so `app stop` works.
- `runtime start` refuses a data folder whose socket path is over 100 characters before it spawns anything. `runtime stop` lists open manual transactions and needs `--yes` to roll them back (`rolledBack` in the JSON); with none open it needs nothing.
- `transfer export --gzip` appends `.gz` to the name when it is missing and refuses xlsx. An empty result is not an error: the file holds the header and the result carries a warning. A failing SELECT returns the server's own error (`NOT_FOUND`, `SYNTAX_ERROR`).
- `transfer import --create` gives the new table a primary key: the columns named by `--key`, else an integer column named `id` (or `<table>_id`) whose values are all present and unique. With no such column the result warns that loading the file again adds every row again. A second load of the same file (same SHA-256) into the same table is refused with `CONFLICT` when the table has no key and the policy is the default `error`, unless `--allow-duplicates` is given.
- An "already exists" error is `CONFLICT` (not `SYNTAX_ERROR`) from PostgreSQL, MySQL, MariaDB and SQLite, in `sql query`, `transfer run-file` and `ddl`.
- Hidden aliases, not listed in any `--help` or in `dbview commands`: `--data-source-id <connection>` (the reference CLI's way to name the connection; it is moved into the connection argument of any command that takes one) and `--result-set-id <n>` (same as `--result-set`).
- `mcp call --dry-run` reports `risk {level, action}` (read tools: low, read; tools that can change data: high, write) and `confirmationRequired`. `mcp restart` with the endpoint off is a status (`enabled: false` and a note), not a `CONFLICT`.
- `ddl plan --help` lists every field of a definition file; a test compares the text with the ddl types.
- No automatic update check and no self-update in v1.
- The CLI never starts the GUI unless `app start` is run.

## 9. Testing

- Golden tests of every `--json` output against fixtures (one-line JSON; `-update` rewrites them, and the diff of a layout change must be whitespace only).
- Exit-code table test, and a table over the whole command tree (`sweep_test.go`): every command has a short text, an example and `--help`; an unknown flag is `INVALID_ARGUMENT` (exit 2); every command prints exactly one envelope whose exit code matches its error code; flag names are the shared ones (`--connection`, `--database`, `--schema`, `--format`, `--yes`, `--dry-run`).
- No test password, no `user:password@` URL and no `"password":"..."` in any golden file or help text.
- `scripts/cli-smoke.sh` runs the command tree against SQLite and (with `DBVIEW_TEST_PG`) PostgreSQL in a throwaway data folder and exits non-zero on any unexpected exit code or non-JSON output. Besides help checks it really runs groups, `ddl` (create, alter, view, drop), `data apply` and `copy-as`, `diff compare` and `plan`, approvals through `mcp call`, saved charts (a row it writes into the app database, as the app would) and, with `SMOKE_AGENT=1`, the runtime with manual `txn` steps, on a scratch table `w4_t` (PostgreSQL schema `w4_cli_smoke`, dropped at the end).
- Headless and attached modes run the same commands and compare output (`tests/cli/attached_test.go`); the whole scenario (create a connection, test, list schemas, query, page, export) runs headless against Docker PostgreSQL on 55433 and a SQLite temp file (`tests/cli/headless_test.go`, golden files in `tests/cli/testdata`), also with `TZ=Asia/Tokyo`.
- A test that no output (stdout, stderr, logs) contains the test password.
- Skill bundle test: install into a temp directory, verify files and the manifest, verify refusal to overwrite foreign files.

## 10. Data changes, copy-as and manual transactions

### Change files (`data apply`)

One JSON document, one table, any number of changes (at most 10,000). Unknown fields are an error (a typo must not drop a safety check).

```json
{
  "connection": "pg",
  "database": "shop", "schema": "public", "table": "orders",
  "key": ["id"],
  "acceptRisk": false,
  "changes": [
    {"op": "update", "key": {"id": 7}, "old": {"status": "new"}, "set": {"status": "paid", "note": null}},
    {"op": "insert", "set": {"id": 9, "status": "new", "total": "12345678901234567890.50"}},
    {"op": "delete", "key": {"id": 3}}
  ]
}
```

- `connection` is optional when the command names it; if both are given they must agree. `database` and `schema` are optional. `table` is required.
- `key` (optional) chooses the columns that find a row. Without it the primary key is used, else the first unique key over NOT NULL columns; a table with neither is refused with `NO_PRIMARY_KEY`. Any other key (not primary or unique) needs `"acceptRisk": true`; a change whose key and old values match more than one row is refused and nothing is written.
- `update`: `key` holds the key columns' current values. `old` (optional) holds the values last seen in other columns; they are added to the WHERE, so a row changed or deleted in the meantime is `CONFLICT` and nothing is written. `set` holds the new values. An update that sets every column to its old value is dropped with a warning.
- `insert`: `set` is the row; columns left out take their default. `delete`: `key` (and optionally `old`).
- Values are JSON. `null` is NULL and `""` is the empty string (they are never mixed up). Numbers keep every digit; write integers beyond 2^53 and exact decimals as a JSON number or a string. Booleans, dates and times are strings or `true`/`false`. A JSON column takes any JSON value (a string must itself be valid JSON text). Bytes are `"\\x"` plus hex. PostgreSQL array columns take a JSON array. `{"$default": true}` asks for the column's default. Generated columns and `GENERATED ALWAYS` identity columns cannot be written (`INVALID_ARGUMENT`); `NaN` and `Infinity` are the strings `"NaN"`, `"Infinity"`, `"-Infinity"` for float columns.
- Everything runs in one transaction on one session. Each update and delete first locks and counts its row (`SELECT ... LIMIT 2`, `FOR UPDATE` where the database has it); 0 or 2+ rows is `CONFLICT` and everything is rolled back. The statements are parameterised, so values never become SQL text; history records the SQL with placeholders and no values.

Output (`--json`): `data.preview` (per change: `sql`, `args`, `display` = the SQL with the values written in, `expect`, `matches`, `status`), `data.commit` when it ran (`committed`, per-change `status`: `ok`, `rolled-back`, `failed`, `missing`, `skipped`, `rowsAffected`, `error`), `data.dryRun`. A failed commit is an error envelope that still carries `data`, so the per-change results are not lost.

Safety: `--dry-run` writes nothing and shows the Guard's verdict. The CLI is always asked to confirm a write, so without `--yes` the command exits 4 (`NEEDS_APPROVAL`) after showing the preview. A `read-only` connection answers `READONLY_BLOCKED` with or without `--yes`. SQL Server and Oracle answer `NOT_SUPPORTED`.

### `data copy-as`

Runs one SELECT (limit `--limit`, default the `query.limit` setting) and writes its rows in a format. SQL formats use the dialect's quoting; NULL, the empty string, bytes (`\x...` on PostgreSQL, `X'..'` elsewhere) and exact numbers are written so the statement stores what was read. `insert` and `values` list every column; `update` and `delete` need `--key`; `in` writes `"col" IN (...)` (NULLs skipped, duplicates removed). `csv` writes NULL as an empty field and the empty string as `""`; `tsv` is COPY style (`\N` for NULL, tab/newline/backslash escaped); `json` is an array of objects; `markdown` escapes `|` and newlines. The table comes from the result's source table or `--table`. A value cut by the result size limit is refused. Data: `{format, rows, hasMore, text}`.

### Manual transactions (`sql query --manual`, `txn`)

`--manual` runs the statements on a session the runtime keeps for the connection (`--session` names more than one) and leaves a transaction open. It needs the runtime: without one, or with `--headless`, it answers `NOT_SUPPORTED` with the hint `dbview runtime start`. The Guard applies to every statement (CLI caller, so writes need `--allow-write --yes`; a read-only connection still refuses writes). The answer is the usual run result plus `connection`, `session` and `transaction` (`{open, aborted, since, statements, savepoints, idleMs, idleTimeoutMs}`). `txn commit` and `txn rollback` end it and close the session; `txn savepoint`, `rollback-to` and `release` manage savepoints; `txn status` and `txn list` look. A transaction idle for the setting `txn.idleTimeout` (default 15 minutes, `0s` never) is rolled back, the next `txn` call says so (`NOT_FOUND` with the reason), and stopping the runtime rolls back what is open and logs a warning.
