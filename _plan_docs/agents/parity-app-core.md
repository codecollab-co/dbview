# Status: parity-app-core

## Done
- Side-by-side run of DBView and the reference app (community 5.3.0, web UI, Docker) on PostgreSQL 18 (own database `parity_app`: 1M-row table, 10k-row table, 25+ column types, a 5.4 MB text cell, a 400 KB binary cell, view, function, SSH server container). 45 scenarios for connections, explorer, SQL console, shortcuts and settings: 8 same, 4 better, 6 different but acceptable, 16 worse (8 fixed, 8 open), 9 missing (6 fixed, 3 open), 2 not compared. Report: `_plan_docs/parity-runs/app-core.md`; raw captures in `the local reference folder (not published)/parity-evidence/app-core/` (git-ignored).
- Measured: reload to usable UI about 250 ms (reference about 5.7 s); first 500 rows of the 1M-row table 15 to 50 ms (reference 205 to 747 ms for 1 000 rows); JS heap 27 MB (reference 146 MB); DBView scroll 60 fps (p95 16.8 ms). Reference scroll not measured.
- Reference deviation: host port 10827 (10825 was held by another agent's container); a loopback proxy rewrote the `Origin` header because the reference server rejects other origins.
- Fixes in `frontend/` (16; all but the trust-prompt scroll have a vitest or Playwright test): rail icon padding; history status colours; status bar follows the newest run and says "1 row"; tree column rows with long types; tree "nothing matches" hint; grid columns fit header and values; new connections get an unused colour; Duplicate and Close connection; tab menu (Close, others, to the right, all); local filter and sort on loaded rows; Copy as (CSV, JSON, Markdown, TSV with headers, IN list); size shown for shortened cells; Run always available and a new run cancels the open cursor it replaces; read-only shortcut list in Settings; same connection dialog height on every tab; trust prompt scrolls into view.
- Checks: `pnpm typecheck` clean, `pnpm lint` clean (0 warnings), `pnpm test` 73 tests in 15 files, `pnpm exec playwright test` 39 passed (12 new in `tests/e2e/parity-core.spec.ts`). Snapshots `settings-dark.png` and `settings-light.png` were updated on purpose (the shortcut list). Re-checked by eye in a browser on the rebuilt bundle: rail, filter bar, copy menu, connection menu, tab menu.
- Matrix: R02, R05, R06, R23, R24 Passing; R11 Exception; R01, R03, R04, R13, R25, R26, R27, R28, R33, R34, R66, R67, R68 Open; other app rows unchanged; counts line rewritten (94 rows: Designed 44, Built 6, Changed 5, Not planned 2, Out of scope 6, Passing 13, Exception 2, Open 16).
- Cleanup: containers `the reference app-ref-app` and `parity-app-ssh`, volume `the reference app-ref-app-data`, the loopback proxy, both test browsers and the DBView adapter on 55448 are gone; databases `parity_app` removed from PostgreSQL (55433) and MySQL (55434). `the owner's own Postgres container (port 55432)` was never touched.

## Open
- Not fixed, frontend only: tree expansion is not restored after a reload (APP-17); paged results have no page-size list (page size is a setting); tab menu lacks Rename, Pin, Duplicate, Split; editable shortcuts and editor settings (needs a settings call); INSERT / UPDATE / WHERE copy formats (need the table of the result); console toolbar wraps at 1440 px (accepted).
- Not run: MySQL spot check; the reference side of tree search, table detail, DDL view, saved queries, delete and edit persistence, production confirm; reference scroll smoothness; the trust-prompt scroll fix has no test.
- Filter and sort cover the first 20 000 loaded rows only (shortcut, stated in the UI); a server-side filter is still Open (R26).

## Files touched outside my ownership
- `_plan_docs/04-parity-matrix.md` (rows and counts line), `~/.claude-failures/dbview.md` (3 lines; the file is 47 lines and wants a merge).
- Nothing under `frontend/src/bindings/` and nothing in `backend/`.

## Needs from other agents
- core: row count with an estimate flag (paging total and last page); full value of one cell with size (viewer, download); DDL, indexes, keys, stats for a table; saved queries; connection groups and move; pinned tables; format SQL and explain; functions, procedures and triggers lists and the catalog list in the UI session; the tunnel secret in the connection test request; copy of the secrets when duplicating a connection; statement time (not cursor lifetime) as the history duration; editable shortcuts and editor settings in the settings service.
- orchestrator: the image `the reference app:5.3.0` is still pulled; `the reference app-ref-extras` (not mine) is still running.
