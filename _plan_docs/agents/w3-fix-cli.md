# w3-fix-cli: fixes for the CLI parity audit (wave 3)

Source: `_plan_docs/parity-runs/w3-cli.md` (ranked table, rows 1 to 16). Every fix has a test in `backend/tests/cli/w3_fix_test.go` (or the named file) that failed before the fix and passes after.

## Done

| # | Fix | Test |
|---|---|---|
| 1 | `app start` timeout kills the child's process group, drops the record, says it stopped it; `app stop` kills the group | `TestAppStartTimeoutKillsTheAppAndItsHelpers`, `TestAppStartErrors` |
| 2 | `connections groups list/create/rename/delete`; the "no such group" hint names the new command | `TestConnectionsGroupsCommands` |
| 3 | `transfer export --sql` of a failing SELECT returns the server error (PG reports it at the first `Next`); an empty result warns | `TestTransferExportOfAFailingSelectReportsTheServerError` (+ `OnPostgres`) |
| 4 | "already exists" is `CONFLICT` in PG, MySQL/MariaDB, SQLite | `TestRunFileAlreadyExistsIsConflict` (+ `OnPostgres`) |
| 5 | `--manual`: verdict allow, `approved: true`, `manual: true` (runtime wire was dropping `approved`) | `TestManualTransactionAcrossCommands` |
| 6 | drivers folder is `<DBVIEW_HOME>/drivers`, old `~/.dbview/drivers` is a read-only fallback with a note | `TestDriversFolderFollowsDBVIEWHome` |
| 7 | DATABASE cell cut to 32 chars in the table; `position` is the real place in the group (`ROW_NUMBER`) | `TestConnectionsListCutsLongDatabaseAndNumbersPositions` |
| 8 | `--gzip` appends `.gz`, refuses xlsx | `TestExportGzipNamesTheFile` |
| 9 | hidden `--data-source-id`, `--result-set-id` (not in `commands --json`) | `TestHiddenReferenceFlagAliases` |
| 10 | `ddl plan --help` lists every spec field | `TestDDLPlanHelpListsTheSpecFields` |
| 11 | `import --create`: primary key from `--key` or a unique integer `id`; warning otherwise; same file again into a keyless table is `CONFLICT` unless `--allow-duplicates` | `TestImportCreateKeysAndRefusesTheSameFileAgain` |
| 12 | skill 0.3.0: diff, charts, groups, `references/examples.md`; bundle regenerated | `TestSkillCoversEveryCommandGroup` |
| 13 | `runtime start` checks the socket path before spawning; `runtime stop` needs `--yes` when manual transactions are open and lists them | `TestRuntimeStartWithALongHomeFailsBeforeSpawning`, `TestRuntimeStopWithAnOpenManualTransactionNeedsYes` |
| 14 | `mcp call --dry-run` has `risk` and `confirmationRequired`; `mcp restart` with MCP off is a status, exit 0 | `tests/runtime/cli_mcp_restart_test.go` |
| 15 | flag help without stray backticks / doubled defaults; PG `void` / `unknown` / `record` names; SQLite `expression` | `TestSQLQueryHelpAndColumnTypes`, `TestPostgresVoidColumnHasAName` |

Also:
- `scripts/cli-smoke.sh` now RUNS groups, ddl (create, alter, view, drop), data apply (dry run, stale old value), copy-as, diff compare/plan, approvals via `mcp call`, charts (rows written into app.db as the app would) and, with `SMOKE_AGENT=1`, the runtime with manual `txn` steps. SQLite and PG (schema `w4_cli_smoke`, dropped in the cleanup trap). 189 steps without the agent flag, 306 with it, 0 failed. It uses the home-based drivers folder.
- Found by the smoke run: a SQLite column with no declared type made `diff compare/plan` fail ("has no type"). Fixed in `core/ddl/inspect_sqlite.go` (reads as BLOB, same affinity).
- Docs: `_plan_docs/parity-runs/w3-cli.md` (Fixed column, section 9), `_plan_docs/13-user-test-guide.md` section 3.10, `_design_docs/08-cli-and-agent-skill-design.md` (groups, drivers folder, aliases, import key, runtime stop, smoke script).

