# Status: w2-ui-nav (wave 2, round 2)

Navigation side of the frontend on the new backend calls. Files owned: `frontend/src/features/{explorer,connections,settings,history,palette}`, `app/shell`, `app/registry.ts`, `app/keys.ts`.

## Done
- Registry (`app/registry.ts`): rail items, tab views, node actions, status items, DDL entry points (`ddl.openDesigner/openPlan`), export entry, notifier. Other agents plug in through it; nothing else imports their screens.
- Key registry (`app/keys.ts`): commands, bindings in `Mod+Shift+K` form, capture-phase handler, record mode, conflicts. `state/commands.ts` registers the built-ins under the core's shortcut ids.
- Explorer tree: all databases, schemas (none on MySQL/MariaDB), folders by object kind with counts and icons, virtualised (10 500 tables checked), per-node refresh, expansion kept across reload, system toggle, filter plus server search (names and columns) shared with the palette, keyboard (arrows, Home/End, Enter, F5, menu key). PostgreSQL other databases are shown but not queryable; the menu says so.
- Context menus per node kind (open, new console here, copy name and qualified name, refresh, DDL, properties, colour, move to group, watermark, connection actions). Design and destructive entries go through the registry; read-only connections grey them with the reason.
- Table detail tab (Columns with comments, Indexes, Foreign keys with links, Constraints, DDL, Info) and DDL view tab.
- Groups (create, rename, colour, delete, fold, drag to move and reorder, move-to-group menu) on the core calls. Connection dialog: group, credential kind (password, AWS RDS IAM, Azure Entra), driver options, tunnels, TLS, test with steps and unsaved SSH password (F8 hint), duplicate through the core (copies secrets), watermark.
- Saved queries panel (folders, scope, search, rename, move, delete, overwrite on clash), History panel (search, status, kind, time, connection, real durations, re-run, copy, open in console, paging).
- Settings: Appearance, Editor (17 options, live preview, reset), Shortcuts (42 rows, rebind, conflicts, remove, reset), Data, About. Command palette (commands with keys, saved queries, server-searched objects, recents). Status bar (connection, environment, mode, tunnel dot, tasks slot). Tab menu (rename, pin, duplicate, close family).
- Real bug found and fixed on the way: Go leaves empty lists out of the JSON, so `indexes[].include` crashed the Indexes tab; `api/nav.ts` now fills every list.
- Tests: vitest 322 passed (35 files; mine: treeModel, navKeys, navModels, workspace additions). Playwright `nav-*.spec.ts` (headless, port 55461, real PG, MySQL, MariaDB): 49 passed: tree, menus, groups, saved and history, settings, palette and status bar, screenshots in both themes with axe (no violations). Screenshots read by eye in `frontend/test-results-nav/shots/`.
- Older specs adapted: `more.spec` (one more arrow level, settings snapshots), `parity-core` (duplicate now the core's), `workflow` (exact names). The fake core (`api/fake.ts`) now serves schema, tables and table info for the tree.
- Parity: R01, R03, R07 set to Built; findings APP-04, 07, 15, 17, 32, 34, 44, 45 and gaps G4, G8, G10 updated in `parity-runs/app-core.md` and `app-extras.md`. User guide: sections 3.2 and 3.13.

## Self-seeding nav suite (added at pause) and where to resume
- `frontend/tests/e2e/nav-seed.ts` (globalSetup) drops, then creates and seeds `w2_ui_nav` on PG 55446 (shop, audit, bulk with 10 500 zero-padded tables `t00001`..`t10500`) and `w2_ui_nav_a` / `_b` on MySQL and MariaDB; `nav-teardown.ts` (globalTeardown) drops them. Both are wired in `playwright.nav.config.ts`. The seed SQL was rebuilt from the specs and the old screenshots, not dumped from the first database.
- First clean run (after dropping everything): 47 passed, 2 failed. Two fixes were made after it and NOT re-run: (1) bulk tables are now zero-padded so `t10500` sorts last (the core sorts by name); (2) `HistoryPanel` now reloads when consoles change while it is open (the history test saw 1 row instead of 2).
- Resume: run `pnpm exec playwright test -c playwright.nav.config.ts` twice in a row from clean (headless, port 55461, outDir `test-results-nav`), expect 49 passed both times and 0 `w2_ui_nav*` databases left; fix whatever still fails. Not proven yet: the repeatability the orchestrator asked for.

## Open
- Not mine, failing in the old specs: `parity-core` (sort bar, copy as JSON, cell note, streamed run), `workflow` (row-count text and the Run button name). They test the results and console screens, which `ui-work` changed.
- R66 (accent colour, font name, language) is not built. Watermark is kept by the app (`navPrefs`), not by the core, because the core has no field and JDBC option lists would refuse it.
- Palette and tree search only look at open connections.
- Not checked: the desktop window (WKWebView) by eye; only no `requestIdleCallback` was kept by code review. MySQL/MariaDB checked for the tree and cross-database open data only.
- `pnpm typecheck` still fails in other agents' files (ResultView, resultModel, ConsoleTab, dashboards, ExchangeDialogs); `pnpm lint` has errors in `designerModel.test.ts`, `dash-*.spec.ts`, `dashboards/store.ts`; `tokens.test` hex failures were in dashboards and er files at the time. Mine are clean.

## Files touched outside my ownership
`state/workspace.ts` (rename, pin, duplicate, openView), `state/persist.ts` (optional `nav` part), `state/ui.ts`, `api/types.ts`, `api/core.ts`, `api/fake.ts`, `components/ContextMenu.tsx`, `styles/base.css` (menu danger colour), `tests/e2e/{more,parity-core,workflow}.spec.ts` and the two settings snapshots, `_plan_docs` parity and guide files.

## Needs from other agents
- ui-work: update `parity-core` and `workflow` specs to the new results and console screens.
- core: a watermark field on the connection, if the watermark should follow the connection across machines.
