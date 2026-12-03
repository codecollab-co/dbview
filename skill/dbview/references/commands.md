# Command reference

Every command accepts `--json` (one JSON document on stdout, logs on stderr; `--compact` or `--pretty` set the layout) and
`--headless` (never use a running runtime). Names accept a connection name or id. `dbview commands --json` lists every
command with its flags; `dbview <command> --help` has examples and is the last word.

## Housekeeping

| Command | Notes |
|---|---|
| `dbview version` | `data.version`, `data.contractVersion` |
| `dbview status` | `data.summary`, data folder, skill install state |
| `dbview types` | database types and default ports |
| `dbview logs [cli\|app] [-n 100] [--follow]` | plain text, never JSON; `cli` has one line per command (no arguments, no SQL) |
| `dbview commands` | every runnable command with its flags (`data.commands[]`) |
| `dbview completions [bash\|zsh\|fish\|powershell]` | prints a completion script (the shell comes from `$SHELL` when you give none) |
| `dbview completions --print-path` | where `--install` would write; writes nothing |
| `dbview completions --install [--yes]` | writes the script to the shell's standard user folder after asking; never edits a shell profile. Only on request |
| `dbview settings get [key]`, `settings set <key> <value>`, `settings unset <key>` | keys: `query.limit`, `query.pageSize`, `query.timeout` |

## Connections

```
dbview connections list [--group NAME|none] [--page-no N --page-size M]
dbview connections get <name>
dbview connections create --name N [--type postgres|mysql|mariadb|sqlite] [--host H --port P --database D --user U --tls MODE]
                          [--url URL] [--mode read-only|ask|full] [--env dev] [--color C] [--password-stdin] [--dry-run]
                          [--option key=value]... [--tunnel-password-stdin]
dbview connections update <name> [--name --host --port --database --user --tls --mode --env --color --group NAME|""]
                          [--password-stdin | --clear-password] [--option key=value]... [--unset-option key]...
                          [--tunnel-password-stdin | --clear-tunnel-password] [--yes] [--dry-run]
dbview connections delete <name> --yes [--dry-run]
dbview connections test <name>
dbview connections test --type T --host H ... [--url URL] [--password-stdin]      (unsaved settings; nothing is stored)
dbview connections groups list | create <name> [--colour C] | rename <group> [new-name] [--colour C] | delete <group> --yes
dbview connections export [name...] [--file f.json [--force]]                     (no passwords, no ids)
dbview connections import --file f.json|- [--on-conflict skip|rename|replace] [--dry-run] [--yes]
```

- `--url` forms: `postgres://user@host:5432/db?sslmode=require`, `mysql://...`, `mariadb://...`, `sqlite:///abs/path.db`.
  A password inside a URL is refused. Use either `--url` or the separate flags.
- SQLite: `--type sqlite --database /path/to/file.db` (no host).
- Moving to a mode that can write (`ask`, `full`) needs `--yes`. Lowering the mode does not.
- Tunnels and cloud sign-in are settings, written with `--option key=value` (repeat the flag). The key `tunnel.kind` is
  `ssh`, `aws-ssm`, `azure-bastion`, `gcp-iap`, `gcp-cloudsql` or `oci-bastion`; its settings follow as
  `tunnel.ssh.host`, `tunnel.aws.instance`, `tunnel.aws.region` and so on; `credential.kind` is `password`,
  `aws-rds-iam` or `azure-entra`. A bad key or value is refused with `INVALID_ARGUMENT` naming the field when the
  connection is tested or opened. Secrets are never options: an option whose name has `password`, `passphrase` or
  `secret` is refused. The SSH password or key passphrase goes in on standard input with `--tunnel-password-stdin`
  (one secret per command: do not combine it with `--password-stdin`).
- Test steps: `connect`, `ping`, `server version` (tunnel stages come first when a tunnel is set, named `tunnel: ...`). A failed test exits 3 and still returns
  the steps in `data`.

