# Wave 3 audit: app extras (designer, DDL, transfer, tasks, compare, ER, dashboards, AI, settings)

Date: 2026-12-02. Agent `w3-app-extras`. Audit only: nothing under `backend/` or `frontend/src` was changed. No matrix row was changed (see section 6). Evidence: `the local reference folder (not published)/parity-evidence/w3-app-extras/ref/` (reference app) and `dbv/` (DBView), numbered in run order; scripts `r*.mjs` (reference), `d*.mjs` (DBView), import files in `files/`, the exported CSV in `out/`.

Verdicts: **Match** (same flow and result), **Close** (same flow, small differences), **Different** (another flow or structure), **Missing** (DBView has nothing). "Better" is marked where DBView does more than the reference.

## 1. How it was run

| Item | What was done |
|---|---|
| Reference app | `the reference app:5.3.0`, container `ref-w3-extras`, host port 10826, own volume and encryption key file (scratchpad), loopback proxy 18830 that rewrites Origin, Host and Referer to `10825`. Driven headless over CDP (Chromium 1440x900). The PostgreSQL driver was downloaded once by its "Download Driver" link. |
| DBView | Frontend rebuilt into `dist-w3-extras` (`vite build --bypass-lock --mode e2e`), adapter `dbview-e2e-w3extras` on 55471, own home. Real core and real PostgreSQL. |
| Data | PG 55433, database `w3_extras` (9 objects: self-FK categories, unique email and table and column comments on customers, composite key order_items, two indexes on orders, a view, a function, a procedure, a trigger), plus a schema `other` with three tables for the compare run. Dropped at the end. |
| AI | A fake OpenAI-compatible server on 18931 (copy of the round-1 stub). No key, no real model. |
| Reference limits | The Docker image is the web build. Its file upload ("Click upload file") and its export folder button need a native dialog and do nothing headless, so reference import and export could be opened but not finished. Its dashboard chart editor showed an empty chart-type list. Desktop-only settings (terminal, MCP, proxy, CLI) are hidden in this build. |

## 2. Verdict per scenario

