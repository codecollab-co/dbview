# App core behaviour pass (connections, explorer, SQL console, shortcuts)

Date: 2026-12-02. Agent `parity-app-core`. DBView (frontend built in e2e mode, served by the e2e adapter with the real core) and the reference app (community 5.3.0, web UI) were driven side by side with Playwright against the same PostgreSQL database `parity_app`. Wording is neutral: "the reference app".

Results: **S** same, **B** better, **D** different but acceptable, **W** worse, **M** missing. `W → fixed` means it was worse before this pass and has a test now. Screenshots are in `the local reference folder (not published)/parity-evidence/app-core/shots/` (git-ignored); `ref-*` is the reference app, `dbv-*` is DBView.

## 1. How it was run

| Item | What was done |
|---|---|
| Reference app | `docker run` of `the reference app:5.3.0`, container `the reference app-ref-app`, bound to 127.0.0.1, fresh volume, encryption key file generated under the session scratchpad. **Deviation:** host port 10827, not 10825: another agent's container held 10825. Personal evaluation only; no real credentials, no AI keys. |
| Reference CORS | The reference server rejects API calls whose `Origin` is not `http://127.0.0.1:10825` or `http://localhost:10825` (403). A small loopback proxy on 10828 rewrote `Origin` and `Host`; the reference browser used the proxy. Nothing else was changed. |
| Reference driver | The image has no PostgreSQL JDBC jar, so "Download Driver" ran once before the first test (needs internet). |
| Databases | PostgreSQL 18 on 55433 (database `parity_app`: customers, `orders` 10 000 rows, `big` 1 000 000 rows with key, `t`, `no_key`, a view, a function, `types_all` with many column types, `long_cells` with a 5.4 MB text and a 400 KB binary, `"Mixed Case"`, a sequence). The reference app reached it through `host.docker.internal`. An SSH server container `parity-app-ssh` served the tunnel scenarios. `the owner's own Postgres container (port 55432)` was not touched. |
| Drivers | Playwright 1.65 in a scratch project under `the local reference folder (not published)/parity-evidence/app-core/`, attached to two persistent Chromium windows over CDP. The reference app was driven with fixed pixel positions (its Ant Design markup has no stable roles); DBView with roles and test ids. |
| Limits | MySQL spot check, the reference side of tree search, table detail, DDL view and saved queries, the reference side of delete and edit persistence, and the production confirm on the reference side were not run (section 4). |

## 2. Scenarios

### Connections (R01 to R06, R11)

| ID | Scenario | Result | Why | Evidence |
|---|---|---|---|---|
| APP-01 | Create a PostgreSQL connection | S | both: pick type, fill fields, save. The reference first needs its driver downloaded. | ref-04-conn-dialog |
| APP-02 | Test: success, wrong password, wrong port, wrong host | B | DBView shows steps with timings (connect 81 ms, ping, server version) and a plain message plus hint for each failure, about 60 ms. The reference shows a toast on success (687 ms), a clear message for a wrong password, and "null : no message." / "nohost.invalid : no message." for a wrong port or host. | dbv-36, ref-41 |
| APP-03 | Edit a connection | S | both open prefilled with the password blank. DBView says "leave empty to keep the saved one". Saving an edit was not compared on the reference side. | ref-41-edit-dialog |
| APP-04 | Duplicate a connection | M → fixed → built on the core call (wave 2, ui-nav) | the reference has "Copy Data Source". The menu item "Duplicate connection…" now calls the core's `DuplicateConnection`: the copy is "Copy of X", keeps the group and copies the saved password and tunnel password, so it opens without asking; its edit dialog opens at once. e2e `nav-groups` duplicate. | ref-12-conn-ctx-menu, dbv-54-conn-menu |
| APP-05 | Close an open connection | M → fixed | menu item "Close connection" added (shown while the connection is open). | dbv-54-conn-menu |
| APP-06 | Delete a connection | not compared | DBView has a confirm dialog (existing e2e); the delete flow was not run on the reference side. | |
| APP-07 | Groups: new group, move to group, drag | M → fixed (wave 2, ui-nav) | the reference has "New group" and "Move to". DBView now has groups on the core's group calls: new, rename, colour, delete, fold (kept across a reload), drag a connection onto a group, drag to reorder, and *Move to group* in the menu. e2e `nav-groups`. | ref-12-conn-ctx-menu |
| APP-08 | Colour | W → fixed | 8 swatches on DBView; but every new connection defaulted to blue, so two looked the same. Fixed: a new connection takes the first colour no saved connection uses. | |
| APP-09 | Environment label | B | DBView: Development / Test / Production with a badge in the tree and the status bar and a production banner on consoles. The reference has TEST / RELEASE only. | |
| APP-10 | SSH tunnel: test and open | S | both reach the database through the SSH server; DBView opened the saved connection in 224 ms and shows a lock icon and a status dot. The reference test took 2.4 s. | ref-42, ref-44, ref-45, dbv-36 to dbv-41 |
| APP-11 | SSH test with a password typed but not saved | W | DBView says "The SSH server rejected the login" because the test call has no field for the typed tunnel secret. The reference tests with it. Needs the core (Needs). | dbv-38 |
| APP-12 | Trust prompt for an unknown SSH server | W → fixed | the prompt was clipped inside the dialog body. It now scrolls into view. Not re-checked by eye against a real host key prompt. | dbv-37 |
| APP-13 | Supported database types | D | DBView lists the 6 types that have a driver; the reference lists about 68. | |
| APP-14 | Dialog height across tabs | W → fixed | the DBView connection dialog changed height with every tab; it now has one height. | |

