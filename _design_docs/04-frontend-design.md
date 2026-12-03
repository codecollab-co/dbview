# Frontend design

Screens, navigation and behaviour. The look (colours, type, spacing) is in `06-ui-design-system.md`; code structure is in `05-frontend-lld.md`.

**Origin.** The overall layout (rail, explorer, tabbed editor, result panel, side panel) follows the pattern of familiar database clients and was inspired by the reference app and DBeaver. Colours, icons, text, components and code are our own.

## 1. Goals for the experience

| Goal | What it means |
|---|---|
| Quick | Every common action is one click or one shortcut. Nothing blocks the editor. |
| Easy to see | Dense but calm: clear hierarchy, readable grid, restrained colour. |
| Easy to navigate | One tree, one tab strip, one command palette (`Cmd/Ctrl+K`) that reaches everything. |
| Suggestive | The app offers the next sensible step instead of waiting. |
| Safe | Production and write actions are impossible to miss. |
| AI-adaptive | AI is always one step away but never in the way, and never required. |

## 2. Shell

```
┌──┬───────────────────────────────────────────────────────────────────────┐
│  │ [Tab: console 1] [orders ▸ data] [users ▸ design] [+]        ⌘K search │
│R │───────────────┬─────────────────────────────────────┬─────────────────┤
│A │ Explorer      │ Editor                              │ Side panel      │
│I │ ▸ Prod (red)  │                                     │  AI | Terminal  │
│L │   ▾ shop      │                                     │  | Info         │
│  │     ▾ Tables  ├─────────────────────────────────────┤                 │
│  │       orders  │ Results | Messages | Plan | History │                 │
│  │       users   │ grid ...                            │                 │
├──┴───────────────┴─────────────────────────────────────┴─────────────────┤
│ ● Prod / shop / public · read-only · tunnel up · 120 rows · 38 ms         │
└───────────────────────────────────────────────────────────────────────────┘
```

- **Rail** (left): Workspace, Ask (AI workspace), Dashboards, Tasks, Settings. Badge on Tasks while something runs.
- **Explorer**: collapsible, resizable. **Side panel**: collapsible; hosts AI, Terminal, Info (object details). **Bottom panel**: results, messages, plan, history, and optionally the terminal.
- **Status bar**: active connection with colour and environment label, scope (catalog and schema), access mode, tunnel state, last result stats. Clicking a part opens its picker.
- **Panels remember** size and visibility per workspace.
- **Minimum window** 1000 × 640. Below 1200 wide the side panel overlays instead of docking.

## 3. Explorer

**Tree**: Groups → Connections → Catalog → Schema → Folders (Tables, Views, Routines, Triggers, Sequences) → Objects → (columns, indexes on demand). Text-file workspace folders appear as a separate root. Pinned tables show at the top of their schema.

**Row design**: colour dot (connection colour), name, small badges (environment, mode lock icon, tunnel). Production rows have a red left bar.

**Search**: one box filters visible nodes; typing `>` switches to cross-database object search (server side); results open in place.

**Actions** (right-click and keyboard):

| Node | Actions |
|---|---|
| Connection | Open/close, new console, edit, test, duplicate, colour, move to group, copy MCP config, delete |
| Catalog / Schema | New console here, refresh, create/drop, ER diagram, schema compare, export, import |
| Table | Open data, design, view DDL, new console with SELECT, copy name, pin, rename, copy structure (and data), truncate, drop, export, import, generate code, ER |
| View | Open data, edit definition, view DDL, drop |
| Routine / Trigger | View definition, run (routine), migrate |
| Users folder | List accounts, new user, grants |

**Drag and drop**: reorder and regroup connections; drop a table into the editor to insert its name; drop a file onto a table to start an import.

## 4. Console (SQL editor)

**Toolbar**: Run (`Cmd+Enter`: current statement; `Cmd+Shift+Enter`: all or selection), Stop, transaction toggle (Auto or Manual, with Commit and Rollback buttons that appear in manual mode), Format, Explain, Save, scope pickers (connection → catalog → schema), result mode (streamed or paged), AI actions (explain, optimise, fix), history.

