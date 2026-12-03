# Status: testing (agent 8)

## Done
1. **Flake hunt.** `-race -count=5`: core, guard, query, conn, store, cli, schema, errs, events, domain, sqlite, pg (Docker 55433), mysql (55434). No failure, no flaky test. Slow but by design (not changed): SQLite `TestCancelIsAnsweredEvenWhenALaterStepIsSlow` about 8 s; MySQL contract, stream, abandon and cancel tests 5 to 8 s each; pg suite 15 s for 5 runs; mysql suite 144 s for 5 runs; sqlite 83 s for 5 runs.
2. **Contract suite** (`backend/driver/contract/`: `contract.go`, new `caps.go`, `types.go`, `extra.go`): 14 to 21 checks. New: type round trip (41 PG, 25 MySQL, 18 SQLite cases, via temporary tables), uncommitted rows private, read-only open of a missing target, one session from 8 goroutines (SESSION_BUSY or success only), 6 concurrent sessions with one cancelling, large cells cut at a character boundary (text, bytes, exactly-at-limit, short), cursor misuse (double Close, Next after Close and after the end, use of a closed session). `Harness` gained `Unsupported map[Feature]string` (skip with reason), `Types`, `OpenMissing`. Flavor comes from `ServerInfo.Product`, so a new harness only needs Product and the three optional fields. PG, MySQL, SQLite green `-race -count=3`; all values round-tripped, so no driver bug found there.
3. **Guard hardening**: `fuzz_guard_test.go` (6 fuzz targets, one per dialect, 5 properties, an independent text reader with its own sanity test), `bypass_{postgres,mysql,sqlite}_test.go` (433 cases: blocked, reads, invalid, known `limit`, open `bug`), 189+ seed files per dialect in `testdata/fuzz/`. About 5 minutes of fuzzing in total found no panic, no bad round trip, no oracle-confirmed bypass beyond the one below (every other fuzz hit was an invalid-SQL false alarm of my reader, fixed in the reader).
4. **Stress** (`backend/tests/stress/`): 1M-row stream on PG and SQLite (peak heap 3 MB, goroutines back to baseline) and 100 cancel/abandon cycles on 10 parallel sessions (goroutines and heap back to baseline).
5. **Tooling**: `scripts/bench/run.sh` + `tests/stress/bench_test.go` write `_plan_docs/benchmarks/<date>.md` (first run: SQLite 1M rows 0.65M rows/s, PG 2.6M rows/s, connect 0.1 ms and 8 ms). Makefile (Edit, appended): `dbs-up`, `test-all`, `test-contract`, `fuzz`, `bench`. `.github/workflows/ci.yml`: backend (vet, lint, race, PG, MySQL and MariaDB services), guard fuzz, frontend. File only, not pushed; YAML parses, not run on GitHub.
6. **Parity kit**: `_plan_docs/11-parity-run-checklist.md` (94 rows, setup, seed SQL, steps, expected, evidence, result line). `02-test-plan.md` section 9 and `03-parity-check-plan.md` section 8 updated.

## Real bypass found (guard, PostgreSQL) - not fixed, rule files are not mine
`SELECT U&"set\005fconfig"('default_transaction_read_only','off',false)` is classified read. The tokenizer keeps the quoted name with its backslash escape, so the function-name rules (`set_config`, `pg_terminate_backend`, `nextval`...) do not match. Confirmed on PostgreSQL 18: the call runs and turns read-only off for the session (layer 2 defeated). Same with `UESCAPE`. Fix: decode `U&"..."` (and `U&'...'`) names in the tokenizer, or treat any `U&"` identifier directly before `(` as unknown. Cases are in `bypass_postgres_test.go` with expectation `bug` (they pass while open and log OPEN BYPASS; change to `blocked` after the fix).

## Known limits recorded as tests (guard), not bugs
User-defined or stored functions, pg_sleep, advisory locks, pg_notify, pg_stat_reset, resource-heavy reads, `SELECT ... FROM (WITH ... DELETE)` (server refuses); semicolons inside BEGIN..END / BEGIN ATOMIC / triggers / procedures split statements (usability); a keyword used as an alias in WITH counts as a write (safe false positive).

## Open
- MariaDB, SQL Server and Oracle need a contract `Harness` each (owners of those drivers); fuzz targets for them already exist (MSSQL and Oracle run properties 1 to 4 only, no text reader).
- Not built yet: E01 to E18 Playwright flows (ui-e2e), desktop smoke, AI eval set. `make test-all` has not been timed end to end.
- The three orchestrator messages that arrived during this run (tunnel trust and `tunnel.state` event, AIService binding, approval list/approve/reject and `App.Reset` clearing `approval` tables) are for the app-api agent (`internal/app`, `_design_docs/09-e2e-adapter-contract.md`). I did not touch those files.

## Whole backend `go test -race ./...` (once, tree in flux, PG, MySQL, MariaDB env set)
First run: 29 packages ok; failed at that moment: `tests/jdbc` (bridge; TestURLFieldsAreChecked, TestUnreachableServerIsConnFailed, TestCellTypes, TestMetadata, then a hang until the 20 min timeout), `tests/query` (query owner; TestFormatSQLRejectsUnclosedText "unknown dialect"), `tests/runtime` (runtime-mcp; build failed), `tests/store` (ai; chat_message.input_tokens flagged by the no-secret-column test). Re-run minutes later of jdbc, query, runtime, store: all four pass, so these were mid-edit states by other agents. The jdbc hang is not explained: if it shows again, run `go test -race -timeout 60s ./tests/jdbc` to get the stack.

## Added after the orchestrator's follow-up (bridge items)
- `contract.Harness.NameCase` (pass `strings.ToUpper` for Oracle and HSQLDB) and case-insensitive comparison of every name read back; features `EmptyString` (Oracle stores '' as NULL) and `Paging` (SQL Server). The `foldSession` shim in `tests/jdbc/contract_test.go` is removed; `tests/jdbc/servers_test.go` now declares the flags (Oracle: NameCase, EmptyString; SQL Server: Paging). Contract re-run green on pg, mysql, sqlite, mariadb, h2, hsqldb (`-race`); the SQL Server and Oracle suites were not run (containers not started).
- Makefile: `mssql-up/down`, `test-mssql`, `oracle-up/down`, `test-oracle`; `test-all` adds the SQL Server and Oracle environment only when their containers run. `./...` already covers tests/cli, settings, query, runtime, mcp, approval.

## Files touched outside my ownership
- `backend/tests/jdbc/contract_test.go`, `servers_test.go` (bridge's; remove shim, set flags).
- `backend/tests/pg/contract_test.go`, `tests/mysql/contract_test.go`, `tests/sqlite/contract_test.go`: added `Unsupported` and `OpenMissing` to each harness.
- `~/.claude-failures/dbview.md`: 3 lines.

## Needs from other agents
- guard owner: the U& fix above. bridge/mariadb: harnesses for the contract suite.
