# Wave 3 CLI audit (agent `w3-cli`)

Date: 2026-12-02. Audit only: no code outside this file, the matrix row C06 and `the local reference folder (not published)/parity-evidence/w3-cli/` was changed. Both sides were run against the same PostgreSQL 18.7 (`w3_cli`: customers 50 rows, orders 200 with a foreign key and an index, `big` 300000 rows, a type table, a view), MySQL 8.0, MariaDB 11.8 and a SQLite file. DBView is this tree (`backend/bin/dbview-w3cli`, contract 1, skill 0.2.0). Raw captures: `the local reference folder (not published)/parity-evidence/w3-cli/` (`<name>.d.*` DBView, `<name>.r.*` reference; `.out`, `.err`, `.code`).

## 1. How the reference side was run

| Item | Detail |
|---|---|
| CLI | 0.2.1 from the project's installer (checksum verified), `LC_ALL=C`, throwaway `HOME`, no PATH or rc edit. Binary SHA-256 `f99e450c...ed776`, same as round 1. |
| Server | `the reference app:5.3.0` as `ref-w3-cli` with the entrypoint overridden: `-Dthe reference app.runtime.mode=cli -Dthe reference app.cli.runtime.edition=pro -Dserver.address=127.0.0.1 -Dserver.port=10825`, `the reference app_CLI_RUNTIME_TOKEN`, key file mounted read-only, own volume. Sidecar `ref-w3-cli-sock` (alpine + socat on `--network container:ref-w3-cli`, 10826 to 127.0.0.1:10825) published on host 127.0.0.1:10835. Do not add `-Dthe reference app.network.status=OFFLINE` (the runtime then says edition `local` and the CLI refuses it). A stand-in `sleep` plus `runtime-pro.json` in the throwaway home (`the local reference folder (not published)/parity-evidence/w3-cli/mkstate.sh`) makes the CLI accept the runtime; the state file goes stale when the stand-in dies, and the first request after start can fail with `runtime_client_http_error` (warm it with one call). `--edition pro` is a per-subcommand flag. Datasources need `--url jdbc:...` with host `host.docker.internal`. |
| DBView | `DBVIEW_HOME` in the scratchpad; for runtime, MCP and manual-transaction runs a copy under `/tmp/w3dv` because the control-socket path limit is 100 characters. `TZ=UTC`. |
| Not run on the reference | `login`, `logout`, `start`, `stop`, `restart`, `update`, `mcp enable` (they open or start the desktop app, or change the CLI itself; round 1 recorded their error and dry-run shapes). |
| Cleanup | All CLI connections deleted through the CLI; keychain holds only the 5 entries that existed before (`connection/01a2335c...`, `connection/01a234c9...`, `handoff-own-encryption-key`, `mcp/cc8df2472ee1`, one named like the user). `ref-w3-cli*` containers and volume removed; `w3_cli` dropped on PG, MySQL, MariaDB; runtime stopped; stand-in killed. |

**Process note (my mistake):** `dbview app start` was run once without `DBVIEW_APP`; it launched the real `backend/bin/dbview-app` (pid 72434) for about 10 seconds before `app stop`. I saw no window and took no screenshot, but a window may have appeared briefly. Logged in `~/.claude-failures/dbview.md`. Every later `app` run used a fake script.

## 2. Verdicts per command

Legend: Match (same job, same inputs, same facts), Close (same job, DBView differs on purpose or adds fields), Different, Missing, DBView-only. "Run" means both sides ran unless noted.

### Reference commands