## Metadata

```
dbview meta databases <name>
dbview meta schemas <name> [--database D]
dbview meta tables <name> [--database D] [--schema S] [--kind table|view|sequence|...] [--search text] [--page-no N --page-size M]
dbview meta table <name> <table> [--database D] [--schema S]       columns, keys, indexes, foreign keys, constraints, comment, size
dbview meta ddl <name> <object> [--database D] [--schema S] [--kind table|view|...]
dbview meta search <name> <text> [--database D] [--schema S] [--kind table,view] [--columns] [--limit N]
```

`meta ddl` returns `data.source`: `server` (SQLite, MySQL, MariaDB, PostgreSQL views) or `reconstructed` (PostgreSQL
tables, from the catalog); the text says which parts are included.

## Views, routines and schema changes (`ddl`)

```
dbview ddl objects <name> [--kind view|function|procedure|trigger] [--database D] [--schema S]
dbview ddl definition <name> <object> [--kind ...] [--on-table T] [--arguments "integer, text"]
dbview ddl types <name>                                  portable column types and what each becomes here
dbview ddl table <name> <table>                          a table as an editable JSON definition
dbview ddl plan  <name> (--file def.json | --action A --name N [--new-name N2] [--definition SQL] ...)    changes nothing
dbview ddl apply <name> (same flags) [--fingerprint F] --yes       runs the plan through the Guard
```

Actions: `create-database`, `drop-database`, `create-schema`, `drop-schema`, `create-table`, `alter-table`,
`drop-table`, `truncate-table`, `rename-table`, `copy-table [--with-data]`, `create-view`, `replace-view`, `drop-view`,
`create-routine`, `replace-routine`, `drop-routine`. `plan` prints the statements, the risks and a `fingerprint`;
`apply --fingerprint` refuses to run if the database or the definition changed since. Without `--yes`, `apply`
prints the plan and exits 4. A read-only connection refuses it.

## Schema comparison (`diff`) and charts

```
dbview diff compare <source> <target> [--source-schema S] [--target-schema S] [--source-database D] [--target-database D]
dbview diff plan    <source> <target> [same flags] [--direction to-target|to-source] [--item table:orders]... [--sql]
dbview charts list
dbview charts run <chart> [--param name=value]... [--cached] [--limit N]       a chart by id or name
dbview charts export <dashboard> [--file f.json [--force]]
```

- `diff compare` answers `data.items[]` (`key`, `kind`, `name`, `status` added|removed|changed|same, `changes[]`,
  `plannable`), `data.counts` and `data.identical`. Notes about what the database cannot compare are in `data.notes`.
  Different database kinds (PostgreSQL against MySQL) are `NOT_SUPPORTED`.
- `diff plan` answers the plan of `ddl plan` (`steps[]` with `sql`, `purpose`, `risks[]`; `fingerprint`). `--direction
  to-target` (default) changes the target to match the source. `--item` takes a key from `compare`. Nothing is run.
- `charts run` answers the chart's columns and rows like `sql query`; `--param` sets the chart's variables, and a date
  range is `--param range=2026-01-01..2026-01-31`. `charts list` answers `data.charts[]` and `data.dashboards[]`.
  A missing chart is `NOT_FOUND`; a chart whose SQL writes is refused.
- `charts export` never includes credentials or connection ids.

## Row changes (`data`) and transactions (`txn`)

```
dbview data copy-as <name> --sql SELECT [--format insert|update|delete|in|csv|tsv|json|markdown|values] [--key cols] [--table T] [--limit N] [--no-header]
dbview data apply [<name>] --file changes.json|- [--dry-run | --yes]
dbview data generate <name> --table T --rows N [--seed S] [--rule col=gen[:arg]]... [--null-ratio R] [--dry-run | --yes] [--progress]
dbview sql query <name> --sql S --manual [--session NAME]       the transaction stays open (needs `dbview runtime start`)
dbview txn list
dbview txn status|commit|rollback <name> [--session NAME]
dbview txn savepoint|release|rollback-to <name> <savepoint> [--session NAME]
```

