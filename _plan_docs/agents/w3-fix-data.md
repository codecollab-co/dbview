# Status: w3-fix-data (second session, 2026-12-03)

Report of what is done, what ran, and what was not verified. Run everything from `frontend/` with the one config for the four families:
`DBV_REBUILD=1 npx playwright test -c playwright.fixdata.config.ts <data-|er-|compare-|dash->` (headless, port 55463, outputDir `test-results-fixdata`, bundle `dist-e2e-fixdata`, binary `backend/bin/dbview-e2e-fixdata`; global setup makes and drops `w4_data` on PG, MySQL, MariaDB). `playwright.{er,compare,dash}.config.ts` (own ports 55464, 55467, 55465) still exist and are not used by this agent.

## Done in session 1 (unchanged)
1. Designer: explicit Primary key and Auto increment checkboxes, `id` starter not auto-increment, key note in the SQL preview, apply banner counts without BEGIN/COMMIT, tabs Basic/Columns/Indexes/Foreign keys/Constraints/SQL preview, empty index/FK rows rejected with a message, apply progress panel with Cancel (backend: ROLLBACK after a cancelled apply uses `context.WithoutCancel`, `core/ddl/service.go`).
2. "View definition..." for view, function, procedure, trigger (read-only highlighted viewer, "Edit as SQL" goes to the plan dialog).

## Done in session 2
- **Viewer e2e test fixed at the root**: `tableMenu` (tests/e2e/data-helpers.ts) clicked the connection even when it was open, which folds the tree; it now clicks only when `aria-expanded` is not true. The per-kind `openApp` reload in the spec was removed. `er-diagram` "opens the table..." matched two tabs because tab titles now carry the connection name ("customers[Shop ER]"): the regex is `/^ER /`.
- **Shared viewer** (task 3): `features/designer/DdlHost.tsx` now uses fix-work's `features/editor/SqlViewer.tsx` (`testId="definition-viewer"`); `ReadOnlySql.tsx` and its `.ro-sql` css are deleted, so the "refs read during render" warning is gone. Difference accepted: the shared viewer does not apply the editor-settings options (font), only theme.
- **ER comments** (audit 16): table and column comments are in the SVG tooltips always; a "Comments" toolbar button (aria-pressed) draws the table comment next to the name in the card header and the column comment in place of the type. Backend one-liner: `core/er/er.go` `Column.Comment` (from `ColumnInfo.Comment`); frontend type `ErColumn.comment` in `api/erdiff.ts` (hand-written, regenerate with the bindings). Limit: cards keep their width, so a long table comment is cut ("People w...") and the full text is in the tooltip.
- **ER lock** (audit 33): "Lock" toolbar button: tables cannot be dragged or moved with the arrow keys; pan, zoom and selection still work.
- **Dashboards dashboard-first** (audit 8): "New dashboard" is a dialog with name, description and refresh rule (manual, on open, every minute), then the dashboard opens in edit mode (Add chart / Create a new chart as before).
- **Task list** (task list columns of audit 30): each row now has Started (clock time) and the duration (`durationLabel` in tasks/model.ts), besides name, type, state, progress, actions.
- **JSON import / file types**: the import file step has file-type chips (Any, CSV, TSV, JSON, JSON Lines, Excel, SQL INSERTs): they set the format and the native file dialog filter. After a finished (non dry-run) import the follower offers "Open table", which opens the table.
- **Transfer** (task 4): `registerExport` already forwards `ExportRequest.table` and `.format` (fix-work wired `store.ts`, `ExportWizard` and `data/register.ts`); verified in code only, there is no e2e for "Export as SQL file" from the tree. `data.openGenerate` is registered (`registerDataEntry` in `features/data/register.ts`) and opens `features/transfer/GenerateDialog.tsx`: Rows, Seed, Share of NULL, Preview (first 20 rows and each column's generator, a generator select per column that re-previews), Generate (a `testdata` task with the follower), ask-mode approval, read-only banner. Temporary client: `frontend/src/api/testdata.ts` (types from contract 3.18; swap for the bindings, calls stay). `TaskKind` got `testdata`; task result summary "N of M rows written".

## Suites run (all headless)
- `DBV_REBUILD=1 npx playwright test -c playwright.fixdata.config.ts` (all four families, before the Lock button and teardown change): **89 passed** (6.1 min). Later runs of the same config: `er-diagram` 17 of 17 (with the Comments and Lock tests); `data-designer` 19+1 of 20 earlier in the day; `data-transfer -g "generate test data"` 5 of 5 (PG, MySQL, MariaDB, SQLite + greyed-out) and the JSON file test 1 of 1 (both inside the 89).
- Own-port configs, each run once from the start: `playwright.er.config.ts` 17 of 17, `playwright.compare.config.ts` 12 of 12, `playwright.dash.config.ts` 21 of 21 (after fixing a race in the dash export test: the textarea says "Preparing..." until the export arrives; the test now waits for the content).
- Real defect found in test infra: the restart test in `data-transfer` starts an adapter detached, which survived the run and was reused (stale bundle) by the next one; `fixdata-teardown.ts` now stops whatever answers `/health` on 55463.
- vitest: 41 files, 400 tests passed (new: ER comments, task duration). `tsc -b --noEmit` clean. `npx oxlint src tests`: exit 0, 0 errors (warnings only, none new from ReadOnlySql).
- After the runs: nothing listens on 55463-55467; my `w4_data*` databases are dropped (`w4_work` is fix-work's).

## Not done / not verified
- Audit items left as they are: #9 (13 chart types), #14 Table Copilot (AI), #18 reorder of existing columns (the database cannot), #29 mapping templates, #30 bottom export strip, #31 compare two-step wizard (DBView keeps one page), #32 compare script editable (kept read-only on purpose: the plan has a fingerprint), #34 dashboard settings gear, XLS import, #27 native file dialogs (desktop only, not run).
- Compare tree: no change; the audit rated it "DBView better" (S14) and nothing in the tree contradicted that.
- Generate test data is greyed out in the tree on read-only connections (fix-nav's menu), with the tooltip of the schema-change rule; the dialog's own read-only banner is therefore only reachable through the palette/registry.
- `database` of the generate request comes from `ref.catalog` only; a table opened from another database node without a catalog is generated on the connection's default database.
- Screenshots read by eye: ER with comments, New dashboard dialog, designer Columns, tasks panel, Generate dialog. Not re-read: the dark theme versions, `data-import-*`, `data-export-*`. axe: `data-visual` passes (it runs axe in both themes); the new Generate dialog and New dashboard dialog are not in an axe test.
- The three old configs for er/compare/dash were not re-run on their own ports.
- Not touched: bindings (`make bindings` not run), `_plan_docs/13-user-test-guide.md`, parity matrix rows.

## Files touched outside my ownership
`backend/core/er/er.go` (one field, one assignment), `backend/core/ddl/service.go` (session 1), `frontend/tests/e2e/{er,compare,dash}-*` (names, ER comment seed, tab regex). fix-work's `features/editor/SqlViewer.tsx` is used, not edited.
