# Test plan

## 1. Levels

| Level | Scope | Tool | Runs |
|---|---|---|---|
| Unit (Go) | dialects, tokenizer, guard, SQL builders, context builder, parsers | `go test -race` | every change |
| Unit (TS) | mapping functions, stores, completion engine, formatters | Vitest | every change |
| Component | forms, tree, tabs, grid adapter, approvals | Testing Library | every change |
| Driver contract | one shared suite per driver family against a real server | Go tests + Docker | before a database is ticked |
| Bridge | protocol with a fake driver; H2 and HSQLDB for real | Go + Java | each bridge change |
| Service integration | services with real SQLite store and a real database | Go tests + Docker | each phase |
| End to end | real core behind the test-only HTTP adapter, real UI in a browser, Docker databases | Playwright | each phase |
| Desktop smoke | the built app starts, opens a window, runs one query | manual script, later automated | each phase |
| Security | guard fuzz and injection list, secret redaction, MCP auth, path checks | Go tests | each change to those areas |
| Performance | benchmark script: open time, first rows, 1M-row scroll, memory | script + recorded numbers | Phase 1, then each phase |
| AI | prompt rendering golden tests (free); eval set (spends tokens, by hand) | Go tests; script | prompt changes |
| Parity | side-by-side scenario run against the reference app | checklist | each phase |

## 1a. The CLI as test harness

The built `dbview` binary is driven by Go tests: start a Docker database, run commands with `--json`, compare with golden files. The same scenarios run in headless mode and in attached mode (against a `runtime`). A new core feature gets its CLI scenario first; the UI end-to-end test comes after. The reference CLI's own scenarios (list, metadata, paging, dry run, MCP call) are re-created as parity scenarios.

## 2. Contract suite (every driver family)

1. Connect with good and bad credentials (`AUTH_FAILED`).
2. Unreachable host gives `CONN_FAILED` within the timeout.
3. `ServerInfo` and `Ping`.
4. Metadata walk: catalogs, schemas, tables, columns, indexes, keys on a seeded schema.
5. Type round trip for every type in a seeded table (ints at 2^53 boundary, decimals, unicode, null, large text, bytes, dates with zones, JSON).
6. Stream 100,000 rows, memory stays under the cap.
7. Cancel at the middle of a long statement; session usable afterwards.
8. Paging wrapper returns the same rows as the unpaged statement.
9. Transaction commit and rollback; manual mode.
10. Read-only session blocks a write where `ReadOnlySession` is true.
11. Multi-statement text splitting matches the dialect.
12. Errors map to the right code (syntax, constraint, permission).

A database type is ticked in the feature list when 1 to 12 pass, minus items its capabilities say do not apply (recorded in a skip list with the reason).

## 3. Test databases

Tiers are about availability, not importance. Images are named from memory and must be confirmed in Phase 0.

| Tier | Meaning | Databases |
|---|---|---|
| A: Docker, light | run on this Mac in a normal test run | PostgreSQL, MySQL, MariaDB, SQL Server (Linux image; check Apple silicon support), ClickHouse, MongoDB, Redis, Elasticsearch, CockroachDB, TimescaleDB, CrateDB, QuestDB, YugabyteDB, TiDB, Trino, TDengine, Firebird, DuckDB and SQLite (files), H2, HSQLDB, Derby (embedded) |
| B: Docker, heavy or licensed | run on demand | Oracle (free edition image), Db2, Informix, SAP HANA (express), Hive, Spark, Greenplum, Vertica, StarRocks, Doris, OceanBase, openGauss, IRIS, MonetDB, NuoDB, Databend, IoTDB, DolphinDB, Kylin, Presto |
| C: no easy server | verified only if you get an instance | BigQuery, Snowflake, Redshift, Azure SQL, GaussDB, Teradata, DM, Kingbase, GBase 8s, OSCAR, SunDB, XuguDB, YashanDB, Altibase, Vastbase, Yellowbrick, EDB, Materialize, RisingWave, GreptimeDB, TimechoDB, MySQL NDB, Db2 for IBM i, Cloudberry, Greengage |

Tier C types are built from the family driver or bridge and marked **unverified** in the feature list until tested. This is stated honestly in the README.

Apple silicon note: some images are x86 only and run slowly under emulation; Tier assignment may change after the Phase 0 check.

Compose files live in `testdata/compose/<family>.yml`; seed scripts in `testdata/seed/`.

## 4. Guard tests

- 300+ table-driven cases at launch: statement kinds per dialect, comments and quotes hiding keywords, stacked statements, `WITH ... DELETE`, `SELECT INTO`, `FOR UPDATE`, `EXPLAIN ANALYZE`, `COPY`, `CALL`, vendor admin commands.
- Fuzz target: no panic; no `Allow` on a `read-only` connection for any input whose token stream (outside strings and comments) contains a write keyword.
- Agent caller cases: policy `none`, `read`, `write-with-approval`.

## 5. End-to-end flows (Playwright)