| Reference | DBView | Verdict | Evidence and notes |
|---|---|---|---|
| `version`, `-v`, `--json` | same | Match | `a01_*`; DBView adds contract number |
| `status` | `status` | Close | `a02_*`; reference per edition (app, runtime, MCP); DBView one block plus skills, runtime, app |
| `login`, `logout` | none | Missing | out of scope (no account); decision C14 |
| `start`, `stop`, `restart` | `app start/stop/restart/status` | Close | reference not run (needs the desktop app); DBView run with a fake app: lifecycle works, see bug B1 |
| `update`, `install`, `uninstall` | `scripts/install-cli.sh` | Missing | out of scope (C13); reference dry runs `u6`, `u7` show `paths_affected`, `risk`, `confirmation_required` |
| `completions` | `completions <shell>`, `--install`, `--print-path` | Close | shell is an argument, `$SHELL` default, PowerShell added; bash and zsh scripts pass `bash -n`/`zsh -n`; `--install` asks `[y/N]`, `--json` needs `--yes`, writes only `~/.zfunc/_dbview`, never a profile; `cm*` |
| `logs install` | `logs [cli\|app]` | Different | reference reads an install log (error if none, `u8`); DBView reads its own logs |
| `skill install/uninstall/update` | same + `status`, `--dir` | Close | `sk*`; both write a skill folder; DBView refuses edited folders (`CONFLICT`), `--force --yes` backs up; install twice is `unchanged` |
| `mcp status` | `mcp status` | Close | `mc1`; fields differ (reference: edition, token state, URL) |
| `mcp enable/disable` | `mcp enable/disable` | Close | not run on the reference (needs the app); DBView `enable` not run here (writes a keychain entry) |
| `mcp restart` | `mcp restart` | Close | `mc6`: reference returns the status block; DBView `CONFLICT` exit 1 when MCP is off |
| `mcp tools` | `mcp tools` | Close | `mc2`: reference fails `mcp_token_missing` until enabled; DBView lists 10 tools with schemas at once |
| `mcp config` | `mcp config` | Close | `mc3`: DBView prints `.mcp.json` text and the `claude mcp add` line; reference needs a token |
| `mcp call --dry-run` | same | Close | `mc4`: reference returns `risk{level,action}`, `paths_affected`, `confirmation_required`, `next_action_command`; DBView `access`, `arguments`, `missingArguments` (no risk level) |
| `runtime status/start/stop` | same | Match | round 1 plus `r02`, `r03`; both idempotent |
| `db datasources` | `connections list` | Close | `b01`; DBView array plus `meta.page`; reference wraps `items,pageNo,pageSize,total` |
| `db datasource` | `connections get` | Close | `b02`; DBView shows mode, TLS, user, hasPassword; reference hides user and URL |
| `db connection-test` | `connections test` | Close | `b03`; DBView steps and server version |
| `db datasource-create` | `connections create` | Close | `h01`-`h06`; DBView refuses duplicates (`CONFLICT`), unknown types, and a password in a URL; modes and `--dry-run` |
| `db datasource-update` | `connections update` | Close | `h07`-`h12`; mode to `full` needs `--yes`; `--group` unusable, see G2 |
| `db datasource-delete` | `connections delete` | Match | `--yes` needed on both; DBView exit 4, `--dry-run` |
| `db databases` | `meta databases` | Match | `c01` same nine databases |
| `db schemas` | `meta schemas` | Match | `c02`; DBView adds `system`; MySQL: DBView lists the database, reference an empty list (`f08`) |
| `db tables` | `meta tables` | Match | `c03`; same four tables, same paging (`pageNo/pageSize/total` vs `meta.page`) |
| `db table` | `meta table` | Match, DBView better | `c04`, `c05`, `f06`: round-1 gap CLI-30 is closed; DBView returns indexes (with method), foreign keys (target and actions), uniques, checks, comment, auto-increment, owner, engine, sizes; the reference lists FK and index names only |
| `sql query` | `sql query` | Close | see section 3 |
| (none) | `sql query --manual`, `txn *` | DBView-only | run, see section 4 |

### DBView-only commands (run on DBView, no reference peer)