| ID | Scenario | Verdict | What happened | Evidence |
|---|---|---|---|---|
| S01 | Table designer: create (columns, key, comment) | Close | Both: tabs, add columns, save, SQL shown, run, table exists in psql. Reference tabs Basic, Column, Index, key toggle in the grid. DBView tabs Columns, Indexes, Foreign keys, Constraints, Options and comments. See difference 5 (DBView output to retest). | ref/21..37, dbv/37..40 |
| S02 | Table designer: edit existing (columns, indexes, comments) | Close | Both open the table with its columns and indexes; DBView also loads comments, defaults, dependencies; edit of a column comment produced one `COMMENT ON` statement. | ref/45..47, dbv/30..36 |
| S03 | Foreign keys in the designer | Different (DBView better) | Reference has no FK editor: a FK is an index of type "Foreign" with no referenced table or actions. DBView edits name, target table, referenced columns, ON DELETE, ON UPDATE. | ref/46, dbv/32 |
| S04 | SQL preview before running | Close | Reference: Save opens a modal with the SQL and a Run button (one step). DBView: SQL preview tab with risks, dependent objects, fingerprint, "I have read the statements" tick, then "Run n statements" (two steps, safer). | ref/35, dbv/35, dbv/39 |
| S05 | DDL of a table | Close | Reference: modal "DDL-orders" with copy (table, FK, indexes, owner). DBView: DDL tab with Copy and Open in console (same objects, no owner). | ref/50, dbv/50 |
| S06 | View: definition and edit | Different | Reference: "Open view" tab (stayed on "Cancel Request" in my run), "Edit view". DBView: View DDL tab and an "Edit as SQL" dialog with the SELECT behind the view and a plan. | ref/52, dbv/51 |
| S07 | Function, procedure, trigger definitions | Close | Reference opens each in an editable highlighted editor tab with save, format, convert, settings. DBView opens a read DDL tab and an Edit as SQL dialog (plain textarea, no highlight). DBView lists 1 trigger, the reference 21 (it shows the internal foreign-key triggers). | ref/53..55, dbv/52, dbv/53 |
| S08 | Import CSV | Close | DBView 4-step wizard (file, target and mapping, rows policy, review with cast report), 3 of 3 rows written, checked in psql. Reference: one dialog (fixed target, file type, upload, Start); not finished headless. | ref/60..63, dbv/60..66 |
| S09 | Import XLSX | Close | DBView: detected xlsx, 2 rows written (checked). Reference lists XLSX and XLS; not finished. | ref/61, dbv/68 |
| S10 | Import JSON | Different (DBView better) | DBView imported a JSON array (2 rows, checked). The reference file types are CSV, XLSX, XLS, SQL only. | ref/61, dbv/67 |
| S11 | Import or run an SQL file | Close | DBView "Run a SQL file": stop or continue, one transaction, 3 statements, 0 failed, rows checked. Reference "Run SQL file" dialog (environment, upload, Start) and import type SQL; not finished. | ref/104, dbv/70, dbv/71 |
| S12 | Export wizard | Close | DBView: 8 formats, delimiter, quote, NULL text, encoding, row limit, columns, formula guard; 207 rows written, file read back, SHA-256 shown. Reference: target, file type, folder button; the folder button did nothing headless. | ref/66..67b, dbv/72..74 |
| S13 | Task list and progress | Different (DBView better) | DBView: Tasks panel with state, rows, log, file, SHA-256, history (6 tasks), Show file. Reference: a bottom "Export progress" strip with "Show all". | ref/103, dbv/75 |
| S14 | Schema compare and structure sync | Different (DBView better) | Both pick a source and a target schema. Reference: next step is one SQL script (create, alter, drop) and Execute. DBView: counted list (11 only in source, 1 only in target, 2 changed), side-by-side details, filters, select objects, direction, Generate script. | ref/71..73, dbv/80..83 |
| S15 | ER diagram | Close | Both: all tables with keys and FK edges, zoom, fit, image export. DBView adds crow's feet, search, minimap, auto layout, PNG and SVG, save and open layouts. The reference shows table and column comments on the cards; DBView does not. | ref/80, dbv/85 |
| S16 | Dashboard: create, grid, refresh | Different | Reference: New Dashboard dialog (name, description, refresh rule none or per minute), then "New Chart". DBView: chart library first, then a dashboard composer (add chart, add note, refresh by hand, on open, every...), grid, Refresh, Edit, PNG, Export, Present. | ref/85..88, dbv/90..97 |
| S17 | Chart from a query | Not run on the reference | DBView: SQL, Run, 9 chart types, axes, series, look, saved and placed on a dashboard. The reference chart-type list was empty, so it could not be compared. | ref/89, ref/90, dbv/91..93 |
| S18 | AI chat and text-to-SQL | Close | DBView panel: provider added and tested ("Connected. 2 models"), question sent, streamed SQL, Copy, Open in new console, Put in the editor, "It was not run", "What was sent", `@` table pin, Attach. The reference full-page chat was only looked at (landing); its behaviour is from round 1. UI and flow only, no real model on either side. | ref/40-state, dbv/110..114 |
| S19 | AI explain, fix, chart suggestion | Not run again | Panel intents exist (Ask, Write, Explain, Optimise, Fix, Rewrite); the chart editor has "Suggest a chart". Round 1 (`app-extras.md`) covers the reference side. | dbv/110, dbv/91 |
| S20 | Settings: appearance | Different | Reference: theme Light, Dark, Dark Dimmed, FollowOS; language; custom font and size; 11 accent colours. DBView: theme (system, light, dark) and window zoom only. | ref/95, dbv/100 |
| S21 | Settings: editor options | Close | Reference ~16 options with a live preview. DBView 17 options (theme, font, line height, tab size, numbers, minimap, wrap, folding, highlight, keyword case, qualified completion, continue after error, table DDL, accept key...) with a live preview and Reset all. | ref/96, dbv/101 |
| S22 | Settings: shortcuts and the list | Close | Both list every command with its key, a default status and a reset. DBView adds search and Change or Remove; 10 rows are marked "not available yet". | ref/97, dbv/102 |
| S23 | Settings: network proxy | Missing | No UI and no app service (not in the bindings; R12 is Designed). Not visible on the reference web build either, so not compared. | dbv/100..104 |
| S24 | Plugin and driver management | Missing | DBView has driver commands only in the CLI (`backend/internal/cli/drivers.go`), none in the app. The reference has a driver picker and "Download Driver" in the connection dialog. No plugin store on either side. | ref/03, dbv/02 |
| S25 | About and updates | Different | Reference: name, version, "Latest version". DBView: version, build, core contract, system, data folder; no update check (R70 is Not planned). | ref/98, dbv/104 |
| S26 | Shell layout and navigation | Different | Reference lands on a full-page Chat with 3 rail items (Chat, Workspace, Dashboard), a right strip (Info, Runtime logs, Saved console, AI) and a bottom export-progress strip. DBView lands on a welcome pane with 10 rail items and the AI panel on the right. | ref/00-home, dbv/00-home |
| S27 | Tree object menus | Close | Table, view, function, procedure, trigger, schema, database, connection menus compared. DBView has more entries (Properties, Rename, Compare, ER, Drop) and lacks Pin, Generate Test Data, Export as SQL file, Copy MCP config. | ref/44, ref/70, dbv/20..28 |
| S28 | Tables folder opens a table list | Missing | Reference double click: tab with name, rows, engine, collate, size, search, ER Model, schema pickers. DBView has no such tab. | ref/12 |
| S29 | Info strip for the selected table | Missing | Reference right strip "Info" shows the selected table's DDL and ER. DBView has none. | ref/100 |

