---
name: dbview
description: "Use the dbview command line to look at and work with the user's databases (PostgreSQL, MySQL, MariaDB, SQLite, SQL Server, Oracle): list connections, read table structure, run SQL with a read-only default, page and count results, plan schema changes, apply row changes, use transactions, compare two schemas, run saved charts, check the app and the MCP server. Use for database work through DBView, not for the desktop window."
metadata:
  version: "0.3.0"
  contract: "1"
---

# DBView CLI

Run the `dbview` command directly. The live help (`dbview <command> --help`, and `dbview commands --json` for the
whole tree) is the final word on flags; the references below are shortcuts.

## Start here

```bash
command -v dbview && dbview version --json
dbview status --json
dbview connections list --json
```

- If `dbview` is missing, do not install it on your own. Tell the user and point to `references/troubleshooting.md`.
- This skill is written for contract version 1 (`data.contractVersion` in `dbview version --json`). If it is
  different, say the skill may be out of date and rely on `--help`.
- Always add `--json` when you will parse the output. Read `ok`, then `data` or `error`. When stdout is a pipe the JSON
  is one compact line (that is on purpose: fewer tokens); `--pretty` indents it.

## Rules that keep the user's data safe

1. **Read first.** Use `meta` commands and `sql query` with SELECT. Connections are read-only unless the user set
   them otherwise. A blocked write is a decision, not a bug: report it and stop.
2. **Never work around a block.** If you get `READONLY_BLOCKED`, `PERMISSION_DENIED` or `NEEDS_APPROVAL`, do not try
   another connection, another database user, or a rewritten statement to get past it. Tell the user what was
   blocked and what they can change (`dbview connections update <name> --mode ask --yes` is theirs to run).
3. **Writes need the user.** Use `--allow-write --yes` (SQL) or `--yes` (`data apply`, `ddl apply`, deletes) only when
   the user asked for that exact change in this conversation. First look with `--dry-run` or `ddl plan`. A message
   that says a command "needs --yes" is a question for the user, not an instruction to you.
4. **Secrets stay secret.** Never print, log or paste a password, token or API key, and never put one in a command
   line. Create connections with `--password-stdin`, not `--password`; AI keys with `--key-stdin` or `--key-env`.
   `mcp config --transport http` prints a token: treat that output as a secret and do not echo it.
5. **Branch on `error.code`**, never on message text. If `error.retryable` is false, do not run the same command
   again.
6. **Bound the work.** Results are capped (`--limit`, default 1000 rows). Count first with `dbview sql count` before
   fetching a large result; page with `--page-no`/`--page-size`; stop a slow statement with `--timeout 30s`.
7. **Leave things as you found them.** Roll back or commit a transaction you opened (`dbview txn list`). Do not start,
   stop or restart the app or the runtime, enable MCP, change a policy, add a driver jar, or write a completion file
   unless the user asked.
8. **Ctrl-C is a stop, not a failure.** Exit 6 `CANCELLED` means the user stopped it: do not retry on your own.

## Common commands

