# Architecture decisions

Short records. Status: **accepted** (used in the design), **proposed** (waiting for a spike or your OK), **open**.

| # | Decision | Status | Reason | Revisit when |
|---|---|---|---|---|
| A01 | Go for the core | accepted | fast to build, strong database and cloud libraries | never expected |
| A02 | Wails v3 desktop shell | decided (2026-12-02) | Go-native, small, system webview. Young: stable since late Oct 2026 | a blocker appears in the Phase 0 shell spike |
| A03 | Core has no UI imports (hexagonal) | accepted | lets the shell be swapped, and lets CLI and MCP share code | |
| A04 | React + TypeScript frontend | accepted | your requirement | |
| A05 | App data in SQLite via a pure-Go driver | accepted | one file, no cgo for the app database | |
| A06 | Secrets only in the OS keychain (encrypted file fallback) | accepted | keeps passwords out of the data file and exports | |
| A07 | JDBC bridge as a separate Java process, framed JSON-RPC over stdio | confirmed by Spike D (2026-12-02) | only practical route to 25 types; failure is isolated. Measured: 45 ms to `hello`, 40 MB idle (about 100 MB after 1M rows), 30 us round trip, about 1M rows/s. The sidecar is a dependency-free 18 KB jar built with `javac`, not a Maven project with Jackson | a driver needs a Java newer than the user has; or start time or memory regress on a real vendor driver |
| A08 | Wire-compatible families share one driver plus per-type dialect and capabilities | accepted | 25 types with 3 drivers. SQL Server and Oracle are bridge types for now (`driver/jdbc` `Spec`s with their own Guard dialects `mssql` and `oracle`); a native driver replaces one by changing its registry line | a family member fails the contract suite |
| A09 | Pull-based result paging with capped buffers | accepted | memory stays flat; UI never floods | scroll spike shows lag |
| A10 | One Guard for every statement from every caller, default deny | accepted | single place to audit | |
| A11 | Agents never exceed connection mode; writes need approval | accepted | safety | |
| A12 | Cloud access through official CLIs, except SSH (built in) and Google Cloud SQL (library) | accepted | least code, reuses logins | CLI behaviour changes |
| A13 | Network tunnel and credential provider are separate ports | accepted | RDS IAM and Entra tokens are credentials, not tunnels | |
| A14 | AI providers: Anthropic SDK, OpenAI-compatible, Gemini; API keys only | accepted | covers Claude, local models and most hosted ones; subscription login is not allowed for third-party apps | |
| A15 | AI agent loop written by us (manual loop) | accepted | approval gates and cancel are explicit | SDK tool runner offers the same hooks |
| A16 | Prompts are versioned templates with golden tests and a manual eval set | accepted | prompts are code | |
| A17 | MCP server and CLI are adapters over the core | accepted | no duplicated logic | |
| A18 | Contract types generated from Go; wrapped once in `frontend/src/api` | accepted | no drift, one place for unions and brands | generator limits |
| A19 | TanStack Query for core data, Zustand for UI state | accepted | clear split | |
| A20 | Monaco editor with our own completion source | decided (2026-12-02) | your choice: the reference app uses Monaco (`monaco-editor` 0.52), so editor behaviour matches. It replaces CodeMirror 6, which was proposed for size | load time or memory fails the Spike B budget: then lazy-load it per console tab or reconsider |
| A21 | Canvas grid (Glide Data Grid) | proposed | large results; spike confirms React and editing support | spike fails; fall back to TanStack Table + Virtual |
| A22 | ECharts for charts | accepted | every required chart type exists | bundle too heavy |
| A23 | React Flow for ER diagrams | accepted | | |
| A24 | IDs are UUIDv7 strings | accepted | sortable, no coordination | |
| A25 | No telemetry, no auto-update in v1 | accepted | personal tool, privacy | |
| A26 | UI state persisted through the core, not browser storage | accepted | one backup point, survives webview reset | |
| A27 | Test-only HTTP adapter for UI end-to-end tests | accepted | lets Playwright drive the real core | |
| A28 | Licence for the repo | decided (2026-12-02) | Apache-2.0: your choice; it includes a patent grant | never |
| A29 | Go module path and GitHub name | decided (2026-12-02): repo `dbview`, module `github.com/<username>/dbview` | the username is still needed; the import rename is one mechanical pass | before the first public push |
| A31 | App and CLI are built together; every feature ships on four surfaces (core, CLI, MCP where safe, UI) | accepted | one core; CLI doubles as the integration test harness and lets agents use DBView from day one | a surface proves unsafe or pointless (record it in the surface matrix) |
| A32 | A headless `runtime` process (same core, no window) can run in the background and hold tunnels and sessions for the CLI | accepted | tunnels and logins are slow to start; agents run many commands | |
| A33 | The two reference repositories are cloned into `the local reference folder (not published)/`, git-ignored, read-only; no code copied | accepted | keeps reference code out of the public repo | |
| A30 | Reference-app handling: feature list and layout inspiration only; no copied code, text or assets; one README credit line | accepted | your instruction and the reference's licence | |