| Command | Verdict | Run result |
|---|---|---|
| `connections import/export` | DBView-only, works | export has no passwords; import needs `--yes` for full-mode rows, skips existing names, bad file is exit 2 (`i*`, `h14`) |
| `types`, `settings get/set/unset`, `history list`, `queries save/list/get/delete` | works | validation and exit codes good (`j*`); same-name queries in two scopes need the id to get or delete |
| `sql count`, `sql explain`, `sql format` | works | `explain --analyze` on a write is blocked on read-only and needs `--allow-write --yes` on `full` (`ex*`) |
| `ddl plan/apply/table/types/objects/definition` | works | PG, MySQL, MariaDB, SQLite create/alter/drop/view/routine; plan prints exact SQL, risk notes, fingerprint; stale fingerprint is `CONFLICT`; read-only `READONLY_BLOCKED`; dependent drop fails with a clear error (`l*`, `m*`, `n*`) |
| `data apply` | works | dry run shows SQL and match counts; needs `--yes`; stale `old` value is `CONFLICT`; a failing change rolls back the whole file; a typo in the file is exit 2; read-only blocked (`o*`, `p*`) |
| `data copy-as` | works | insert, update, delete, in, csv, tsv, json, markdown, values all correct (`q_*`) |
| `txn commit/rollback/status/savepoint/list`, `sql query --manual` | works | needs the runtime (`NOT_SUPPORTED` with hint otherwise); rollback leaves data unchanged; commit persists; stop of the runtime rolls back; aborted state shown (`r*`, `s*`) |
| `transfer export` | works | csv, json, sql with DDL, xlsx, 300000 rows in about 2 s; refuses an existing file, refuses writes, bad format exit 2; cross-process `tasks cancel` stopped a 70 MB export and removed the file (`t*`, `y*`) |
| `transfer import`, `transfer preview` | works | dry run, `--create`, `--bulk` (COPY, 300000 rows), `--on-error skip` with a rejects file, read-only refusal, approval (`u01`, `v*`) |
| `transfer run-file` | works | stops at the first failure, `--on-error continue`, `--transaction`, approval, read-only (`w*`) |
| `tasks list/get/log/cancel/resume` | works | filters, log, `resume` of a finished task is `CONFLICT`; resume of an unapproved run-file needs approval again (`x*`, `y01`) |
| `diff compare/plan` | works | PG schema against PG schema: added/changed items, a migration script with `--sql`; PG against MySQL is `NOT_SUPPORTED` (`z*`) |
| `app status/start/stop/restart` | works with caveats | see B1 |
| `drivers list/download --dry-run/upload/delete` | works with caveats | argument and name validation good (`dr*`); see B6 |
| `approvals list/approve`, `mcp policy`, `mcp serve --stdio` | works | real MCP session over stdio (`mcpdrv.py`): policy `read` allows SELECT and refuses DELETE, a connection with policy none is refused, `write-with-approval` returns an `approvalId`, `approvals approve --yes` then the same call with the id runs it, a second approve is `CONFLICT` |
| `skill status`, `commands` | works | `commands --json` lists 93 commands and flags, every one has an Example; see G12 |
| `ai providers list/add/test/delete`, `ai ask` | error paths only | no provider or key was configured; missing env var and unknown provider give clear errors |
| `charts list/run/export` | error paths only | no saved charts exist; `charts run nope` is `NOT_FOUND` |
| `meta ddl`, `meta search`, `txn release`, `txn rollback-to`, `charts run/export` with data, `ai ask` with a provider, `drivers upload/delete` of a real jar, `mcp enable/disable`, `mcp serve --http`, `runtime start --foreground` | not run | see section 7 |

### Tally

Reference commands (36 in the table above): Match 9, Close 17, Different 2 (`logs`, and the install log idea), Missing 5 (login, logout, install, uninstall, update; all out of scope by decision), Close-not-run-on-reference 3 (start, stop, restart). DBView-only commands: about 57 of the 93, 49 run with real effect, 8 only on error paths or not run.

## 3. `sql query` pairs

| Case | Verdict | Finding |
|---|---|---|
| select, 3 rows (`d01`) | Close | reference: every value a string, first column `sqlResult.rowNumber : no message.` (an untranslated key), columns typed `SERIAL`, `TEXT`; DBView typed JSON values, decimals as strings, source table and schema per column |
| `--page-no 2 --page-size 5` (`d02`) | Match | same rows 6 to 10, both say another page exists; DBView adds `page{no,size,hasNext,firstRow}` |
| page past the end, page size 0 or above 1000 (`d13`-`d15`) | Close | reference clamps to 100 or 1000; DBView page size 0 means everything, 5000 accepted |
| several statements (`d03`, `d11`) | Close | reference returns only the first result set; `--result-set-id 2` gives the second; DBView returns all, `--result-set 2` filters |
| `--no-row-number` (`d12`) | Match | |
| 12 PG types, NULLs (`d04`) | Close | reference all strings; DBView typed |
| syntax error, missing table (`d05`, `d06`, `f02`) | Close, DBView better | reference exit 1 "no message" for all; DBView `NOT_FOUND` exit 5 with the server text; on a read-only connection a typo like `selec 1` is refused locally and the server text is not shown (by design, exit 1 `SYNTAX_ERROR`) |
| empty SQL, comment-only SQL (`d07`, `d16`, `d17`) | Close | reference exit 1 or 2 (a leading `--` is taken as a flag); DBView exit 2 and runs a comment-first statement |
| `show`, `with`, `explain` (`d18`-`d20`) | Match | same rows |
| 300000-row table (`d09`) | Close | reference 100 rows plus `hasNextPage`; DBView 1000 rows plus `hasMore` |
| 3 MB cell (`e04`) | Close | reference `[text] 2.86 MB`; DBView first 64 KiB and `truncatedCells: 1` |
| write on a default connection (`d08`) | DBView safer | reference ran `create table zz`; DBView `READONLY_BLOCKED` exit 4; on a `full` connection exit 4 `NEEDS_APPROVAL` until `--allow-write --yes` |
| `--timeout 2s` on `pg_sleep(30)` (`ex`) | DBView-only | `TIMEOUT` after 2.1 s |
| Ctrl-C during `pg_sleep(40)` | DBView better | DBView exit 6 `CANCELLED` after 4.1 s; reference dies by the signal (exit -2) and the statement keeps running on the server (still active afterwards) |
| piping (`\| head`) | Match | no error, exit 0 for both |
| MySQL, MariaDB, SQLite | Close | same facts as PG; `select version()` shows MariaDB 11.8.10; SQLite source schema `main` |
| `--data-source-id`, `--result-set-id` | Missing | DBView says `unknown flag`; see G9 |