**Editing**: syntax highlight per dialect; completion for keywords, tables, columns (aware of aliases and the current statement), functions with signature hints; hover shows column type or table comment; join suggestions from foreign keys; snippets (`sel`, `ins`, ...); multi-cursor; find and replace; line numbers; bracket matching; "run current statement" gutter button.

**Parameters**: `:name` and `?` placeholders open a small form on run.

**Guards in the editor**:
- On a `read-only` connection, writes are marked inline with a lock icon and the run button explains why it is blocked.
- On `prod`, a `DELETE` or `UPDATE` without `WHERE`, and `DROP` or `TRUNCATE`, always show a confirm dialog with the statement and affected connection, whatever the mode.
- A `SELECT` without `LIMIT` on a table with an estimated size above a threshold suggests adding one.

## 5. Results

**Tabs per statement**; pin a tab to keep it when running again. Tab shows statement, rows, time.

**Grid**: virtual canvas; sticky header and row numbers; column resize, reorder, hide; sort (client for loaded rows, server in paged mode); filter bar (column, operator, value) that becomes a WHERE in paged mode and a local filter otherwise; cell types shown with alignment and format; null shown as a muted `NULL`; selection by cell, row, column, range; copy as text, CSV, JSON, Markdown, INSERT, UPDATE, IN list.

**Cell viewer**: long text, JSON (tree and text), bytes (hex and image preview), XML; open from double-click or space; save to file for large values.

**Toolbar**: refresh, count rows, page controls (paged mode), export, chart this, edit toggle, row detail panel, density.

**Edit mode**: cells become editable (types respected); changed cells are tinted; a bar shows "N changes · Preview · Commit · Discard". Rows can be added, cloned and deleted. A key-less result shows why it cannot be edited.

**Other tabs**: Messages (statement log, warnings, rows affected), Plan (text and tree), History (search, rerun, copy).

**Suggestive chips** under the grid: *Chart this* · *Export* · *Explain results with AI* · *Add filter* · *Save query*. Shown only when they apply.

## 6. Object screens

**Table data**: same grid, paged mode, filters and sort, "Add row", import/export. Opens on a single click (preview tab, italic) and sticks on double-click.

**Table designer**: tabs Columns, Indexes, Keys, Options, SQL. Column grid with name, type (searchable list for the database), size, nullable, default, auto-increment, comment, order; reorder by drag; inline validation. A live SQL preview shows the generated statements; "Apply" opens the plan dialog with warnings. "Create with AI" turns a description into a design that can be edited.

**DDL viewer**: read-only editor with copy, open in console, compare.

**View, routine, trigger**: definition editor with run and save as plan.

**ER diagram**: tables as nodes with columns, relations as edges; select scope; drag to layout; saved positions; export as image; click a table to open it.

**Schema compare**: pick left and right, run, tree of differences with checkboxes and per-item SQL, "Build sync plan".

**Key-value (Redis)**: key list (list or hierarchy view), type filter, pattern search, value editor per type, TTL, "load more".

**Accounts**: list of users, grants table, "New user" form, SQL preview, apply through the plan dialog.

## 7. Plan dialog (all schema and admin changes)

Shows: what will happen in words, the exact statements, warnings (data loss, locks, not reversible), the connection and its environment. Destructive plans require typing the object name. The primary button names the action ("Drop table orders").

## 8. Connections

**New connection**: step 1 pick the database (grid of all types with search, recent and family filters); step 2 form tabs: General (host, port, database, user, secret, name), Network (SSH or cloud tunnel, with profile pickers), Security (TLS, access mode, agent policy), Advanced (driver properties, custom JDBC URL, driver file), Appearance (colour, environment, watermark). **Test** shows the step list. Missing Java or driver files are explained in place with one button to fix.

**Import**: choose source (DBeaver, Navicat, DataGrip, DBView file), pick file, review list, import.

## 9. AI

**Side panel chat**: connection context chip, table chips (up to 8), model picker, intent chips (*Text to SQL*, *Explain*, *Optimise*, *Fix*, *Convert*, *CRUD*), message list with streaming text, SQL blocks with *Insert in editor*, *Run*, *Copy*; reasoning and tool calls in collapsible rows; approval cards for write actions (SQL shown, Approve or Reject, edit); "what was sent" link; token count.

