# Wave 3 app core parity audit

Date: 2026-12-02. Agent `w3-app-core`. Audit only: no code changed. Reference app (community 5.3.0, Docker) and DBView (current frontend built into `dist-w3-core`, real core through the e2e adapter) were driven headless at 1440x900 against the same PostgreSQL database content (`w3_core`, a copy of the demo shop). Wording is neutral: "the reference app". Evidence: `the local reference folder (not published)/parity-evidence/w3-app-core/shots/` (`ref-NN-*` and `dbv-NN-*`; same NN = same scenario; screenshots stay out of the repo).

No parity matrix row was changed. Rows R23 and R24 were already Passing and this run did not contradict them (run selection matched, multi-statement result tabs are close). No other row has both sides run to the same behaviour.

## 1. Rig

| Item | How |
|---|---|
| Reference app | `docker run -d --name ref-w3-core -v ref-w3-core-data:/root/.the reference app -e the reference app_COMMUNITY_ENCRYPTION_KEY=<openssl rand -base64 32> -p 127.0.0.1:10825:10825 --add-host host.docker.internal:host-gateway the reference app:5.3.0`. The image exits at start without an encryption key. With host port 10825 free no Origin/Host proxy is needed. PostgreSQL needs "Download Driver" once in the connection dialog. It saw `host.docker.internal:55433`. |
| DBView | `vite build --bypass-lock --mode e2e --outDir dist-w3-core`, `go build -tags e2e -o backend/bin/dbview-e2e-w3core ./cmd/dbview-e2e`, run from `frontend/` with `-addr 127.0.0.1:55470 -web dist-w3-core`. Two saved connections: `w3 pg` (default access mode, which is read-only) and `w3 pg rw` (Full access). |
| Driving | Playwright over CDP to two headless Chromium windows. Reference: coordinates and `.ant-*` locators (no roles). DBView: roles. The reference's inline edit through synthetic input was flaky (see W3-22). |
| Cleanup | containers, volume, adapter, browsers, `dist-w3-core`, the e2e binary and `w3_core` removed at the end. |

## 2. Scenario verdicts (34)

Verdict: Match, Close, Different, Missing, Not run. "Better" is noted where DBView is ahead.

