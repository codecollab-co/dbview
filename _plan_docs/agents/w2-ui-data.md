# Status: w2-ui-data (round 2, wave 2)

## Done
- Table designer as a workspace tab (`frontend/src/features/designer`): create and edit, tabs Columns, Indexes, Foreign keys, Constraints, Options and comments, SQL preview. Portable type picker per dialect (types and native names from `DDLService.ListTypes`), add, remove, rename (keeps data), default, nullability, identity, comments; reorder only for new tables (the databases cannot reorder). An unchanged table plans to an empty plan (native type is kept while the type fields still match the guess).
- One plan panel (`PlanPanel.tsx`) for every schema change: exact statements, risk chips (destructive, lock, long-running, ...), dependency list, transaction note, fingerprint, copy SQL. Apply needs the ticked confirmation; per-step result and errors stay visible after the apply (`AppliedSummary`); the explorer refreshes. Read-only: the plan is shown and the reason is given; ask: "Approve and run".
- The same plan panel serves drop, truncate, rename, copy table, create/drop database and schema, and view, routine and trigger edit-as-SQL (`DdlHost`, `definitionModel.ts`). Entry points `ddl.openDesigner` and `ddl.openPlan` are registered through ui-nav's registry (`features/data/register.ts`, `app/DataHost.tsx`).
- Export wizard (`features/transfer/ExportWizard.tsx`): table, result or query; csv, tsv, json, jsonl, sql, markdown, xlsx, gzip; delimiter, quote, header, NULL text, encoding, columns, row limit, INSERT batch size, CSV-injection prefix on by default. Native save dialog on desktop, typed path on the web adapter (documented on screen).
- Import wizard (`ImportWizard.tsx`): file, preview with detected format, delimiter, encoding, header and a type per column; existing table or new table through a CREATE plan; column mapping; cast report; duplicate policy error, skip, update, replace; bulk; dry run; rejects file; starts as a task; refuses read-only connections with the reason (a dry run is allowed).
- Run SQL file (`RunFileDialog.tsx`): stop or continue, one transaction, per-statement log, failures listed with statement and line.
- Task center (`features/tasks`): status-bar strip with the running count (registered as the `tasks` status slot), rail button, panel with state, progress, rate, log, cancel, pause, resume, delete, show file, history, interrupted tasks with Resume after a restart, completion and failure toasts, quit-with-running-tasks dialog (`Quit DBView...` command: pause, wait or cancel).
- Tests: vitest `designerModel`, `planModel`, `transferModel`, `tasksModel` (56 tests); the whole suite is 35 files, 320 tests, all passing. Playwright against the real adapter on 55463 (own build `backend/bin/dbview-e2e-ui-data`, own bundle `dist-e2e-ui-data`, own config `playwright.data.config.ts`, private output folder), databases `w2_ui_data` on PG 55433, MySQL 55434, MariaDB 55435 and a SQLite file: `data-designer.spec.ts` (create table then insert rows and alter with the plan, on all four engines; read-only refusal; ask approval; drop with dependencies; view edit), `data-transfer.spec.ts` (export 100,000 rows and import them back on all four engines with exact counts and sums; hostile CSV with quotes, newlines, formulas, emoji; cancel mid-import and resume to the exact count; kill -9 of the adapter mid-import, restart, interrupted task listed with Resume, resumes to the exact count; read-only refusal of import and run-file, also from the core; run-file with continue after an error on four engines; task center), `data-visual.spec.ts` (axe wcag2a/2aa serious and critical: none, both themes, screenshots in `frontend/tests/e2e/__screenshots__/data-*.png`, looked at by eye: the designer header ran together and had no padding, fixed).
- User test guide: section 3.12 in `_plan_docs/13-user-test-guide.md`. Parity: R39 set to Built (R16 and R38 were already Built).
- Found and fixed while testing: after a create the plan result vanished because the plan reloaded (result is now kept above the plan); `alter_table` was sent with a `name` field the core rejects; a very short task could stay "Queued" in the wizard because its events came before the page listened (the follower now re-reads the task every 1.5 s until it ends).

## Open
- The window-close quit hook of the Wails app needs an app-api event; today only the `Quit DBView...` command asks, closing the window pauses tasks.
- No "unsaved changes" prompt when a designer tab is closed.
- The fake core (`?api=fake`) has no data API: the screens show an error there. Everything real is tested against the adapter.
- SQL Server and Oracle: the core answers NOT_SUPPORTED and the designer shows it.
- No reorder for existing columns; expression and partial indexes are left alone.
- The web adapter has no file dialog: the person types a path (the screen says so).
- `task.log` events have no `seq`; the log is merged by time and text, so two identical lines in the same instant collapse.
- Not built: mapping templates, "open the table" after an import, import from clipboard or URL, a sheet picker for xlsx beyond the option field.
- R37 (import) and R40 (warn on quit) left at Designed: templates and the window-close hook are missing.
- A new table made by the import wizard has no primary key; resume is exact only with one (the result says so).
- `pnpm typecheck` and `pnpm lint` currently report errors in other agents' files (`tests/navModels.test.ts`, `tests/navKeys.test.ts`); my files are clean (lint warnings only: `set-state-in-effect`, `only-export-components`).

## Files touched outside my ownership
- `frontend/src/api/{types,core,fake}.ts` and `state/events.ts` (one `data` field, three task events), `src/app/registry.ts` (re-export of `dataCommands`), `src/main.tsx` (css import), `.oxlintrc.json` (ignore `dist-*`), `.gitignore`, `tsconfig.e2e.json` (include my config), `_plan_docs/13-user-test-guide.md`, `_plan_docs/04-parity-matrix.md` (R39), `~/.claude-failures/dbview.md`.

## Needs from other agents
- app-api: a window-close event so the shell can ask before quitting with running tasks.
- ui-nav: nothing blocking; their status-bar slot renders my task strip.
- Whoever owns the fake core: a data API if the fake mode should show these screens.