**Inline AI**: select SQL then `Cmd+I` for explain or optimise; on error, a *Fix with AI* button in Messages; in the editor, a comment line starting with `--ai ` and Enter turns into generated SQL (proposal with accept and reject).

**Ask workspace** (rail item): full-page chat. Left: history with search, grouped by day, rename, delete. Centre: conversation. Right: opened tables and consoles as tabs, so an answer can open next to the data. Message outline on the far right. Charts appear inline and can be pinned to a dashboard. Starter cards on empty state.

**AI settings**: providers list with test, model list, local-model badge, presets, per-connection data-sharing switches (schema comments, sample rows) and a clear notice of what is sent.

## 10. Dashboards

List of dashboards; edit mode with a grid of cards (drag, resize); chart editor with SQL, type picker, field mapping, options (legend, labels, axes, theme), preview; refresh rule; presentation mode (fullscreen, no chrome); export image.

Chart types: bar, line, smooth line, step line, area, pie, ring, rose, funnel, scatter, waterfall, histogram, combo, word cloud, table.

## 11. Tasks

List with state, progress bar, time, kind icon; detail drawer with log, artifact buttons, resume/cancel/delete; badge on the rail; toast on completion.

**Import wizard**: file → sheet and format → target (existing table or new) → column mapping with preview and type hints → formats and policies → summary → start. Templates can be loaded and saved. **Export dialog**: format, scope, options, destination.

## 12. Terminal

Opens in the side panel, bottom panel or a main tab; multiple terminals; default shell and theme from settings; "open terminal here" from a text-file folder; a toolbar button inserts the MCP client config for the current connection. Closing a terminal with a running process asks first.

## 13. Settings

Sections: General (language, theme, accent, fonts), Editor (font size, completion, format style), Results (default mode, page size, buffer cap, density), Connections (defaults, session limits), AI (providers, presets, privacy), MCP and CLI (status, token, copy config), Terminal, Network proxy, Shortcuts (search and rebind with conflict warning), Data (history retention, export diagnostics), About (version, changelog).

## 14. Command palette

`Cmd/Ctrl+K`: type to run any action, open any connection, table or saved query, jump to a setting. Prefixes: `>` actions, `/` objects, `@` connections, `?` ask AI. Shows each action's shortcut. Recent items first.

## 15. Default shortcuts (rebindable)

| Action | Mac | Windows and Linux |
|---|---|---|
| Palette | Cmd+K | Ctrl+K |
| New console | Cmd+T | Ctrl+T |
| Close tab | Cmd+W | Ctrl+W |
| Run statement / all | Cmd+Enter / Cmd+Shift+Enter | Ctrl+Enter / Ctrl+Shift+Enter |
| Stop | Cmd+. | Ctrl+. |
| Format | Cmd+Shift+F | Ctrl+Shift+F |
| Toggle side panel | Cmd+J | Ctrl+J |
| Toggle terminal | Ctrl+` | Ctrl+` |
| Inline AI | Cmd+I | Ctrl+I |
| Search tree | Cmd+Shift+O | Ctrl+Shift+O |

## 16. Suggestive behaviour (list of nudges)

| Moment | Suggestion |
|---|---|
| Empty explorer | "Add your first connection" with the most-used types |
| Connection fails | the exact failed step and the fix button |
| Query error | *Fix with AI*; jump to error position |
| Slow query (over 3 s) | *Explain*, *Add LIMIT* |
| Result has dates and numbers | *Chart this* |
| Result from one table with a key | *Edit* toggle |
| Join typed | completion offers the foreign-key condition |
| Writing on `read-only` | explains how to switch mode or run on a replica |
| Task finished | toast with *Open file* or *Open table* |
| Repeated query | offer to save |

All nudges can be turned off in Settings.

## 17. States

Every list and panel has: loading (skeleton, never a full-screen spinner), empty (one sentence and one button), error (code, message, retry, copy details), offline connection (reconnect). Destructive actions offer undo where possible (closed tab restore, discarded edits kept for the session).

## 18. Accessibility

Keyboard reachability for every action; focus rings; labels on icon buttons; reduced-motion respected; contrast per the design system; grid fallback "view as table".