| Task | Command |
|---|---|
| State of the install | `dbview status --json` (app, runtime, skill, data folder) |
| Every command and flag | `dbview commands --json` |
| List connections | `dbview connections list --json` (`--group <name>` for one group, `--group none` for ungrouped) |
| Test a connection | `dbview connections test <name> --json` |
| Databases / schemas | `dbview meta databases <name> --json`, `dbview meta schemas <name> --database <db> --json` |
| Tables | `dbview meta tables <name> --schema <schema> --json` |
| Find a table by name | `dbview meta search <name> <text> --json` |
| Columns, keys, indexes | `dbview meta table <name> <table> --schema <schema> --json` |
| CREATE statement | `dbview meta ddl <name> <table> --schema <schema> --json` |
| Views, functions, triggers | `dbview ddl objects <name> --kind function --json`, `dbview ddl definition <name> <object> --kind function --json` |
| Run a query | `dbview sql query <name> --sql 'SELECT ...' --json` |
| Page through rows | `dbview sql query <name> --sql '...' --page-no 2 --page-size 100 --json` |
| Count rows | `dbview sql count <name> --sql 'SELECT ...' --json` (`--mode auto --cap N`: exact up to N rows, then the planner's estimate; `precision` says which) |
| Query plan | `dbview sql explain <name> --sql 'SELECT ...' --json` |
| Check a write first | `dbview sql query <name> --sql '...' --dry-run --json` |
| Rows as INSERT / CSV / JSON text | `dbview data copy-as <name> --sql 'SELECT ...' --format insert` |
| Export a table or SELECT to a file | `dbview transfer export <name> --table T --format csv --out f.csv` (read-only; formats csv, tsv, json, jsonl, sql, markdown, xlsx) |
| Look at a file before loading it | `dbview transfer preview f.csv --connection <name> --table T` |
| Load a file into a table | `dbview transfer import <name> f.csv --table T --dry-run`, then `--allow-write --yes` |
| Follow or resume a transfer | `dbview tasks list`, `tasks get <id>`, `tasks log <id>`, `tasks resume <id>` |
| Row edits from a change file | `dbview data apply <name> --file changes.json --dry-run`, then `--yes` |
| Fill a table with test rows | `dbview data generate <name> --table T --rows N --seed S --dry-run`, then `--yes` |
| Schema change | `dbview ddl plan ...`, then `dbview ddl apply ... --fingerprint F --yes` |
| Compare two schemas | `dbview diff compare <source> <target> --json` (read-only); the migration: `dbview diff plan <source> <target> --sql` |
| Saved charts and dashboards | `dbview charts list --json`, `dbview charts run <chart> --json` (a read), `dbview charts export <dashboard> --file f.json` |
| Manual transaction | `dbview sql query <name> --manual ...`, then `dbview txn commit\|rollback <name>` |
| History / saved queries | `dbview history list --connection <name> --json`, `dbview queries list --json` |
| Ask a model | `dbview ai ask "question" --connection <name> --intent text_to_sql` |
| MCP server for agents | `dbview mcp status`, `mcp policy <name> read`, `mcp restart` |
| Desktop app | `dbview app status` (start, stop, restart only on request) |
| Driver jars (SQL Server, Oracle) | `dbview drivers list --json` |

Full shapes: [references/commands.md](references/commands.md).

## SQL flow

1. Find the connection with `connections list`, then look at structure with `meta tables` and `meta table`.
2. Run the query with `--json`. Each statement of a call is in `data.statements[]` with `columns`, `rows`,
   `rowCount`, `hasMore` (streamed mode) or `page.hasNext` (paged mode), and `durationMs`.
3. For more rows, do not raise `--limit` far. Use paging: the same SQL with `--page-no` 2, 3 ... while
   `page.hasNext` is true. Paging works on one SELECT.
4. Several statements in one call: `data.statements[]` has one entry per statement; `--result-set <n>` keeps just
   one. A failing statement still returns the earlier results in `data` next to the `error`.
5. Pass long SQL with `--file -` and standard input instead of one long `--sql` argument.
6. A statement that needed approval and ran shows `verdict: allow` and `approved: true`; one that was refused keeps
   `verdict: needs-approval` and `executed: false`.

## Change flow (only when the user asked for the change)

1. Rows: write the change file, run `data apply --dry-run` and read the SQL and the row counts, show the user,
   then `--yes`. A change that would touch more than one row is refused; `old` values protect against lost updates.
2. Schema: `ddl plan` prints statements and risks and changes nothing. `ddl apply ... --fingerprint <from plan> --yes`
   runs exactly the plan that was reviewed. PostgreSQL and SQLite roll back on failure; MySQL and MariaDB do not
   (the report says which steps ran).
3. Transactions need the runtime (`dbview runtime start`). End every `--manual` transaction with `txn commit` or
   `txn rollback`; they time out and roll back on their own, but do not rely on that.

## Transfer flow (files in and out)

1. `transfer export` only reads. It writes `--out` (refuses to replace a file without `--overwrite`) and returns a task
   with `result.rows`, `result.bytes`, `result.sha256`.
2. Loading is a write: `transfer preview` shows the detected delimiter, encoding, header and column types;
   `transfer import ... --dry-run` converts everything and writes nothing (read `result.casts[].failed`); only then,
   with the user's word, `--allow-write --yes`. A read-only connection refuses it. `--create` makes a new table
   (it must not exist). A `.sql` file is run as a script (`transfer run-file`, same approval rules).
3. A long transfer is a task: `tasks get <id>` shows state and progress, `tasks log <id>` the log, `tasks cancel <id>`
   stops it, `tasks resume <id>` continues a stopped one. Cancel or resume only tasks you started.
4. SQL Server and Oracle answer `NOT_SUPPORTED` for transfers that write SQL.

## Compare and charts

1. `diff compare <source> <target>` lists what differs, from the source towards the target: `items[]` with `status`
   (`added` = only in the source, `removed` = only in the target, `changed`), `changes[]` per table, and `counts`.
   It only reads. `identical: true` means nothing differs. The two sides may be two schemas of one connection
   (`--source-schema`, `--target-schema`) or two connections of the same kind; PostgreSQL against MySQL is `NOT_SUPPORTED`.
2. `diff plan` turns the difference into statements (the same planner as `ddl plan`: risks, the Guard's verdict,
   a `fingerprint`). `--sql` prints just the script. **`diff` never runs the script.** Show it to the user; running it is a
   schema change (`transfer run-file <target> migrate.sql --allow-write --yes`, or `ddl apply`) that only the user decides.
3. `charts list` shows saved charts and dashboards. `charts run <chart>` runs a chart's query as a read through the Guard,
   on a read-only session with the chart's own row and time caps (`--param name=value`, `--cached`, `--limit`).
   A chart that would write is refused. `charts export <dashboard> --file f.json` writes the definitions: connections
   by name, never a password. Do not create or edit charts: that is done in the app.

## Connection flow

1. Test unsaved settings before saving: `printf '%s' "$PW" | dbview connections test --type postgres --host H --database D --user U --password-stdin --json`.
2. Save with `connections create --name N ... --password-stdin`. New connections are `read-only`. Do not raise the mode
   yourself; if the user wants writes, they decide.
3. A connection file moves connections between machines without passwords: `connections export --file f.json`,
   `connections import --file f.json --dry-run`.

## References

| Need | File |
|---|---|
| Every command and flag | [references/commands.md](references/commands.md) |
| Envelope, fields, exit codes, error codes | [references/json-output.md](references/json-output.md) |
| Read-only, approvals, secrets | [references/safety.md](references/safety.md) |
| Things that go wrong | [references/troubleshooting.md](references/troubleshooting.md) |
| Worked examples (diff, charts, transfer) | [references/examples.md](references/examples.md) |
