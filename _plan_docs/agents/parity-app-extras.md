# Status: parity-app-extras

## Done
- Behaviour pass of the AI features, the settings pages, a full menu and button inventory of the reference app, and one line per feature beyond phase 1. Report: `_plan_docs/parity-runs/app-extras.md`. Evidence: `the local reference folder (not published)/parity-evidence/app-extras/` (`ref/`, `dbv/`, run scripts, fake model server).
- Reference: community 5.3.0 in Docker on 127.0.0.1:10826 behind a small Origin-rewriting proxy (the server's CORS filter only accepts its own port). DBView: `dbview-e2e` adapter on 55449. Both used PostgreSQL 55433, database `parity_ai` (9 tables), and a fake OpenAI-compatible model on 18999 that logs requests.
- AI compared: model setup and test, text to SQL, reasoning and tool rows, Explain, Optimise and Fix on DBView, chat history search and delete, `@` table picker, CSV attachment, Pin to Console. Request size: reference about 8.6 KB system prompt plus 6 tools, DBView about 2 KB with the schema inline.
- Matrix rows updated: R50 Open, R51 Passing, R53 Open, R57 Open, R58 Open; counts line fixed (Designed 42, Built 3, Passing 14, Open 20).
- Failure note added to `~/.claude-failures/dbview.md`.

## Open
- Ranked gaps (full list in the report): G1 grid editing and result toolbar, G2 export and import, G3 editor basics (Format, save, plan, transaction), G4 tabs menu and saved consoles and tasks, G5 AI table picker, G6 accept the AI answer in the current editor, G7 read-only guard hides real syntax errors from "Fix with AI", G8 tree objects (functions, procedures, triggers, object menus), G9 attachments and chat rename UI, G10 settings depth.
- Not confirmed on the reference: AI Optimize and AI Diagnose sent no request in the web build; chat rename not in the 5.3.0 image UI.
- Not run: desktop-only settings pages (source only), Redis, MongoDB, accounts, active transactions, import and export to disk, schema compare dialog, Table Copilot.
- The 8-table pick limit was not reached in either UI.