| # | Flow |
|---|---|
| E01 | First run: add PostgreSQL connection, test shows steps, save, open, tree loads |
| E02 | Run a query, scroll to row 200,000, cancel a long query |
| E03 | Read-only connection blocks an UPDATE and explains why |
| E04 | Edit three cells, preview SQL, commit, values change; key-less result is read-only with reason |
| E05 | Table designer: add a column, preview, apply plan |
| E06 | Drop table needs typed name |
| E07 | Import CSV with mapping, resume after cancel |
| E08 | Export result as CSV and XLSX |
| E09 | SSH tunnel to a database in a container |
| E10 | AI: text to SQL with a fake provider; proposal inserted; run blocked on read-only |
| E11 | Agent write needs approval; reject; approve |
| E12 | Terminal opens, runs `echo`, resize works |
| E13 | MCP client (test script) lists tables and runs a query |
| E14 | Dashboard from a result; presentation mode |
| E15 | Schema compare produces a sync plan |
| E16 | Restart restores tabs and layout |
| E17 | Light and dark themes screenshots of main screens |
| E18 | Keyboard-only run of E01 to E03 |

A fake AI provider (scripted replies, tool calls and delays) lives in `ai/provider/fake` for tests.

## 6. Performance checks

| Metric | Method | Target |
|---|---|---|
| Cold start to window | script, 10 runs, median | under 1 s |
| Open local connection to tree | E01 timed | under 1 s |
| First page after `SELECT * LIMIT 500` | driver time vs end-to-end | overhead under 20 ms |
| 1M-row scroll | automated drag scroll in the grid, frame times | 95% of frames under 16 ms |
| Memory after 1M-row view | process RSS | under 400 MB total |
| Idle memory | RSS after 10 minutes idle with 3 connections | under 250 MB |
| Bundle | build report | initial chunk under 350 KB gzipped |

Results are stored in `_plan_docs/benchmarks/<date>.md`.

## 7. Coverage and gates

- Go: no coverage percentage target; gates are the contract suite, guard tests and `-race`.
- TS: `tsc` clean, lint clean, component tests for every feature folder.
- Nothing is merged to the main branch with a failing check.
- A flaky test is fixed or deleted within the week; it is never re-run until it passes.

## 8. Test data safety

Seed data is synthetic. No real data from your company databases is ever used in tests or fixtures, and no test connects to a non-test server.

## 9. What exists today (2026-12-02)

| Area | Where | What it does | Run with |
|---|---|---|---|
| Driver contract suite | `backend/driver/contract/` | 21 checks per driver: the 12 in section 2 plus type round trip (about 40 values per type: int boundaries, exact decimals, floats incl. NaN and Infinity, text with NUL, emoji and right-to-left, bytes, bool, date, time, timestamp with zone, interval, json, uuid, arrays, enums, ranges), uncommitted rows stay private, read-only open of a missing target, one session used from many goroutines, concurrent sessions, large cells are cut, cursor misuse (double close, read after close, use after session close) | `make test-contract` |
| Capability flags | `contract.Harness.Unsupported` | A driver lists a `Feature` it lacks with the reason; the tests that need it skip and print the reason. Today: PostgreSQL has no NUL in text, SQLite stores NaN as NULL, Oracle has `EmptyString` (stores NULL) and `NameCase`, SQL Server has no `Paging`. Extra type cases: `Harness.Types` | `go test -v -run TestContract` |
| Guard bypass tables | `backend/tests/guard/bypass_*_test.go` | 433 adversarial inputs over PostgreSQL, MySQL and SQLite: stacking, comment tricks, quotes, dollar quotes, unicode, NUL and bad bytes, CTE writes, explain analyze, session switches, admin functions. Each is `blocked`, `reads`, `invalid`, `limit` (known side-effect limits, logged) or `bug` (open bypass, logged) | `go test ./tests/guard` |
| Guard fuzz | `backend/tests/guard/fuzz_guard_test.go`, seeds in `testdata/fuzz/` | One target per dialect (`FuzzGuard{Postgres,MySQL,MariaDB,SQLite,MSSQL,Oracle}`). Properties: no panic and only INVALID_ARGUMENT errors; decisions consistent across callers and modes; split and rejoin is stable; a leading comment never changes a kind; an independent reader of the text (written separately from the guard's tokenizer) finds no write the guard called a read | `make fuzz` (30 s each) |
| Stress | `backend/tests/stress/` | 1M-row stream with heap and goroutine checks; 100 cancel or abandon cycles on 10 parallel sessions, PostgreSQL and SQLite | `go test ./tests/stress` (PostgreSQL needs `DBVIEW_TEST_PG`) |
| Bench | `scripts/bench/run.sh`, `tests/stress/bench_test.go` | Connect time, first-row latency, 1M-row throughput, peak heap; writes `_plan_docs/benchmarks/<date>.md` | `make bench` |
| CI | `.github/workflows/ci.yml` | Backend (vet, lint, race tests with PostgreSQL, MySQL and MariaDB services), short guard fuzz, frontend (typecheck, lint, unit tests). Not pushed. | on push and pull request |
| Everything | `Makefile` | `test-all` starts any database container that is not running, runs `go test -race ./...`, tears nothing down | `make test-all` |

Flake rule held in this pass: the whole backend suite was run `-race -count=5` once (core, guard, query, conn, store, cli, sqlite, pg, mysql) with no failure. Slowest tests (kept, by design): SQLite cancel with a slow later step (about 8 s), MySQL stream, abandon and cancel tests (5 to 8 s each).

Open: the end-to-end flows E01 to E18, desktop smoke script and the AI eval set are not built yet (UI and AI agents). The 12 contract items for MariaDB, SQL Server and Oracle run when those harnesses are added: each needs only a `Harness` value (see `tests/pg/contract_test.go`).