## Checks run
- `go vet -tags desktop ./...`: clean.
- `golangci-lint run --build-tags desktop` on internal/cli, core/{ddl,transfer,txn,conn}, runtime, store, driver, tests/cli, cmd: 0 issues.
- `go test -race -count=1 ./tests/cli` with the Makefile env (PG 55433, MySQL 55434, MariaDB 55435): ok; the same with `TZ=Asia/Tokyo`: ok.
- Other packages (runtime, transfer, store, conn, jdbc, pg, sqlite, query) ran green earlier in the session; a last combined `-race` run of the wider set was stopped (session pause) before it finished, so it has no result.
- Keychain: the `SMOKE_AGENT=1` smoke run leaves one `mcp/<id>` entry (mcp disable keeps the token by design); I deleted it by hand, and `security` shows the 5 pre-existing `dbview` entries again. No scratch PG schema (`w4_*`) is left; no process of mine is running.

## Open
- Not fixed: audit row 17, `transfer export --format sql` / `copy-as insert` do not schema-qualify a table outside the default schema (not in my list; `core/dataedit` and `core/transfer`).
- Not verified: Windows paths (socket length, `.gz`, drivers folder); MySQL/MariaDB for `import --create` primary keys (tests ran on SQLite and PG); the real `dbview-app` (all `app start` tests use fake programs, the real app was never launched); `data generate`, `ai ask`, `mcp serve`, `tasks resume` are still only run as help and unknown flag by the smoke script.
- The failure notes file `~/.claude-failures/dbview.md` is now 49 lines; it needs a merge pass.

## Files touched outside my ownership
`core/conn/groups.go`, `core/ddl/inspect_sqlite.go`, `core/transfer/{export,import,spec}.go`, `core/txn/manager.go`, `runtime/{wire,paths}.go`, `store/connections.go`, `driver/{pg/pg.go,pg/query.go,mysql/mysql.go,sqlite/sqlite.go,sqlite/query.go,jdbc/bridge.go,jdbc/drivers.go,jdbc/driverfiles.go}`, `tests/runtime/cli_mcp_restart_test.go`. Goldens I regenerated (own changes only): `transfer_import_*` (new `FileHash`), `sqlite_multi_json`, `sql_manual_delete_json` and the txn goldens in `TestManualTransactionAcrossCommands`.

## Needs from other agents
- Whoever owns `core/transfer` and `core/dataedit`: row 17 (schema-qualified insert statements).
- Whoever owns the app UI: the groups the CLI now creates show in the tree; check a rename and a delete from the CLI refresh an open app (not tested attached to the real app).
- Anyone writing a new `Statement` or result field in core: also add it to `runtime/wire.go`.

## Status at pause
- Fixed: 1 to 16 (rows of the audit table). In progress: none. Not started: row 17.
- State: `go build ./...` ok, `go vet -tags desktop ./...` clean, lint 0 issues, `go test -race ./tests/cli` ok (also `TZ=Asia/Tokyo`), smoke 189 steps (306 with `SMOKE_AGENT=1`), 0 failed. 15 new test functions in `tests/cli/w3_fix_test.go` plus changes in `app_test.go`, `dataedit_test.go`, `drivers_test.go`, `skill_test.go`, `tests/runtime/cli_mcp_restart_test.go`.
- Next step: run `go test -race -count=1` over tests/{runtime,transfer,store,conn,ddl,diff,dataedit,query,sqlite,pg,mysql,mariadb,jdbc,dashboard} with the Makefile TEST_ENV (the `core/ddl/inspect_sqlite.go` BLOB change and the lint fix in `driver/jdbc/drivers.go` came after the last full run of those), then row 17.