## 4. Suite results

- `scripts/cli-smoke.sh` (run with `DBVIEW_BIN` set to my build, `DBVIEW_TEST_PG` = the Makefile `appdb` value): **179 steps, 0 failed**. Not exercised beyond `--help` and an unknown-flag check: `ai ask`, `ai providers add/delete/test`, `approvals approve/reject`, `charts *`, `data apply/copy-as`, `ddl *`, `diff *`, `mcp disable/enable/serve`, `runtime *`, `tasks resume`, all `txn *`. I ran those by hand above.
- `go test -race -count=1 ./tests/cli` with the Makefile `TEST_ENV` (PG, MySQL, MariaDB `appdb`): **ok, 88 top-level tests passed, 0 failed, 0 skipped**, 25 s.

## 5. Ranked gaps and bugs

Severity: blocker, major, minor. None is a blocker.

| # | Sev | Item | Expected | Actual | Likely file | Fixed |
|---|---|---|---|---|---|---|
| 1 | major | B1 `app start` leak | after a start timeout the app is stopped or still tracked | the child process is left running; `app status` says "not running" and `app stop` does not kill it | `backend/internal/cli/appctl*.go` | Fixed (`fix-cli`): a start timeout kills the app and its helpers (process group) and drops the record; `app stop` kills the group. Tests `TestAppStartTimeoutKillsTheAppAndItsHelpers`. |
| 2 | major | G2 `--group` has no way to be used | a group can be made or listed from the CLI | `connections update --group G1` and `list --group G1` answer `NOT_FOUND`; the hint says run `dbview connections groups`, which does not exist | `backend/internal/cli/connections*.go` | Fixed: `connections groups list/create/rename/delete`; `--group` takes name or id; hint names the new command. Test `TestConnectionsGroupsCommands`. |
| 3 | major | B3 export of a failing SELECT | the real error | `transfer export --sql "select * from nope"` answers `INVALID_ARGUMENT` "The statement returns no rows to export."; `--table nope` correctly says `NOT_FOUND` | `backend/core/transfer/export.go` | Fixed: the server's own error comes back (`NOT_FOUND` here); an empty result writes the header and warns. Tests `TestTransferExportOfAFailingSelect*`. |
| 4 | minor | B4 wrong code for "already exists" | `CONFLICT` like `ddl apply` | `transfer run-file` reports `relation "w3_rf" already exists` as `SYNTAX_ERROR` | `backend/core/transfer/runfile.go` error mapping | Fixed in the drivers (PG, MySQL, MariaDB, SQLite map "already exists" to `CONFLICT`). Tests `TestRunFileAlreadyExistsIsConflict*`. |
| 5 | minor | B5 manual transaction entry | `verdict: allow`, `approved: true`, `transaction.manual: true` | `sql query --manual ... --allow-write --yes` leaves `verdict: needs-approval`, no `approved`, and `transaction.manual:false` while `open:true` | `backend/core/txn`, `internal/cli/sql.go` | Fixed: `verdict: allow`, `approved: true`, `transaction.manual: true` (the runtime wire dropped `approved`). Test `TestManualTransactionAcrossCommands`. |
| 6 | minor | B6 drivers folder ignores `DBVIEW_HOME` | a throwaway home isolates everything | `drivers list` shows `~/.dbview/drivers`; only `DBVIEW_DRIVERS_DIR` changes it, so `drivers upload/delete` under a test home touch the real home | `backend/driver/jdbc/driverfiles.go` | Fixed: drivers folder is `<DBVIEW_HOME>/drivers`; the old folder is read as a fallback and `drivers list` says so. Test `TestDriversFolderFollowsDBVIEWHome`. |
| 7 | minor | G7 `connections list` | DATABASE column cut to a sane width; `position` meaningful | a SQLite path makes every row very wide; `position` is 0 for all connections | `internal/cli` table renderer, `core/conn` | Fixed: DATABASE cell cut to 32 characters (end kept) in the table; JSON whole; `position` is the real place in the group (store). Test `TestConnectionsListCutsLongDatabaseAndNumbersPositions`. |
| 8 | minor | G8 `--gzip` | name ends in `.gz` or the help says it does not | `--out o.xlsx --gzip` writes a gzip file named `o.xlsx`; the help example gzips an xlsx | `core/transfer/export.go`, `internal/cli/transfer.go` | Fixed: `--gzip` adds `.gz`, refuses xlsx, help example now csv. Test `TestExportGzipNamesTheFile`. |
| 9 | minor | G9 familiar flag shapes | accept `--data-source-id`, `--result-set-id` as hidden aliases | `unknown flag` (documented difference: connection is an argument, `--result-set`) | `internal/cli/sql.go` | Fixed: hidden `--data-source-id` (any command with a connection argument) and `--result-set-id`. Test `TestHiddenReferenceFlagAliases`. |
| 10 | minor | G10 `ddl plan` help | lists the JSON fields | the error says "check the field names against `ddl plan --help`" but the help has none; users must run `ddl table` to learn them | `internal/cli/ddl.go` | Fixed: `ddl plan --help` lists every field; test compares it with the ddl types. `TestDDLPlanHelpListsTheSpecFields`. |
| 11 | minor | G11 `import --create` | a key when the file has an `id` column, or a warning | creates a table with no primary key, so the default `--policy error` does not stop a second import of the same file (rows doubled, `v05`) | `core/transfer/import.go`, `loader.go` | Fixed: `--create` makes a primary key (integer id column or `--key`), otherwise warns; the same file into a keyless table is `CONFLICT` unless `--allow-duplicates`. Test `TestImportCreateKeysAndRefusesTheSameFileAgain`. |
| 12 | minor | G12 agent docs | the skill covers every agent-usable command; the smoke script runs ddl, data, txn | `skill/dbview` has no `diff` and no `charts`; the smoke script only runs `--help` on 30 commands | `skill/dbview/references/commands.md`, `scripts/cli-smoke.sh` | Fixed: skill 0.3.0 has `diff`, `charts` and `references/examples.md`; the smoke script now runs ddl, data, diff, charts, groups, approvals and txn on SQLite and PG (306 steps). Test `TestSkillCoversEveryCommandGroup`. |
| 13 | minor | G13 `runtime start` with a long home | check the path before it spawns | it starts, then fails "stopped right after it started" (socket path over 100 characters); the message is clear but late | `backend/runtime`, `internal/cli/runtime*.go` | Fixed: the socket path is checked before anything is spawned. Test `TestRuntimeStartWithALongHomeFailsBeforeSpawning`. |
| 14 | minor | G14 `runtime stop` | warn when it rolls back an open manual transaction | silent in the output (design says logged) | `backend/runtime` | Fixed: `runtime stop` lists open manual transactions, says it rolls them back and needs `--yes`. Test `TestRuntimeStopWithAnOpenManualTransactionNeedsYes`. |
| 15 | minor | G15 cosmetic help and types | no stray text | `sql query --help` shows `--manual dbview txn commit` (backticks in a flag description become the argument name) and a doubled "(default ... ) (default 1000)"; PG `void` column type `oid:2278`; SQLite aggregate column has an empty type | `internal/cli/sql.go`, `driver/pg`, `driver/sqlite` | Fixed: no stray backticks or doubled defaults in flag help (also ai, connections, diff, mcp); PG `void`; SQLite `expression`. Tests `TestSQLQueryHelpAndColumnTypes`, `TestPostgresVoidColumnHasAName`. |
| 16 | minor | `mcp call --dry-run`, `mcp restart` | include risk level, confirmation need, paths; `restart` on a disabled endpoint reports status | no `risk`; `restart` is `CONFLICT` | `backend/mcp`, `internal/cli/mcp*.go` | Fixed: `mcp call --dry-run` has `risk {level, action}` and `confirmationRequired`; `mcp restart` on an off endpoint is a status with a note. Tests in `tests/runtime/cli_mcp_restart_test.go`. |
| 17 | minor | `transfer export --format sql`/`copy-as insert` | schema-qualified table when it is not the default | `copy-as insert` writes `"customers"` without the schema | `core/dataedit` copy | Not fixed (not in the fix list; `core/dataedit` copy). |