`data apply` checks every change, finds rows by primary key, and writes all of it in one transaction or none;
`--dry-run` shows the SQL and the rows matched. `--yes` is required to write.

`data generate` fills a table with made-up rows (1 to 1,000,000; the same `--seed` gives the same rows). Types, names,
foreign keys, unique keys and CHECK lists are respected. `--dry-run` shows the plan and the first 20 rows. A real run
is a task (`tasks get|resume`) and needs `--yes`; `--rule col=skip|const:text|enum:a,b|int:1..9|date:2024-01-01..2024-12-31`.

## SQL

```
dbview sql query <name> (--sql S | --file F|-) [--database D] [--schema S]
                        [--page-no N] [--page-size N] [--limit N] [--result-set N] [--no-row-number]
                        [--format table|csv|json] [--timeout 30s] [--allow-write --yes] [--dry-run]
                        [--manual [--session NAME]]
dbview sql count   <name> (--sql S | --file F|-) [--database D] [--schema S] [--timeout 30s]
                          [--mode exact|estimate|auto [--cap N]]
dbview sql explain <name> (--sql S | --file F|-) [--analyze [--allow-write --yes]] [--timeout 30s]
dbview sql format  [<name> | --dialect postgres|mysql|mariadb|sqlite] (--sql S | --file F|-)
```

- Paged mode is on when `--page-no` or `--page-size` is given: one SELECT, `page = {no, size, hasNext, firstRow}`.
  Streamed mode keeps up to `--limit` rows and sets `hasMore`.
- `--no-row-number` only affects `--format table|csv`: JSON rows never contain a row-number column
  (`page.firstRow` gives the number of the first row).
- `--format` applies to human output only; with `--json` the envelope is printed. `--format json` without `--json`
  prints just `{columns, rows}`, indented.