| ID | Scenario | Verdict | Evidence |
|---|---|---|---|
| W3-01 | First launch and empty state | Different (reference opens on an AI chat page with a left rail of Chat / Workspace / Dashboard; DBView opens on Explorer with a welcome state) | ref-00, dbv-00 |
| W3-02 | New connection entry and database type list | Different (reference: "+" menu with a searchable submenu of about 40 types; DBView: modal with 6 tiles) | ref-04a/04b, dbv-04 |
| W3-03 | Connection form fields | Different (reference: one form with Name, Env, Host, Port, Authentication, User, Password, Database, editable JDBC URL, Driver, SSH, Advanced; DBView: 4 tabs, no URL field) | ref-05, 05b, dbv-05, 05b-05d |
| W3-04 | Test connection | Close, DBView better (steps and timings vs a toast) | ref-06, dbv-06 |
| W3-05 | Save connection, first open | Different (reference opens and expands the connection; DBView leaves it collapsed, "Nothing open") | ref-07, 08, dbv-07, 08 |
| W3-06 | Explorer tree: databases, schemas, folders | Close (DBView adds matviews, sequences, types, counts, hides system schemas; reference shows table comments inline and a "9 of 9" count; row height 24 vs 28) | ref-09 to 11, dbv-10, 11 |
| W3-07 | Tree context menus | Close (reference: Pin, Edit Table, Export as SQL file, Generate Test Data, Copy MCP config, Editor source; DBView: Properties, Rename, Copy qualified name, ER, Compare, Colour, Watermark, Duplicate) | ref-12 to 12e, dbv-12 to 12e |
| W3-08 | Open table data tab | Different (reference: 3 compact rows; DBView: 4 toolbar rows, two Refresh buttons; opens in 40 ms vs 251 ms) | ref-13, dbv-13 |
| W3-09 | Tab menu | Close (reference also has Split right/down, Copy reference, Close to left) | ref-14, dbv-14 |
| W3-10 | Cell menu and copy as | Different (reference: Row detail, View/Edit, Copy, Paste, Set NULL, Clone row, Delete row, Copy row as Insert / Update / Where / IN / TSV; DBView round-1 menu: Copy, CSV, JSON, Markdown, IN) | ref-15, 15b |
| W3-11 | Export entry | Different (reference: dropdown, xlsx / CSV / INSERT SQL, all rows or current page, one click; DBView: dialog with 8 formats and options, needs a typed full path) | ref-16, dbv-16 |
| W3-12 | Paging, page size, total | Different (reference: page jump, size list 10 to 100000 with "Set as default", "Total: 1000+"; DBView: 200 rows per page, explicit "Count rows") | ref-17, dbv-13 |
| W3-13 | Column filter and sort | Different (reference: per-header value list with counts and server ORDER BY; DBView: one filter box and a sort select over loaded rows) | ref-19, 20, dbv-13 |
| W3-14 | Console layout and toolbar | Different (reference: one toolbar row with connection / database / schema pickers; DBView: two rows, 11 buttons, editor is 485 px tall) | ref-22, dbv-22 |
| W3-15 | Console from the empty state | Different (DBView "New console" opens with "Pick a connection" even with a connection selected and open; the tree menu "New console here" binds correctly) | dbv-26 (first run), dbv-22b |
| W3-16 | Autocomplete | Not run on DBView; reference proposed keywords and functions but no columns after `o.` (alias) | ref-23, 24 |
| W3-17 | Run all, multiple results | Close (both: one result tab per statement; reference adds an Output log tab, DBView shows the failed statement as its own tab) | ref-26, dbv-26 |
| W3-18 | Run selection | Match (only the selection runs, one result tab) | ref-31, dbv-31 |
| W3-19 | Error display | Different (reference: red line in the Output log with "AI Diagnose"; DBView: message, Details, Fix with AI, Copy details in the result area. DBView clearer) | ref-26, dbv-27 |
| W3-20 | History | Different (reference: "Runtime logs" right dock with cards; DBView: History rail page with status / kind / time / connection filters and a per-console History tab. DBView richer) | ref-28, dbv-29, 30 |
| W3-21 | Saved queries | Different (reference: Cmd+S saves silently and lists it in a "Saved console" tree; DBView: Cmd+S asks for a name, list with search and scope filter) | ref-29, 30, dbv-30, 31 |
| W3-22 | Structure tabs and table designer | Different, DBView better (Columns, Indexes, Foreign keys, Constraints, Options, SQL preview vs Basic / Column / Index) | ref-33, dbv-33 |
| W3-23 | Inline edit, preview | Different (reference: edit cell, preview opens an editable SQL modal, a failed submit shows a red bar; DBView: Edit mode, preview with "1 of 1 row match" and a concurrency-safe WHERE) | ref-35 to 39, dbv-34 to 36 |
| W3-24 | Commit | Not compared: DBView commit verified in the database (row changed); the reference commit was not reproduced headless (its error path was: type error shown in a bar) | dbv-37, ref-37 |
| W3-25 | AI panel open | Close (both: right dock with new chat, history, settings; reference works without a key, DBView asks for a provider) | ref-47, dbv-47 |
| W3-26 | AI `@` table mention | Different (reference: `@` opens a picker; DBView: "No table matches." with a connection chosen, for `@` and `@cat`, although shop tables exist) | ref-48, dbv-50, 51 |
| W3-27 | AI chat list | Close (history icon in both; reference list was empty, DBView list not exercised without a reply) | ref-49 |
| W3-28 | Settings pages | Different (reference: full page, Basic / Editor Settings / Shortcut / About; theme with 4 previews, language, font and size, 11 accent colours. DBView: modal, Appearance / Editor / Shortcuts / Data / About; theme and zoom only) | ref-51 to 54, dbv-51 to 54b |
| W3-29 | Shortcuts | Close (DBView 42 editable rows with search, conflict handling; reference grouped list with Reset. Keys differ: run ⌘R vs ⌘Enter, AI ⌘K vs ⇧⌘A; ⌘T, ⌘W, ⌘1 to ⌘3, ⌘, agree) | ref-53, dbv-53 |
| W3-30 | Theme switch | Close (both switch live, both include follow-system; reference has 4 themes and accent colours) | ref-55, 56, dbv-55, 56 |
| W3-31 | Command palette and search | Different, DBView better (reference: tree search box only; DBView: palette over commands and objects of all connections) | dbv-57, 58 |
| W3-32 | Window layout, splitters, reload | Close (both drag the explorer splitter and restore tabs after reload; DBView also keeps the splitter width; DBView has a results splitter) | ref-60, 61, dbv-60, 61 |
| W3-33 | Status bar | Different (reference: result line plus Average / Count / Sum of the selection; DBView: connection, environment, mode, rows and ms, but "No connection selected" until a console or table is the active tab) | ref-13, dbv-08, 13 |
| W3-34 | Cell viewer for a large value | Different (reference: side panel with Record / Value / Aggregates; DBView: modal showing the full 42 KB, its size, Copy, Save to file) | ref-64, dbv-63 |