### Bug reproductions

- **B1 (`app start` leak).** `DBVIEW_HOME=/tmp/x DBVIEW_APP=<script that prints one line and runs sleep 600> dbview app start --json` ends in `TIMEOUT` after 30 s ("did not report that it started"). `ps` still shows `sleep 600`; `dbview app status` prints "The app is not running" and `dbview app stop` does not touch the process. Two leaked processes had to be killed by hand. (A script that logs `msg=started` into `<home>/logs/dbview.log` is accepted; my fake printed to stdout, which the real app does not do, so the timeout itself is not the bug; the orphan is.)
- **G2.** `dbview connections update w3tmp --group G1` then `dbview connections list --group G1`: both `NOT_FOUND "No group is called G1"`; `dbview connections groups` is an unknown command.
- **B3.** `dbview transfer export <pg> --sql "select * from nope_table" --format csv --out x.csv --json` returns `INVALID_ARGUMENT` "The statement returns no rows to export."; the same with `--table nope_table` returns `NOT_FOUND`.
- **B4.** Run a SQL file that begins with `create table t(...)` twice (`transfer run-file <c> f.sql --allow-write --yes --on-error continue`): the error entry for statement 1 has `code: SYNTAX_ERROR`.
- **B5.** `dbview runtime start`, then `dbview sql query <full-mode pg> --manual --sql "update ..." --allow-write --yes --json`: the statement entry says `verdict: needs-approval` with no `approved`, and `transaction.manual` is `false` although `open` is `true`.
- **B6.** `DBVIEW_HOME=/tmp/x dbview drivers list` prints `folder: <real home>/.dbview/drivers`.

