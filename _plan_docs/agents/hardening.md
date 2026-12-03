# Hardening (fixes for the independent review F1 to F13)

F1 and F2 were fixed by the orchestrator (tokenizer). Real-server tests live in `backend/tests/hardening/` (PG, MySQL, MariaDB), `backend/tests/jdbc/hardening_test.go` (SQL Server, Oracle) and `backend/tests/mcp/hardening_test.go` (PG through MCP). They skip without the `DBVIEW_TEST_*` variables.

## Findings

| # | Status | Fix | Test that proves it |
|---|---|---|---|
| F1/F2 fuzz | done | `fuzz_guard_test.go`: property 6 (`mutateGlue`): a number glued to a write keyword (`1`, `1.`, `1e1`, `2.5`, `.5`), and `--` comments broken by `\n \r \r\n \f \v NEL U+2028 U+2029` (must not be a read where the server ends the comment: PG and SQL Server at CR). New seeds. Reader fix: a quoted name is a token (`EXPLAIN""ANALYZE DELETE` is invalid on MariaDB 11; the fuzzer flagged it). | 60 s per target, all 6 pass; the failing MariaDB input is kept in `testdata/fuzz/FuzzGuardMariaDB` |
| F3 | fixed | `conn.Open(..., opts ...OpenOption)` with `conn.ReadOnly()`; `query.Service.Run` opens read-only for MCP/AI agents unless the verdict is an approved write; `schema.Service` (metadata, DDL) is always read-only. `guard.Caller.IsAgent()` exported. UI sessions unchanged. | `tests/query/readonly_session_test.go` (8 cases), `tests/mcp` `TestAgentOnAskConnectionCannotWriteThroughAFunction` (real PG: a SQL function that inserts, ran before, now "read-only transaction"), `tests/hardening/pg_test.go` |
| F4 | fixed | `conn.Open` refuses a `database` other than the saved path for `FileBased` types (INVALID_ARGUMENT + hint; the explorer passes the saved path back, still allowed). MCP, CLI, runtime and app inherit it. SQLite driver messages no longer print the path (it is `Detail`). | `tests/conn`, `tests/mcp` (6 tools), `tests/runtime` `TestCoreRefusesAnotherDatabaseFileForSQLite` |
| F5 | fixed | `classify_mysql.go` `safeCharset`: only utf8, utf8mb3, utf8mb4, latin1, ascii, binary (+ `COLLATE name`), unquoted; else admin. MariaDB shares the rule; the JDBC types have no MySQL dialect. | `tests/guard/bypass_hardening_test.go`; `tests/hardening/mysql_test.go` on MySQL 8 and MariaDB 11 (control: unguarded, MySQL writes the OUTFILE; MariaDB's secure-file-priv stops it) |
| F6 | fixed | `approval.Consume` compares database and schema; MCP passes them; the AI adapter passes "" (it always uses the connection defaults). CLI list has DATABASE and SCHEMA columns and the approve prompt names them; the UI card shows them (`Approval.database/schema` added to `api/types.ts`). | `tests/approval` `TestApprovalIsBoundToDatabaseAndSchema`, `tests/mcp` `TestApprovalDoesNotMoveToAnotherSchema` (real PG) |
| F7 | fixed | `approval.Escape/HasHidden` (C0, DEL, C1, Cf, U+2028/9 as `\xNN` or `\u{N}`), used by the CLI prompt and list plus a warning line; same rule in `frontend/src/lib/visibleText.ts`, used by `ApprovalCard` and the waiting line in `AiPanel`. | `tests/approval` `TestEscape...`, `tests/runtime` `TestApprovalsShowTargetAndEscapeHiddenCharacters`, `frontend/tests/visibleText.test.ts` |
| F8 | fixed (host, port, user, database) | `conn.CheckSecretTarget`, called by `Save` (no password given), the app `TestConnection` with an id, and import replace (also in dry run). Tunnel options are not part of the check. CLI `--yes` not added. Old tests (`tests/conn`, `tests/cli` update) changed to the new rule. | `tests/conn` `TestSavedPasswordIsNotCarriedToAnotherTarget`, `tests/app` `TestStoredPasswordIsNotSentToAnotherHost` (PG) |
| F9 | fixed | MCP `toolError` keeps `detail` only when it starts with `field: `. The AI tool result already used message and hint only (pinned by a test). | `tests/mcp` `TestToolErrorsDoNotLeakHostsOrPaths`, `tests/ai` `TestToolErrorsDoNotCarryDetailToTheModel` |
| F10 | fixed for JDBC types | `DatabaseType.OptionKeys` (json "-"): per-type allow-list for SQL Server and Oracle; `checkOptions` at save, import and dry run; `jdbc.build` drops other keys and applies the TLS properties last. Types with `nil` (PG, MySQL, MariaDB, SQLite) read no options, so nothing is checked. | `tests/conn` `TestDriverOptionsFollowTheTypesAllowList`; `tests/jdbc` `TestSQLServerOptionsCannotWeakVerifyFull` (real SQL Server: before, `trustServerCertificate=true` connected under verify-full) |
| F11 | fixed | PG: `pg_backup_*`, `pg_start/stop_backup`, `pg_stat_reset*`, `pg_notify`, `pg_advisory_*`, `pg_try_advisory_*`, `lowrite`, `loread`, `brin_(de)summarize_*`, `gin_clean_pending_list`, `pg_copy_*`, `pg_log_backend_*` are admin. Oracle: `HTTPURITYPE`, `DBURITYPE`, `XDBURITYPE`, `URIFACTORY` (also quoted names) and a few `ORD*` types are admin. SQL Server (extra): `CHECKPOINT`, `USE`, `IDENTITY_INSERT`, `RECEIVE`, `ENABLE/DISABLE TRIGGER`, `ADD SIGNATURE`, `SEND ON`. | `tests/guard/bypass_hardening_test.go`; `tests/hardening/pg_test.go` (real PG, read-only session: control run of notify and advisory lock); `tests/jdbc/hardening_test.go` (Oracle via sqlplus by hand: HTTPURITYPE reaches UTL_HTTP and stops only at the network ACL) |
| F12 | fixed | `conn.SessionsStale` + `ConnectionService.SaveConnection` closes the connection's sessions when mode, host, port, user, database, TLS, options or the password change. A rename or colour change keeps them. | `tests/app` `TestSavingAModeChangeClosesOpenSessions` |
| F13 | fixed (CSP, 0600) | `app.ContentSecurityPolicy` as a header from the desktop asset handler (`cmd/dbview-app/selftest.go`) and as a `<meta>` tag added by a build-only Vite plugin (not in `vite dev`, whose inline reload script it would break). `src/zodConfig.ts` turns off zod's `Function()` probe, which the policy reports. `store.Open` creates the file 0600 and tightens it and `-wal`/`-shm`. | `tests/app/csp_test.go` (header equals meta text), `frontend/tests/e2e/csp.spec.ts` (editor, worker, query: no violation), full Playwright suite 40 passed on the production build, `tests/store/perm_unix_test.go` |
| F13 rest | partly | `mcp/ddl.go` quotes MariaDB with backticks (no test). Not done: `UIReady` still logs 2000 characters of page text; `ai` `sample_rows` still uses `LIMIT` on SQL Server and Oracle. | |

## Verification

`go vet -tags desktop ./...` clean, `golangci-lint run --build-tags desktop ./...` 0 issues, `go test -race ./...` with all five databases up: every package passes except `tests/stress` `TestCancelAndAbandonCycles/pg` once under load (passes alone in 3.6 s). Frontend: typecheck, oxlint, vitest 73, Playwright 40.

## Behaviour changes others may notice

- Saving a connection with a new host, port, user or database and no password now fails with INVALID_ARGUMENT (hint: type the password again). The UI form must send the secret in that case.
- `conn.Service.Open`, `approval.Service.Consume` (database and schema) and `validateDraft` have new parameters; `Open` is variadic, so old calls compile.
- Options on SQL Server and Oracle connections must be on the allow-list (`driver/jdbc/types.go`).
- SQLite "file does not exist" and "is a folder" messages no longer include the path (it is in `Detail`).
- Tests that run the real MySQL leave two small files named `hd_gbk_*` in `/var/lib/mysql-files` of the test container (the control write); remove them with `docker exec dbview-test-mysql sh -c 'rm -f /var/lib/mysql-files/hd_gbk_*'`.

## Files touched outside my list

`_architecture_docs/05-security-architecture.md` (sections 3, 4, 6, 8), `backend/tests/guard/fuzz_guard_test.go` and new `bypass_hardening_test.go`, `backend/tests/cli/connections_test.go` (update test needs the password with a new host), `backend/tests/jdbc/hardening_test.go` (new), `frontend/src/api/types.ts` (Approval.database/schema), `frontend/src/main.tsx` (one import line), `frontend/src/features/ai/AiPanel.tsx` (one line), `frontend/vite.config.ts`, `frontend/tests/e2e/csp.spec.ts` (new), `~/.claude-failures/dbview.md`.

## Open

- F8: tunnel host or settings changing do not require the password again; no `--yes` on the CLI.
- F10: PG and MySQL options are not checked (their drivers read none).
- F13 rest (above) and F14 not touched.
- The SQL Server and Oracle controls cannot show the server running the statement unguarded, because the JDBC driver re-checks with the guard before sending; Oracle was checked by hand with sqlplus.
