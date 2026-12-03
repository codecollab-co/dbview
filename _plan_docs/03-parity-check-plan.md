# Parity check plan

Goal: DBView offers every feature of the reference app's local (community) edition, checked feature by feature. Parity means **same capability and same or better ease**, not the same code, text or look.

## 1. Scope

| In scope | Out of scope (by decision) |
|---|---|
| Everything a single local user can do in the reference's community edition: connections, browsing, SQL, editing, schema work, import and export, tasks, dashboards, ER, AI, MCP, CLI, terminal, settings | Hosted accounts and login, cloud storage and sync, team features, purchase and plugin store, hosted AI credits, browser and Docker deployment, automatic updates, UI languages other than English (later) |

Every out-of-scope item is listed in the matrix with its reason, so nothing disappears silently.

## 2. Method

Three passes, repeated per phase.

**Pass 1: design pass (done 2026-12-02).** The reference's interface labels, screens and API routes were read to build the feature list and the matrix. Each reference capability got a row; each row points to our feature, API methods and phase. Gaps found in this pass were fixed in the design docs (see section 5).

**Pass 2: behaviour pass (each phase).** For the features built in the phase:
1. Install the reference app for personal use only (its licence allows personal self-use).
2. Point both apps at the same Docker databases with the same seed data.
3. Run the scenario list for the phase (section 4) in both apps.
4. For each scenario record: *same*, *better*, *different but acceptable*, *worse*, or *missing*. Write one line of why.
5. Fix every *worse* and *missing* before the phase closes, or record a reasoned exception.

**Pass 3: final sweep.** Before calling the app complete, walk every row of the matrix once more, with fresh eyes, and run the menu-by-menu comparison: every menu item and button in the reference has a counterpart or a recorded reason.

## 3. Rules that keep us clean

- Evidence of the reference (screenshots, route names, label lists, run notes) lives in `the local reference folder (not published)/` (git-ignored, never pushed). The repo contains neutral descriptions only.
- No code, strings, icons, images or layouts files are copied. We look at behaviour and write our own.
- The README carries one credit line about layout inspiration. Nothing else names the reference.
- Our colours and components are our own (`06-ui-design-system.md`).

**CLI parity.** The reference CLI is checked the same way: every command in its command tree has a row in the matrix (C01 to C16) and a scenario that runs both CLIs against the same databases and compares JSON fields, exit behaviour, paging and safety flags.

## 4. Scenario list (grouped by phase)

| Phase | Scenarios |
|---|---|
| 1 | create, test, edit, duplicate, delete connection; groups and drag; colour; SSH test; open and browse tree; search tree; run single and multiple statements; result tabs and pin; cancel; row count; page through results; copy as formats; long cell viewer; history; saved query; reopen app and restore |
| 2 | terminal placement options; MCP enable, token, config copy; CLI list, metadata, sql with paging; skill install; custom driver upload for a bridge database |
| 3 | add model; test model; text to SQL; explain; optimise; convert; CRUD; error fix; chat history search and rename; attachments; table picker limit; reasoning and tool rows; pin answer to console; AI table creation; column annotation; AI chart; spreadsheet question |
| 4 | edit rows with preview; copy as UPDATE; table designer all tabs; create, rename, copy, truncate, drop; view and routine edit; accounts and grants; active transactions; Redis keys; Java class generation |
| 5 | import with each format; templates; duplicate policy; bulk mode; export each format; run SQL file; task list, resume, cancel; schema compare and sync; ER save and reopen; import other tools' connections; text folders |
| 6 | dashboard create and edit; each chart type; refresh rule; presentation mode; export image |
| 7 | each cloud path from the vendor's documentation |

Each scenario has an id (`P1-07`), steps, expected result, and a results table in `_plan_docs/parity-runs/<phase>.md` (neutral wording).

## 5. Results of Pass 1 (design pass)

Gaps found and fixed in the design on 2026-12-02:

| Gap | Fix |
|---|---|
| Full-page AI chat mode not in the feature list | added "AI workspace" to the feature list and design |
| Text-file workspace missing | added |
| AI presets missing | added |
| Import duplicate policy and fast mode missing | added |
| Environment label and operation log missing | added |
| Dashboard presentation mode missing | added |
| CLI details: JSON envelope, dry run, paging flags, skill bundle | new design doc `08-cli-and-agent-skill-design.md` |
| Manual transaction mode (found while checking our own design against common client behaviour) | added to design and feature list |
| Quit with running tasks | added to backend design |

Deliberate differences: no hosted accounts, no auto-update, English only at first, desktop only, MCP does not create or delete connections, answer-rating buttons not planned.

## 6. Reporting

- `04-parity-matrix.md` holds the current status of every row.
- After each behaviour pass, a short run report is saved in `_plan_docs/parity-runs/`.
- The summary line for the project is: rows total, rows passing, rows with exceptions, rows open.

## 7. Exit criteria for "full parity"

1. Every in-scope row is *passing* or has a written exception you accepted.
2. All 68 database types are built; each is marked verified or unverified honestly.
3. The final sweep finds no unrecorded menu item.
4. The performance targets in the test plan are met or recorded as exceptions.

## 8. Behaviour-pass kit (added 2026-12-02)

`11-parity-run-checklist.md` was generated once from `04-parity-matrix.md`: for each of the 94 rows it gives the exact steps to run in both apps (or both CLIs), the expected result and the evidence to record, plus a shared seed (section 1 of that file). Run it phase by phase, write results to `parity-runs/<phase>.md`, and move rows only as section 2 of this plan says. Rows still *Designed* are recorded as *missing* until built. The file is maintained by hand from here: add a block when a row is added to the matrix.

Open rule checks that need a human: no reference text, string, icon or layout in the repo; the README credit line is the only place the reference is named.

