# Status: r2-ddl (round 2)

## Done
- `backend/core/ddl/` (about 4000 lines): plans for PostgreSQL, MySQL, MariaDB and SQLite. SQL Server and Oracle return NOT_SUPPORTED (types, plans).
  - Actions: create/drop database and schema; create, alter (a diff of current against wanted), drop, truncate, rename and copy (structure or data) table; create, replace and drop view; create, replace and drop function, procedure and trigger (plain SQL pass-through, classified by the Guard).
  - Table model: columns with the portable type picker (17 types, `Types()` shows what each becomes per database), defaults, nullability, identity, primary key, unique, check, foreign key, index, comments, engine and charset (MySQL family; other databases refuse them).
  - Inspector reads each catalog back (pg_catalog, information_schema, SQLite pragmas plus a small lexer for CHECKs), so a second plan after an apply is empty (tested on all four).
  - SQLite alters that SQLite cannot do natively use the rebuild sequence (foreign_keys off, one transaction, copy, drop, rename, recreate indexes, views and triggers, `foreign_key_check`).
  - Every plan has risk notes (data_loss, irreversible, lock, rewrite, long_running, may_fail, not_transactional, dependency, breaking), lock text per server version, dependency warnings, IF EXISTS, a transaction where the database has transactional DDL (PostgreSQL, SQLite), the exact SQL and a fingerprint.
  - Apply goes through the Guard as DDL: read-only refuses (READONLY_BLOCKED), ask needs `approved` (NEEDS_APPROVAL), a plan that is not the reviewed one is CONFLICT, a missing fingerprint is INVALID_ARGUMENT. It stops at the first failure, rolls back where transactional, and returns per-step results (ok, failed, rolled_back, skipped). One statement per step unless the step is a routine pass-through. History is recorded when `WithHistory` is set.
- App API: `internal/app/api/ddl.go` `DDLService` (ListTypes, GetTable, ListObjects, GetDefinition, Plan, Apply); one field and one line each in `api.go` (Set, New, Map) and `cmd/dbview-app/main.go`. A failed step comes back as a result with `error`, not as a failed call. Contract: `_design_docs/09-e2e-adapter-contract.md` section 3.10 (add-only; I removed "DDL plans" from the not-built list in 3.9).
- CLI: `internal/cli/ddl.go`: `ddl plan`, `ddl apply` (`--yes`, `--fingerprint`; without `--yes` it prints the plan and exits 4), `ddl types`, `ddl table` (prints the editable JSON), `ddl objects`, `ddl definition`. Input is `--file` JSON (a spec with an `action`, or a bare table with `--action`) or flags; a typo in the JSON is INVALID_ARGUMENT naming the field. Checked with the built binary on SQLite.
- Tests (all pass with `-race`): `tests/ddl` 21 test functions on PostgreSQL 55433, MySQL 55434, MariaDB 55435 and SQLite files (every column kind and read-back, alter sequence and 19 alter variants each followed by an empty plan, drop/truncate/copy/rename, cascade only on PostgreSQL, schemas and databases, destructive labels, hostile identifiers and control characters, failure midway, modes and callers, views, routines and triggers, SQLite rebuild keeping a view and a trigger, foreign_key_check failure rolled back, engine/charset, strict spec, history). `core/ddl` 9 unit tests (types, defaults, expressions, versions, names, quoting, diffSet, NOT_SUPPORTED). `tests/app` `TestDDLServiceThroughTheAdapter` (every DDLService method, over HTTP). `tests/cli` 2 test functions with 4 golden files, and the help/completion sweeps pass for the new commands.
- Checks: `go vet` clean, `golangci-lint run --build-tags desktop` 0 issues on my packages and on `internal/app/api`, `internal/cli`, `tests/cli`. The `r2_ddl_*` databases are dropped by the tests (checked: none left on the three servers).
- Docs: `_plan_docs/13-user-test-guide.md` (new file, my section), parity rows R14, R16, R17 set to Built (R19 and R20 were already Built; counts line updated). `~/.claude-failures/dbview.md` 2 lines.

## Open
- R21 (run routines, migrate routines) is not built. R18 (code generation) is not mine.
- No column reordering. MySQL 5.7 and older are not handled (8.0+ and MariaDB 10.5+ get RENAME COLUMN; older ones get a warning). MariaDB `json` is stored as longtext and reads back that way. A negative numeric default on PostgreSQL is an edge I did not test.
- SQLite checks come from parsing the CREATE text; an unusual CHECK may be read as opaque and then left alone.
- CLI records no history: `cli.Services` has no History field.
- Not run: real-load lock timing; Windows paths for `--file`.
- Full `tests/cli` fails `TestHeadlessScenarioPostgres` only when the shared scratchpad `env.sh` points `DBVIEW_TEST_PG` at another agent's database (r2_transfer); it expects `appdb`.

## Files touched outside my ownership
- `backend/internal/app/api/api.go` (Set field, New, Map: one DDL entry each), `backend/cmd/dbview-app/main.go` (one `NewService` line).
- `_design_docs/09-e2e-adapter-contract.md` (section 3.10, three words removed in 3.9), `_plan_docs/04-parity-matrix.md` (R14, R16, R17, counts), `_plan_docs/13-user-test-guide.md` (created).
- New test files in `backend/tests/app/ddl_test.go` and `backend/tests/cli/ddl_test.go` plus `testdata/ddl_*.golden`.

## Needs from other agents
- cli2: add a History field to `cli.Services` and wire it in `cmd/dbview/main.go`, then `ddl.New(s.Connections).WithHistory(s.History)` in `internal/cli/ddl.go` (4 call sites).
- orchestrator: run `make bindings` (new DDLService methods); add `tests/ddl` to the test targets (needs DBVIEW_TEST_PG, DBVIEW_TEST_MYSQL, DBVIEW_TEST_MARIADB; SQLite runs without them).
- UI: the table designer should call Plan on every edit, show `steps[].sql` and `risks`, and send `fingerprint` and `approved` to Apply.