- `--dry-run` classifies each statement (`kind`, `verdict`, `reason`) and runs nothing, opens no connection, writes no history.
- A statement that needed approval and ran has `verdict: allow`, `approved: true`, `executed: true`.
- `count --mode` adds `precision` to the answer: `exact`, `estimate` (the planner's guess: PostgreSQL, MySQL, MariaDB) or
  `atLeast` (counting stopped at `--cap`, default 100000, in `auto` mode). Without `--mode` the count is exact.
- `explain --analyze` runs the statement; for a write it needs the same approval as the write.
- Ctrl-C cancels the statement on the server and exits 6.

## History and saved queries

```
dbview history list [--connection N] [--limit 50]
dbview queries list [--connection N]
dbview queries get <name-or-id>
dbview queries save --name N (--sql S | --file F|-) [--connection N] [--folder F] [--overwrite] [--dry-run]
dbview queries delete <name-or-id> --yes [--dry-run]
```

## Skill

```
dbview skill install   (--client claude-code|codex | --dir <skills folder>) [--dry-run] [--force --yes]
dbview skill update    (same flags)
dbview skill uninstall (same flags)
dbview skill status
```

DBView never overwrites a folder it did not create; `--force --yes` moves it aside instead of deleting it.

## Files in and out (`transfer`) and tasks

```
dbview transfer export <name> (--table T [--schema S] | --sql S | --file F) --out f [--format csv|tsv|json|jsonl|sql|markdown|xlsx]
                       [--columns a,b] [--limit N] [--gzip (adds .gz; not for xlsx)] [--overwrite] [--null-text X] [--ddl] [--progress]
dbview transfer preview <file> [--connection N --table T] [--delimiter C] [--encoding E] [--header auto|yes|no] [--rows N]
dbview transfer import <name> <file> --table T [--create] [--map file_col=table_col]... [--policy error|skip|update|replace --key cols]
                       [--on-error stop|skip --rejects bad.csv] [--bulk] [--allow-duplicates] [--dry-run | --allow-write --yes]
dbview transfer run-file <name> <file.sql> [--transaction] [--on-error stop|continue] [--allow-write --yes]
dbview tasks list [--state S]... [--kind export|import|run-file] [--connection N] [--limit N]
dbview tasks get <id> | log <id> [--after N --limit N] | cancel <id> | resume <id> [--progress]
```

- Export runs the SELECT through the Guard on a read-only session; it never changes data. NULL and the empty string stay
  apart; text starting with `= + - @` is prefixed with `'` in csv, tsv and xlsx (`--no-safe-prefix` turns it off).
- Import and run-file write: `--allow-write --yes`, and never on a read-only connection. They run in the CLI process
  (a tunnel held by the runtime is not reached). `data` holds the task: `id`, `state` (`queued`, `running`, `paused`,
  `succeeded`, `failed`, `cancelled`), `progress`, `result`, and `error` on a failure.

## AI

```
dbview ai providers list|add|test|delete        keys are never shown; add with --key-stdin or --key-env NAME
dbview ai ask "<question>" [--connection N] [--intent text_to_sql|explain_sql|optimize_sql|fix_error|rewrite_sql|free_chat|make_chart]
                           [--sql S] [--error E] [--table T]... [--provider P] [--model M] [--agent]
```

`ai ask` sends the question and the schema of `--connection` to the provider the user configured. `--agent` lets the
model run read-only queries. Use it only when the user asked for the model's help.

## Runtime, MCP and approvals

```
dbview runtime start [--foreground] [--idle-timeout 30m] | status | stop [--yes]
dbview mcp status | enable [--reset-token] | disable | restart | tools | policy <name> [none|read|write-with-approval]
dbview mcp config [--client claude-code|codex|generic] [--transport stdio|http]
dbview mcp call <tool> --args-json '{...}' [--dry-run]
dbview mcp serve [--stdio | --http 127.0.0.1:PORT | --socket path]
dbview approvals list [--status pending|all] | approve <id> --yes | reject <id>
```

- The runtime keeps tunnels and sessions open between commands; commands use it automatically while it runs.
- `runtime stop` rolls back open manual transactions: with any open it lists them and needs `--yes`. Ask the user first.
- The MCP endpoint is served by the runtime. `mcp restart` restarts it (and starts the runtime if needed).
- `mcp call --dry-run` looks the tool up, lists missing required arguments, and sends nothing.
- A connection is invisible to agents until `mcp policy <name> read`. Agent writes wait for `approvals approve`, which
  is the user's decision.

## App

```
dbview app status | start [--timeout 30s] [--no-wait] | stop [--timeout 10s] [--force] | restart
```

The desktop program is `dbview-app` next to `dbview`, or the path in `DBVIEW_APP`. `status` is read-only
(`installed`, `running`, `pid`). Do not start or stop the app unless the user asks.

## Driver jars (SQL Server, Oracle)

```
dbview drivers list
dbview drivers download <mssql|oracle> [--dry-run]            from Maven Central, checked against a pinned SHA-256
dbview drivers upload <driver> <file.jar> --yes [--force] [--dry-run]
dbview drivers delete <driver> [<jar-name>] --yes [--dry-run]
```

A jar is code DBView loads. Never upload a jar the user did not give you; never download or upload on your own.

## Network proxy

```
dbview proxy test [--target URL] [--mode off|system|manual] [--host H --port N --user U --bypass LIST] [--password-stdin]
dbview settings set proxy.mode|host|port|user|bypass <value>
printf '%s' "$PASSWORD" | dbview settings set proxy.password -
```

The proxy is for DBView's own web traffic (driver downloads and AI providers), not for database connections.
`proxy test` sends one HEAD request and reports a stage (`ok`, `proxy_unreachable`, `proxy_auth`, `proxy_refused`,
`target_failed`). It saves nothing. Changing the proxy is the user's call; the password is never read or printed.