Counts (34): Match 1, Close 11, Different 20, Missing 0, Not run or not compared 2. Missing rows appear below as individual differences (Pin, Split, Generate Test Data, selection statistics).

## 3. The 40 most important differences (ranked)

Format: reference / DBView / severity / likely file. Files are guesses from the folder layout under `frontend/src/features/`.

1. **AI `@` table picker finds nothing** (W3-26). Ref `@` lists tables. DBView: "No table matches." for `@` and `@cat` with a connection chosen. Major. `features/ai` composer.
2. **New console from the empty state and rail has no connection** (W3-15). Ref console is bound to the clicked database. DBView "New console" opens "Pick a connection" with `w3 pg` selected and open, and the first run says "Pick a connection to run on". Major. `features/editor` / `state/consoles.ts`.
3. **Save does not open the connection** (W3-05). Ref opens and expands it. DBView shows "Nothing open". Major. `features/connections`.
4. **Connection form shape** (W3-03). Ref one scrolling form with URL, Authentication, Driver, SSH, Advanced properties. DBView 4 tabs, no URL or connection-string paste. Major. `ConnectionDialog.tsx`.
5. **Database types** (W3-02). Ref about 40 in a searchable submenu. DBView 6. Major (known R11; needs drivers). `ConnectionDialog.tsx`, registry.
6. **Per-column filter and sort** (W3-13). Ref header icons: value list with counts, sort re-queries with ORDER BY. DBView one box plus a select over loaded rows. Major. `features/grid`, `results/localView.ts`.
7. **Total row count and last page** (W3-12). Ref "Total: 1000+", jump to last page, size list to 100000, "Set as default". DBView "Count rows" button, sizes to 5000. Major. `features/results`.
8. **Table tab toolbar stack** (W3-08). Ref 3 rows. DBView 4 rows with two Refresh buttons and filter / find / sort / Columns / Copy / Export / Chart / Row detail / Edit; wraps to 5 rows when the AI dock is open. Major (density, the owner's goal). `features/results/ResultView.tsx`.
9. **Export is a form that needs a typed path** (W3-11). Ref one-click dropdown, all or current page. DBView dialog with "Type the full path"; wording "Query query result" for a table tab. Major. `features/transfer`, `Dialogs.tsx`.
10. **Settings depth** (W3-28). Ref theme previews, language, font, accent colours (R66 Open). DBView theme and zoom only. Major. `features/settings`.
11. **Pin tables** (W3-07). Ref menu has Pin (R35). DBView none. Major. `features/explorer`.
12. **Selection statistics** (W3-33). Ref Average / Count / Sum for selected cells. DBView none. Minor. `grid`, status bar in `App.tsx`.
13. **Status bar context** (W3-33). DBView "No connection selected" while the tree has an open selected connection (dbv-08, dbv-13). Minor. `app/shell`.
14. **Tab title** (W3-08). Ref "orders[w3 pg]". DBView "orders" only, so same names on two connections look alike. Minor. `state/workspace.ts`.
15. **Console toolbar** (W3-14). Ref one row with icon buttons and connection / database / schema pickers. DBView two rows of labelled buttons (Run statement, Run all, Streamed, Paged, Explain with AI, Optimise with AI, Fix with AI, Format, Explain, Explain analyze, Save query, Edit SQL, Manual transaction, Begin). Minor. `ConsoleTab.tsx`.
16. **Editor and results split** (W3-14). Ref editor about 380 px, results below. DBView editor 485 px, results 250 px, so a 5-row result needs scrolling. Minor. `ConsoleTab.tsx` default split.
17. **Console result carries WHERE / ORDER BY with table placeholders** (W3-17). DBView shows "status = 'open' and total > 100" boxes on a console result. Minor. `ResultView.tsx`.
18. **Row detail and copy-row-as** (W3-10). Ref: Insert / Update / Where / IN SQL, Clone row, Set NULL, Paste, Delete row. DBView: Copy, CSV, JSON, Markdown, IN. Minor (R28 partly Open). `lib/copyAs.ts`, `DataGrid.tsx`.
19. **Large value viewer shape** (W3-34). Ref inline side panel (Record, Value, Aggregates) that keeps the grid visible. DBView modal. Minor. `Dialogs.tsx`.
20. **Save query** (W3-21). Ref Cmd+S saves without a prompt and lists it by tree. DBView prompts name, folder, scope. Minor (DBView richer). `features/history`/saved.
21. **Run key** (W3-29). Ref ⌘R runs all, ⌘Enter current. DBView ⌘Enter statement, ⇧⌘Enter all. Minor. `shortcuts`.
22. **Tab menu extras** (W3-09). Ref Split right / down, Copy reference, Close to the left and right. DBView no Split or Copy reference. Minor. `App.tsx`.
23. **Tab overflow dropdown** (W3-09). Ref chevron lists all open tabs. DBView none seen. Minor. `app/shell`.
24. **Generate Test Data, Export as SQL file, Edit Table** (W3-07). Ref table menu has them (the last is "Design table" in DBView, disabled on read-only). Minor. `ExplorerTree.tsx`.
25. **Schema and connection menu extras** (W3-07). Ref: Copy MCP config, Editor source, Structure synchronization. DBView: Compare schemas, ER (better). Minor.
26. **Tree density** (W3-06). Ref 24 px rows, DBView 28 px. Minor. `styles/shell.css`.
27. **Table comments in the tree** (W3-06). Ref shows the comment beside each table. DBView none. Minor. `ExplorerTree.tsx`.
28. **Menu icons** (W3-07). Ref menus carry icons. DBView text only. Minor.
29. **Right-hand dock for logs, saved consoles, DDL info** (W3-20). Ref icon strip: Info (DDL of the selected table), Runtime logs, Saved console, AI. DBView separate rail pages; no DDL info dock. Minor. `app/shell`.
30. **AI panel header is four native selects** (W3-25). Ref: compact composer with a model chooser and a scope menu (Global / DataSource / Files). DBView stacks provider, model box, connection and mode selects above an intent select. Minor. `features/ai`.
31. **AI without a key** (W3-25). Ref chats at once. DBView needs a provider (R72 out of scope). Minor.
32. **Console error place** (W3-19). Ref keeps a persistent Output log. DBView shows the last error per tab only. Minor.
33. **First screen** (W3-01). Ref starts on AI chat. DBView on Explorer. Minor, not a defect.
34. **Result mode concept** (W3-14). DBView exposes Streamed / Paged toggles; ref has none. Minor. `ConsoleTab.tsx`.
35. **Autocomplete** (W3-16). Not run on DBView. Open. `features/editor`.
36. **Reference commit not reproduced** (W3-24). Open: repeat with real mouse input.
37. **Designer type label** (W3-22). `currency` shows "Fixed-length text (character(1))" with size 3. Minor bug. `features/designer`.
38. **Light theme accents** (W3-30). Ref 11 accent colours, 4 themes. DBView 3 themes, one accent. Minor. `features/settings`.
39. **Explorer search key** (W3-31). Ref ⌘F searches the tree. DBView ⇧⌘O. Minor.
40. **Zoom** (W3-28). Ref has font size only; DBView zoom buttons. No gap; kept for completeness.

## 4. Where DBView is already better

Test steps with timings and server version; concurrency-safe edit preview ("1 of 1 row match", WHERE with old value); full table designer with SQL preview; History with filters; command palette over objects of every connection; Fix with AI in the result area; Save to file and size in the cell viewer; extra tree folders and counts; environment badge, read-only lock and mode in the status bar; opens a table in 40 ms (reference 251 ms for 1000 rows); explorer width and open tabs survive a reload.

## 5. Not run

Connection groups and drag (round 1 covers DBView, reference not repeated), autocomplete on DBView, the reference's successful inline commit, AI answer streaming (no provider key, by rule), MySQL/MariaDB/SQLite, Dashboard and ER screens, dark/light axe checks.
