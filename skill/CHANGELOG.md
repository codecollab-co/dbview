# Skill changelog

## 0.3.0

- Adds `diff` (compare, plan) and `charts` (list, run, export) with their rules: `diff` never runs the script it prints,
  charts are reads, do not create or edit them. New `references/examples.md`.
- Behaviour changes in the CLI the skill covers: `connections groups list|create|rename|delete`; `runtime stop` needs `--yes`
  when it would roll back an open manual transaction; `transfer export --gzip` adds `.gz`; `transfer import --create` makes a
  primary key (integer `id` column or `--key`), and a second load of the same file into a keyless table needs `--allow-duplicates`;
  `drivers` live in `<data folder>/drivers` (the old `~/.dbview/drivers` is read when the new folder has none).

## 0.2.0

- Covers the whole command tree: `ddl` (plan and apply schema changes), `data` (copy-as, apply), `txn` and `--manual`
  transactions, `meta` details, `ai`, `mcp` (restart, `call --dry-run`, policy), `runtime`, `approvals`, `app`, `drivers`,
  `completions --install`, `commands`.
- JSON is one compact line when stdout is not a terminal (`--pretty` indents, `--compact` forces one line).
- `sql query`: a statement that needed approval and ran shows `verdict: allow` and `approved: true`; columns carry
  `table`, `schema`, `sourceName`.
- `transfer` (export, preview, import, run-file) and `tasks` (list, get, log, cancel, resume); `sql count --mode auto|exact|estimate
  --cap N`; `connections list|update --group`.
- Safety rules for the new commands: setup commands (app, runtime, MCP, drivers, completions, skill) only on request,
  plan before apply, close transactions, no secret on a command line.

## 0.1.0

- First version: read-only default, approval rules, JSON envelope and exit codes, command reference for connections,
  meta, sql (query, count, explain, format), history, saved queries, settings and skill install.
  Tunnel and cloud sign-in settings (`--option`, `--tunnel-password-stdin`) and the runtime line of `status`.