### Explorer (R13, R15, R22)

| ID | Scenario | Result | Why | Evidence |
|---|---|---|---|---|
| APP-15 | Tree: what is listed | W → fixed (wave 2, ui-nav) | the tree lists every database of the server (PostgreSQL, MySQL, MariaDB), schemas (none on MySQL and MariaDB), and folders with counts for tables, views, materialized views, functions, procedures, triggers, sequences and types, each with its own icon; system databases and schemas can be hidden; 10 500 tables stay smooth (virtualised). PostgreSQL other databases are shown but not queryable (said in the menu). e2e `nav-tree`. Consoles folder: saved queries have their own panel. | ref-33, dbv-12 |
| APP-16 | Tree search | S | `ord` leaves public > Tables > orders on DBView. The reference side was not run. The empty-result hint ("Open a connection to search its tables.") was wrong when connections were open: fixed. | |
| APP-17 | Tree after a reload | W → fixed (wave 2, ui-nav) | the expanded nodes are saved with the workspace and reopened after a reload (e2e `nav-tree` reload). | dbv-34-after-reload |
| APP-18 | Column row with a long type | W → fixed | "timestamp with time zone" pushed the column name out of the row. | |
| APP-19 | Table menu | D | DBView: Open data, New console with SELECT, Show columns, Copy name. The reference table menu was not captured. | dbv-33-show-columns |
| APP-20 | Table detail: indexes, keys, stats | W | DBView shows columns and key only (the core's `GetTable` returns nothing else). Reference side not run. | |
| APP-21 | DDL view of an object | M | no core call yet. Reference side not run. | |

### SQL console and results (R23 to R28, R33, R34)

| ID | Scenario | Result | Why | Evidence |
|---|---|---|---|---|
| APP-22 | Run the statement at the cursor, run all | S | multi-statement runs give one result tab per statement on both sides; the reference adds an Output log. | dbv-16-multi-all |
| APP-23 | Stop a long query | S | DBView 222 ms, state "Cancelled", next query runs; the reference 298 ms. | dbv-21-stopped |
| APP-24 | Time to first rows, 1M-row table | B | DBView: 15 to 50 ms for the first 500 rows (streamed). Reference: 205 to 747 ms for 1 000 rows. | |
| APP-25 | Row count text | D | DBView shows "500+ rows · loading…" while the cursor is open and "1 rows" in the status bar and tabs (fixed: "1 row"). The reference shows "Total: N+" after a jump to the last page. | |
| APP-26 | Paging | W | DBView paged mode: first page in 9 ms, 200 rows a page, Previous / Next only. The reference has a page-size list and a jump to the last page. Page size is a setting in DBView; a total needs a count call. | dbv-22-paged, ref-33-lastpage |
| APP-27 | Pin a result tab | S | the pinned tab survives new runs on both sides. | |
| APP-28 | Local filter and sort | M → fixed | the reference has per-column filter and sort. DBView had none. Now: "Filter loaded rows" box, "Sort by" list, double click on a header. It works on the first 20 000 loaded rows only and says so ("N of M loaded rows"); off while editing. A server-side filter stays Open. | dbv-51-fit-filter |
| APP-29 | Copy as | M → fixed | the reference copies a row as Insert / Update / Where / IN values and as TSV variants. DBView had TSV only. Now a right-click menu: Copy, with headers, CSV, JSON, Markdown, IN list. INSERT / UPDATE / WHERE stay Open (they need the table name of the result). | ref-26-copy-as, dbv-52-copy-menu |
| APP-30 | Long cell | W | DBView transfers a 5.4 MB cell in 111 ms because the core shortens it; the reference took 4.6 s but shows the whole value with its size. Now the grid shows "… [5.15 MB]" and the viewer says how much of what is shown. The full value still cannot be fetched (Needs). | ref-38, ref-39, dbv-30-cell-viewer |
| APP-31 | History | W | the status "ok" was drawn red because the screen tested for `done` and the core sends `ok`; cancelled is now grey. A streamed query's duration includes the time its cursor sat open (15.4 s for a 19 ms query): core. | dbv-26-history |
| APP-32 | Saved queries ("consoles" folder) | M → fixed (wave 2, ui-nav) | the core has saved queries now: save from the console (⌘S, name and folder, overwrite on a name clash), a panel with folders, scope and search, rename, move, delete, open in a console. e2e `nav-saved`. | |
| APP-33 | Reopen and restore tabs | D | DBView restores tabs and SQL after a reload but not results; the reference restores more (expanded tree, results). | dbv-34-after-reload |
| APP-34 | Tab menu | M → fixed | the reference: Rename, Pin, Close, Close others, left / right, all, Duplicate, Copy reference, Split. DBView had no menu. Now Rename, Pin, Duplicate, Close, Close others, Close to the right, Close all (closed tabs can be reopened with the shortcut), also by keyboard and middle-click. Split and copy reference stay missing (design has no split). e2e `nav-menus` tab menu. | dbv-53-tab-menu |
| APP-35 | Run again while a streamed result is still open | W → fixed | the toolbar showed Stop instead of Run, and Run all was disabled, until Stop was pressed. Run is always there now; a new run cancels the open cursor of the result it replaces. | dbv-42-run-while-streaming |
| APP-36 | Status bar after a run | W → fixed | it showed the counts of a pinned older result; it now follows the newest run. | |
| APP-37 | Syntax error, missing table | B | DBView: a message, a Details disclosure, "Fix with AI", "Copy details", in the result area. The reference writes the database text to its Output log. | dbv-43, dbv-44, ref-46 |
| APP-38 | Empty result, write statement | S | "0 rows in 3 ms" with the column headers; "0 rows affected in 10 ms". | dbv-45 |
| APP-39 | Grid column widths | W → fixed | fixed 100 to 190 px widths cut off timestamps and 32-character values. Columns now fit their header and the first 50 values (48 to 360 px). | dbv-51-fit-filter |
| APP-40 | Rail icons | W → fixed | the buttons in the left rail were squeezed to 8 x 18 px by padding. | dbv-01b-rail-zoom, dbv-50-rail-fixed |
| APP-41 | Console toolbar at 1440 px | D | "Transaction" wraps to a second line. Not changed. | |
| APP-42 | Production confirm, read-only block | not compared | DBView: both covered by the existing e2e. Reference side not run. | |

### Shortcuts and settings (R66 to R68)

| ID | Scenario | Result | Why | Evidence |
|---|---|---|---|---|
| APP-43 | Run, run all, stop | D | DBView ⌘Enter, ⌘⇧Enter, ⌘. (checked); the reference runs with ⌘R. | |
| APP-44 | List of shortcuts | M → fixed | the reference has an editable shortcut table with Reset All. DBView had none. Settings now has all 42 rows, rebindable with conflict handling, Remove, Reset and Reset all; a new binding works at once (wave 2, ui-nav; e2e `nav-settings`). | ref-35 |
| APP-45 | Editor settings | W → fixed (wave 2, ui-nav) | Settings > Editor has the core's 17 options with a live preview and Reset all; Data has rows per page and the preview limit. Accent colour and language stay missing (R66). | ref-36, ref-37 |

### Measurements

| ID | What | DBView | Reference app |
|---|---|---|---|
| PERF-01 | Reload to a usable restored UI | about 250 ms | about 5.7 s |
| PERF-02 | First rows, `SELECT * FROM big` | 15 to 50 ms (500 rows) | 205 to 747 ms (1 000 rows; one cold run 1.6 s) |
| PERF-03 | JS heap after the run | 27 MB | 146 MB |
| PERF-04 | Scroll, 60 wheel steps of 400 px | 60 fps; p50 16.7 ms, p95 16.8 ms, no frame over 33 ms | not measured: its grid was not on screen in the run |

Counts (45 scenarios): **same** 8, **better** 4, **different but acceptable** 6, **worse** 16 (8 fixed in this pass, 8 still open: APP-11, 15, 17, 20, 26, 30, 31, 45), **missing** 9 (6 fixed, 3 still open: APP-07, 21, 32), **not compared** 2 (APP-06, 42). Two of the open worse items are half fixed (APP-30, 31); the rest of each needs the core.

## 3. Fixes made

| Fix | Files | Test |
|---|---|---|
| Rail icon padding | `styles/shell.css` | e2e `rail icons keep a usable size` |
| History colours | `lib/format.ts`, `HistoryPanel.tsx` | `tests/format.test.ts`; e2e `history colours …` |
| Status bar newest result, "1 row" | `App.tsx`, `ResultsPanel.tsx`, `lib/format.ts` | `tests/format.test.ts`; e2e `status bar says "1 row" …` |
| Column rows with long types; tree hint | `ExplorerTree.tsx` | e2e `tree column rows keep the name …` |
| Grid column fit | `grid/gridModel.ts`, `DataGrid.tsx` | `tests/gridModel.test.ts` (`fitColumnWidth`) |
| New-connection colour | `connections/schema.ts`, `ConnectionDialog.tsx` | `tests/forms.test.ts`; e2e `a new connection gets a colour …` |
| Duplicate and Close connection | `ExplorerTree.tsx`, `ConnectionDialog.tsx`, `state/ui.ts`, `Dialogs.tsx` | e2e `duplicate a connection and close an open one` |
| Tab menu | `App.tsx`, `state/workspace.ts` | `tests/workspace.test.ts`; e2e `tab menu closes others and all` |
| Local filter and sort | `results/localView.ts`, `ResultView.tsx`, `DataGrid.tsx` | `tests/localView.test.ts`; e2e `filter and sort the loaded rows` |
| Copy as | `lib/copyAs.ts`, `DataGrid.tsx` | `tests/copyAs.test.ts`; e2e `copy as CSV, JSON and an IN list …` |
| Size of a shortened cell | `lib/format.ts`, `DataGrid.tsx`, `Dialogs.tsx`, `ResultView.tsx` | `tests/format.test.ts`; e2e `a shortened cell says how big it really is` |
| Run while a streamed result is open | `ConsoleTab.tsx`, `state/consoles.ts` | e2e `a new run replaces a streamed result …` |
| Shortcut list in Settings | `Dialogs.tsx` (snapshots `settings-dark.png`, `settings-light.png` updated) | `more.spec.ts` snapshot |
| Connection dialog height, trust prompt scroll | `styles/shell.css`, `TrustPrompt.tsx` | e2e `the connection dialog keeps its height across tabs` (the scroll has no test) |

## 4. Not run, and Needs

Not run: MySQL spot check; reference side of tree search, table detail, DDL view, saved queries, delete and edit persistence and the production confirm; scroll smoothness on the reference side.

Needs from the core (no backend edits were made):

- a row count call with an "estimate" flag (paging total, last page);
- a call that returns the full value of one cell, with its size (viewer, download);
- DDL, indexes, keys and stats for a table;
- saved queries; connection groups and moving connections; pinned tables;
- format SQL and explain;
- functions, procedures and triggers lists, and the catalog list in the UI session;
- the tunnel secret in the connection test request;
- copying the secrets of a saved connection when duplicating it;
- the statement time, not the cursor's lifetime, as the history duration;
- editable shortcuts and editor settings in the settings service.
