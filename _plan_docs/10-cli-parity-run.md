# CLI parity run (command by command)

**Update 2026-12-02:** the side-by-side behaviour run is done; its results are in `parity-runs/cli.md`. The text below is the earlier read-from-source comparison.

Date: 2026-12-02. Compares `dbview` with the reference CLI (rows C01 to C16 in `04-parity-matrix.md`). The reference side was read from its source and its own help text; it was not run, because it drives a desktop app that is not installed here. So the rows stay **Built**, not Passing. Our side was run (tests in `backend/tests/cli`, 49 test functions (plus subtests), goldens in `testdata/`).

Legend: **same** = same job and same inputs; **ours+** = ours does more; **differs** = same job, different shape on purpose; **missing** = not built; **out** = out of scope (`04` rows C13 to C15).

## 1. Commands

| Reference command | Ours | Result |
|---|---|---|
| `-v`, `--version` (`--json`) | `-v`, `--version`, `version` | same |
| `version` | `version` (version, contract, OS, arch, Go) | same |
| `status` | `status` (summary, version, data folder, skills, runtime state) | ours+: one-line `summary`, skill and runtime state; it has no editions to list |
| `login`, `logout` | none | out (no account) |
| `start`, `stop`, `restart` (the app) | `app start/stop/restart` | missing (C02, Designed); the app has no launcher command yet |
| `update`, `install`, `uninstall` (the CLI or the app) | `scripts/install-cli.sh`, `scripts/install-cli.ps1` | out for self-update (no update check in v1); the install scripts verify a SHA-256 checksum, have no built-in download address, and accept a local archive with `--from` |
| `completions [--shell s] [--install]` | `completions bash\|zsh\|fish\|powershell` | differs: the shell is an argument (default: `$SHELL`), PowerShell is added, `--install` is not built on purpose (the user pipes the script) |
| `logs install [--follow]` | `logs [cli\|app] [-n N] [--follow]` | differs: ours reads the CLI log and the app log; there is no install log |
| `skill install\|uninstall\|update [--client] [--force] [--yes] [--dry-run]` | same, plus `skill status`, `--dir` | ours+: see section 5 |
| `runtime status\|start\|stop` | `runtime status\|start\|stop` (runtime-mcp agent) | same |
| `mcp status\|enable\|disable\|restart\|tools\|call\|config` | `mcp status\|enable\|disable\|tools\|call\|config\|policy\|serve` | `restart` is missing (`disable` then `enable`); ours+: `policy`, `serve` |
| `db datasources` | `connections list` | same job; `--page-no/--page-size` give `meta.page`; no `--refresh` (there is no cache) |
| `db datasource --data-source-id` | `connections get <name\|id>` | same |
| `db connection-test` (saved id, or temporary parameters) | `connections test [name\|id]` or `--type --host ...` or `--url` | ours+: steps (`connect`, `ping`, `server version`, tunnel stages), a URL form, `--password-stdin` |
| `db datasource-create` | `connections create` | ours+: `--url`, `--option`, `--tunnel-password-stdin`, `--dry-run`, mode and colour. Not taken: `--environment-id`, `--space-id`, `--storage-type`, `--service-name/type` (they are the reference app's own fields) |
| `db datasource-update` | `connections update` | ours+: `--unset-option`, `--clear-password`, `--dry-run`; a move to a writing mode needs `--yes` |
| `db datasource-delete --yes` | `connections delete --yes [--dry-run]` | same |
| `db databases` | `meta databases` | same |
| `db schemas` | `meta schemas` | same |
| `db tables` (paged) | `meta tables [--kind] [--search]` | ours+: views, sequences, name filter; `--page-no/--page-size` give `meta.page` |
| `db table` | `meta table <conn> <name>` | same |
| `sql query` | `sql query` | same, see section 3 |
| none | `meta ddl`, `meta search`, `sql count`, `sql explain`, `sql format`, `history list`, `queries *`, `settings *`, `types`, `connections import`, `connections export`, `approvals *`, `ai *` | ours+ |

Connections are addressed by name or id with a positional argument; the reference CLI uses `--data-source-id` everywhere. The reference `--edition` flag does not exist here.

## 2. Flags of `sql query`

| Reference | Ours |
|---|---|
| `--data-source-id` (required) | `<connection>` argument |
| `--database` (required) | `--database` (optional, the connection's own) |
| `--schema` | `--schema` |
| `--sql` | `--sql`, `--file` (`-` is standard input) |
| `--page-no` (1), `--page-size` (100) | `--page-no` (1), `--page-size` (setting `query.pageSize`, 200); paged mode runs one SELECT |
| `--result-set-id N` | `--result-set N` (also filters `--json`) |
| `--no-row-number` | `--no-row-number` |
| none | `--limit`, `--timeout`, `--format table\|csv\|json`, `--allow-write`, `--yes`, `--dry-run` |

## 3. Behaviour

| Topic | Reference CLI (read from source) | Ours (run) |
|---|---|---|
| Exit codes | 0, or 1 for every failure | 0 ok, 1 general, 2 bad arguments, 3 connection, 4 blocked or needs approval, 5 not found, 6 cancelled or timed out (table test in `housekeeping_test.go`) |
| JSON success | one document per outcome on stdout, fields per command | one envelope `{ok, data, meta{requestId, durationMs}}` |
| JSON error | printed on stderr; carries a code, hint, next action, retryable, risk | the same fields in the envelope on stdout (`error.code`, `message`, `detail`, `hint`, `nextAction`, `retryable`, `risk`); a failed command can still return `data` |
| Errors without `--json` | text on stderr | `error [CODE]: message` and `hint:` lines on stderr |
| Dry run | `install`, `uninstall`, `skill`, `mcp call`: an outcome with paths affected, risk level, whether confirmation is needed | `connections create/update/delete/import`, `queries save`, `skill *`, `sql query` (classifies each statement; no session, no history) |
| Confirmation | `--yes` for deletes, `--force` | `--yes`; without it exit 4, `NEEDS_APPROVAL`, `nextAction: confirm` |
| Paging | `--page-no` and `--page-size`; `--result-set-id` for several result sets | `statements[].page {no, size, hasNext, firstRow}`; a multi-statement input returns one entry per statement |
| Read-only | the reference CLI sends SQL to the app | the Guard refuses writes on read-only connections (`READONLY_BLOCKED`, exit 4); a CLI write needs `--allow-write --yes` and a connection mode that allows it |
| Cancel | not documented | Ctrl-C cancels the statement, exit 6, `CANCELLED`; recorded in history (`tests/cli/binary_test.go` sends SIGINT to the built binary) |
| Update notice | prints a notice on stderr | none |
| Logs | install log only | one line per command in `<data folder>/logs/cli.log` (no arguments, no SQL, no secrets), rotated at 1 MiB |
| Time zone | not stated | all output is UTC; the suite also runs with `TZ=Asia/Tokyo` |
| Modes | talks to the running app or a headless runtime | headless by default; attached when a runtime answers; `--headless` forces in-process (`attached_test.go` runs 16 commands both ways and compares) |
| Incompatible runtime | refused before data is sent (C16) | same, by the runtime client (runtime-mcp agent) |

## 4. Passwords

The reference CLI takes `--password` as a flag. We have `--password-stdin` and the keychain; `--password` exists for scripts and prints a warning. Tests check that no password reaches stdout, stderr or the log (`TestNoCommandPrintsAPasswordOrLogsIt`, and the PostgreSQL scenario). A password inside a `--url` is refused. Option keys that look like secrets (`password`, `passphrase`, `secret`) are refused.

## 5. Skill

| | Reference | Ours |
|---|---|---|
| Targets | `claude-code`, `codex`; no client means `./<name>` | `claude-code`, `codex`, or `--dir`; a client or `--dir` is required |
| Overwrite | `--force` and `--yes` | a folder without our manifest, a symlink or edited files is a CONFLICT; `--force --yes` moves it aside to a backup first |
| Update | `skill update` | replaces only an unmodified copy; reports `unchanged` when current |
| Check | none | `skill status` lists both clients (`not-installed`, `installed`, `outdated`, `modified`) |
| Bundle | shipped files | embedded in the binary; a test fails when the embedded copy differs from `skill/dbview` |

Tested against a temporary home for both clients (`skill_test.go`).

## 6. Not built, with reason

- `app start/stop/restart/status` (C02): needs the app's launcher; the runtime agent and the app own the lifecycle.
- `completions --install`: users add one line to the shell profile.
- `mcp restart`, install log: the reference app's own lifecycle.
- `connections update --group`: a connection has no group field yet.
- `drivers list/upload/download`: no driver files outside the Java bridge yet.
- The default release address of the install scripts: none is published; pass `--base-url` or `DBVIEW_RELEASE_URL`.
- Attached mode covers the calls in `runtime.Core`; ddl, search, count, explain, saved queries, settings and import/export run in the CLI process (same data folder).

## 7. What a side-by-side pass still has to do

Run both CLIs against the same server and compare: JSON field names for the same command, the page and result-set numbers for a multi-statement input, the row-number column, and the error hints. Then rows C04 to C07, C10 and C11 can move to Passing.