## 6. Agent-facing use

- Skill: reference skill is 134 lines plus 8 references (editions, login, install, error codes); DBView's is 135 lines plus 4 references, version 0.2.0, covers ddl, data, txn, transfer, tasks, mcp, approvals and the safety rules; it is embedded and installs cleanly into a throwaway home. It lacks `diff` and `charts` (G12).
- `commands --json`: 93 commands with flags, every one has an Example (reference has no such tree).
- MCP: 10 tools; tool names differ from the reference (`list_connections`, `run_query`, `describe_table` against `list_all_datasources`, `execute_sql`). Behaviour over stdio is stricter than the reference: per-connection agent policy, writes need a user approval by id.
- JSON: DBView compact when piped, indented on a terminal; reference always compact. Error envelope on stdout (DBView) against stderr (reference).

## 7. Not run

`login`, `logout`, `start`, `stop`, `restart`, `update`, `install`, `uninstall` and `mcp enable/tools` with a token on the reference side (need its desktop app); DBView `mcp enable/disable`, `mcp serve --http`, `runtime start --foreground`; `ai ask` and `ai providers test` with a real provider; `charts run/export` with data (no charts were created); `meta ddl`, `meta search`, `txn rollback-to`, `txn release`; `drivers upload/delete` of a real jar (they would write to the real home, B6); real `dbview-app` lifecycle; SQL Server and Oracle through the bridge; Windows and PowerShell paths; MySQL/MariaDB `data apply`, `transfer import` and `diff` (PG and SQLite only; `ddl` on all four).

## 8. Matrix

C06 (meta commands) set to Passing: databases, schemas, tables and table detail ran on both sides and agree on every fact the reference returns; DBView adds more. The counts line was updated (Passing 15, Open 3). No other row was changed: C01, C08, C12 are Close or Different, C02 has no reference run.

## 9. Fixes (`fix-cli`, wave 3)

Rows 1 to 16 of the ranked table are fixed, each with a test that fails without the fix (see the Fixed column and `_plan_docs/agents/w3-fix-cli.md`). Found on the way: a SQLite table with a column that has no declared type made `diff compare` and `diff plan` fail ("has no type"); fixed in `core/ddl/inspect_sqlite.go` (such a column reads as BLOB, which is the same affinity). Row 17 is not fixed.