**Counts (29 scenarios): Match 0, Close 14, Different 9, Missing 4, Not run (reference side) 2.**
Close: S01, S02, S04, S05, S07, S08, S09, S11, S12, S15, S18, S21, S22, S27. Different: S03, S06, S10, S13, S14, S16, S20, S25, S26. Missing: S23, S24, S28, S29. Not run: S17, S19.

## 3. Ranked differences (34; the run ended before more could be found)

Severity: blocker (breaks a daily task), major (a common task is missing or needs a workaround), minor. No blocker was found. "File" is the most likely DBView place to change.

| # | What the reference does | What DBView does | Sev | File |
|---|---|---|---|---|
| 1 | Opens on a full-page Chat, 3 rail items, right strip (Info, Logs, Saved console, AI), bottom export strip | Welcome pane, 10 rail items, AI as a right panel, tasks in the status bar | major | `frontend/src/app/shell`, `frontend/src/app/registry.ts` |
| 2 | (Desktop build) network proxy page with test | No proxy setting and no app service (`Settings.TestProxy` absent from bindings) | major | `features/settings/SettingsDialog.tsx`, new backend service |
| 3 | Driver picker in the connection dialog and a "Download Driver" link | No driver list, upload or download in the app (CLI only) | major | `features/connections/ConnectionDialog.tsx`, `backend/internal/app/api/connection.go` |
| 4 | Appearance: Dark Dimmed, language, font name and size, 11 accent colours | Theme and zoom only (R66) | major | `features/settings/SettingsDialog.tsx` |
| 5 | Create table with a key toggle produces `PRIMARY KEY` | In my run the first integer column became `GENERATED BY DEFAULT AS IDENTITY` and the CREATE had no PRIMARY KEY after I clicked the `id` chip in Constraints. Not retested: may be my click, may be a defect | major (verify) | `features/designer/definitionModel.ts`, `planModel.ts` |
| 6 | Double click on a Tables folder opens a table list tab | Nothing; tables only in the tree | major | `features/explorer/nodeMenu.ts`, new view |
| 7 | Full-page AI workspace with chat history sidebar (round 1 and landing) | Right panel only; history behind a button | major | `features/ai/AiPanel.tsx` |
| 8 | Dashboard first: dialog, then "New Chart" inside it | Chart library first, then compose a dashboard | minor | `features/dashboards/ListScreen.tsx` |
| 9 | Source lists 13 chart types (list empty in the web build, not seen) | 9 chart types | minor | `features/dashboards/charts.tsx` |
| 10 | Table menu: Generate Test Data | Not offered | minor | `features/explorer/nodeMenu.ts` |
| 11 | Table menu: Pin | Not offered (R35 Designed) | minor | `features/explorer/nodeMenu.ts` |
| 12 | Table and schema menu: Export as SQL file | Export data has SQL INSERT format; no structure or schema export entry | minor | `features/explorer/nodeMenu.ts` |
| 13 | Connection, schema menus: Copy MCP config | Not offered | minor | `features/explorer/nodeMenu.ts` |
| 14 | Designer: "Table Copilot" (AI) | None (R54 Designed) | minor | `features/designer/DesignerView.tsx` |
| 15 | Info strip shows the selected table's DDL and ER | None | minor | `frontend/src/app/shell` |
| 16 | Tree and ER cards show table and column comments | Comments are not shown inline in the tree or on ER cards (only in the designer and compare) | minor | `features/explorer/ExplorerTree.tsx`, `features/er/Canvas.tsx` |
| 17 | Function, procedure, trigger open in a highlighted editor tab with save | Read DDL tab plus a plain textarea dialog | minor | `features/explorer/DdlView.tsx`, `features/designer/DdlHost.tsx` |
| 18 | Drag handle reorders columns (also on existing tables) | Move up and down for new tables only; existing columns cannot move (note on screen) | minor | `features/designer/DesignerView.tsx` |
| 19 | Key toggle sits in the column grid | Key is set on the Constraints tab | minor | `features/designer/DesignerView.tsx` |
| 20 | SQL preview Run is one click | Tick plus Run (safer, two extra actions) | minor (intended) | `features/designer/PlanPanel.tsx` |
| 21 | n/a | After apply: "Applied: 3 of 5 steps ran" while all 5 steps say Done; "Review and apply" stays disabled on the preview tab | minor (defect) | `features/designer/PlanPanel.tsx` |
| 22 | New connection allows writes | New connection is read-only, so Design table, Import and others are greyed out with a tooltip until Security is changed | minor (intended, R31) | `features/connections/ConnectionDialog.tsx` |
| 23 | About shows "Latest version" | No update check (R70 Not planned) | minor | `features/settings/SettingsDialog.tsx` |
| 24 | Text-file workspace shortcuts work | 10 shortcut rows say "not available yet" (R65) | minor | `features/settings/ShortcutsPage.tsx` |
| 25 | ⌘K opens the AI assistant, ⌘L a new chat | ⌘K is the command palette, ⇧⌘A and ⇧⌘L for AI | minor | `features/settings/ShortcutsPage.tsx`, `frontend/src/app/registry.ts` |
| 26 | Chat uses the datasource of the open workspace | AI panel showed "No connection" while a connection was active; the person picks it | minor | `features/ai/AiPanel.tsx` |
| 27 | Import: native file picker; export: native folder picker | Web adapter: type a full path (documented on screen). Desktop dialogs not verified here | minor | `features/transfer/files.ts` |
| 28 | Import file types CSV, XLSX, XLS, SQL | CSV, TSV, XLSX, JSON detected; legacy XLS not verified | minor | `features/transfer/ImportWizard.tsx` |
| 29 | n/a (source) | Mapping templates are missing (R37) | minor | `features/transfer/ImportWizard.tsx` |
| 30 | Export progress strip at the bottom, "Show all" | Tasks button in the status bar and a rail item | minor | `features/tasks/TaskCenter.tsx` |
| 31 | Compare: two-step wizard (Previous, Start diff) | One page; script generated after selecting objects | minor | `features/compare/CompareView.tsx` |
| 32 | Compare script is editable before Execute | Script tab; whether it is editable was not checked | minor | `features/compare/PlanPanel.tsx` |
| 33 | ER: lock (interactivity) toggle and Help | Not offered | minor | `features/er/ErView.tsx` |
| 34 | Dashboard: full-screen and a settings gear | Present, Edit; no separate settings | minor | `features/dashboards/DashboardScreen.tsx` |

