# Safety

## What DBView enforces

Every statement goes through the Guard, in the CLI exactly as in the app:

- Reads (SELECT, WITH ... SELECT, EXPLAIN, VALUES) run on any connection.
- Writes, schema changes and admin statements are **blocked** on a `read-only` connection (`READONLY_BLOCKED`, exit 4).
- On `ask` and `full` connections the CLI still needs `--allow-write --yes` for anything that is not a read
  (`NEEDS_APPROVAL`, exit 4). `--allow-write` alone, or `--yes` alone, is not enough.
- A call with several statements is judged as a whole: nothing runs if one statement is blocked.
- A read-only connection is also read-only on the database session where the server supports it.

## What you must do

- Start with the connection's `mode` (`connections get`). Assume `read-only`.
- Use `sql query --dry-run` for any statement you did not write as a plain SELECT. It shows `kind`, `verdict`, `reason`.
- Do not change a connection's mode to get a statement through. Mode changes are the user's decision.
- Do not split a blocked statement into smaller ones, wrap it in a function, or move it to another connection.
- `connections create/update/delete`, `connections import` and `queries delete` change the user's setup. Do them only
  on request. Imported or updated connections that can write need `--yes` from the user.
- `data apply`, `data generate`, `ddl apply`, a `--manual` transaction, `transfer import` and `transfer run-file` are writes: same rules as
  `sql query --allow-write`. Plan first (`--dry-run`, `ddl plan`), show the user, and use `--yes` only on their word.
  `ddl apply --fingerprint` runs exactly the plan the user saw.
- `transfer export` reads only but writes a file: use only the `--out` path you were given, and `--overwrite` only a file
  you made. `tasks cancel` and `tasks resume` act on the user's tasks: only on request (resume of an import writes data).
- `diff plan` prints SQL and never runs it. Do not run a migration script you printed unless the user asked for that change.
- `charts run` is a read; creating or editing charts is the user's work in the app.
- A transaction opened with `--manual` holds locks until `txn commit` or `txn rollback`. Close what you opened.
- Setup commands are the user's: `app start|stop|restart`, `runtime start|stop`, `mcp enable|disable|restart|policy`,
  `approvals approve`, `drivers upload|download|delete`, `settings set proxy.*`, `completions --install`, `skill install`. Never run them on
  your own. `approvals approve` is the user approving an agent's write; do not approve your own requests.
- A driver jar is code that DBView loads. Only the user decides which jar goes in.
- Never run `--yes` because a previous command said it was needed: that message is a question for the user.

## Secrets

- Passwords live in the system keychain. They never appear in `--json`, in `logs`, or in the CLI log.
- Pass passwords on standard input (`--password-stdin`). `--password` shows up in the process list and shell history.
- Never put a secret in a command line (it shows in the process list and shell history): use `--password-stdin`,
  `--tunnel-password-stdin`, `--key-stdin` or `--key-env`.
- `mcp config --transport http` and `mcp enable` print the MCP token: do not echo it into a file or a message. The
  stdio form (`mcp config`, the default) has no token.
- Do not echo environment variables that hold passwords. Do not write a password into a file you create.
- A connection export has no passwords. After importing, the user sets them (`connections update <name> --password-stdin`).

## Limits

- Row cap per statement (`--limit`, default 1000, at most 100000) and page cap (10000 rows).
- Cells longer than 64 KB are cut; `truncatedCells` counts them.
- `--timeout` stops a statement on the server. Ctrl-C does the same.