## 4. Where DBView is already better

- Foreign-key editor (target, columns, actions); one plan panel with risk chips, dependent objects, fingerprint, single-transaction note.
- Import wizard: cast report, duplicate policy, rejects file, dry run, bulk mode, JSON; runs as a task. Export: 8 formats, options, formula guard, SHA-256, file read back.
- Task center with log, history, show file, resume.
- Schema compare with counts, side-by-side details, object filters, direction.
- ER: crow's feet, search, minimap, auto layout, PNG and SVG, saved layouts.
- Dashboards: refresh rules, Present, PNG, Export, Import, AI chart suggestion.
- Editor settings with live preview and Reset all; searchable, rebindable shortcut list.
- Tree hides internal foreign-key triggers and system schemas, shows a Sequences folder; first connection opens in about a second (the reference took 36 s for the first write).
- AI: request inspectable ("What was sent"), `@` table pin and Attach now exist in the panel.

## 5. Not run (and where to resume)

- Reference import and export could not be completed (native file and folder dialogs). Resume with the desktop build, or by calling its HTTP API directly.
- Reference chart editor (empty chart-type list), reference "Create Chart" from a result, reference AI intents (Explain, Optimise, Diagnose) on this build.
- DBView toolbar intents Explain, Optimise, Fix on the console; DBView SQL Server, MySQL and SQLite paths (PostgreSQL only).
- Difference 5 needs a retest of a new table with a PK on DBView; differences 28 and 32 need a quick look.

## 6. Matrix rows

No row was changed. Candidates only: R16 and R22 and R42 and R38 have both sides run but the reference side was not finished (R38) or differs in form (R16, R22, R42), so none meets "both ran and agree". R10 reads Built in the matrix but the app has no driver UI or service (CLI only); R12 is Designed and still absent. Recommend R10 move to Open.
