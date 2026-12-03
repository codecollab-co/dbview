# Risks and open questions

## 1. Risks

| # | Risk | Likelihood | Impact | What we do |
|---|---|---|---|---|
| R1 | Wails v3 is young; a shell bug blocks us | medium | high | Spike A first; core has no Wails imports; fallback is Tauri with a Go sidecar or a local server shell |
| R2 | Canvas grid cannot do everything (editing, accessibility, React version) | medium | high | Spike B; fallback TanStack Table + Virtual with a fixed-height row window |
| R3 | 68 database types cannot all be verified | certain | medium | Tiers in the test plan; unverified types are labelled honestly |
| R4 | Vendor JDBC drivers are licensed, behind logins, or not downloadable | high | medium | upload flow; docs list sources; never in the repo |
| R5 | Oracle thin driver gaps (older versions, encryption, wallet login) | medium | medium | check `go-ora` in Phase 8; fall back to the bridge with Oracle's JDBC driver |
| R6 | Read-only guard misses a vendor-specific write | medium | high | default deny, session-level read-only where available, tests, and advice to use a read-only database account |
| R7 | CLI tunnel flags change or differ per OS | medium | medium | one file per provider; verify against vendor docs in Phase 7; fake-CLI tests |
| R8 | AI provider APIs change | high | low | thin provider port; Claude rules re-checked before coding; pinned SDK versions |
| R9 | Scope: full parity is large | certain | high | phases with exit criteria; Phase 1 gives a usable tool early |
| R10 | Java not available when a bridge database is opened | medium | low | clear message and runtime download |
| R11 | Performance targets missed | medium | medium | benchmark early (Phase 0 and 1); budgets in CI |
| R12 | Layout looks too close to the reference | low | medium | own tokens, own icons, own components, own text; screenshot review against the reference rules |
| R13 | Public repo exposes something private | low | high | `the local reference folder (not published)/` is git-ignored; secret scan before the first push |
| R14 | Apple silicon images missing for some databases | medium | low | emulation or move to Tier B |
| R15 | Dependency licence conflicts | low | medium | list licences in Phase 0 and check against the repo licence |
| R16 | Building app and CLI together widens each phase | medium | medium | the CLI layer is thin (adapter only); surface matrix keeps UI-only and CLI-only items explicit |

## 2. Decisions on the open questions (answered 2026-12-02)

| # | Question | Your answer | Consequence |
|---|---|---|---|
| Q1 | Wails v3 for the shell (A02) | keep Wails v3 | pin the version (v3.1.0); the Spike A window still needs a visual check |
| Q2 | Editor (A20) | Monaco, the editor the reference app uses | replaces CodeMirror 6 in the design docs; Spike B also measures load time and memory; lazy-load it |
| Q3 | Repo licence (A28) | Apache-2.0 | add `LICENSE` and a short notice; check dependency licences are compatible (R15) |
| Q4 | GitHub name and module path (A29) | repo `dbview`, module `github.com/<username>/dbview` | needs your GitHub username; one mechanical import rename |
| Q5 | README credit | DBeaver is the tool meant; name the reference app and DBeaver | credit line stays as written |
| Q6 | Databases used weekly | SQLite, MariaDB, SQL Server / Oracle, MongoDB / Redis / ClickHouse (after PostgreSQL and MySQL) | order: SQLite, MariaDB, then the Java bridge for SQL Server and Oracle, then the non-relational and analytics engines |
| Q7 | Access for real tests | Docker for any database, and an AWS account | containers cover the drivers; AWS is the first tunnel to test; no Azure, GCP, Oracle Cloud or real SQL Server and Oracle instance, so those rely on containers or stay untested |
| Q8 | Test-only HTTP adapter in the public repo | yes, behind a build tag | never compiled into release builds; a build check must prove it |
| Q9 | Toolchain | already installed; JDK asked instead: latest LTS | OpenJDK 25 (25.0.5.1) installed with Homebrew, keg-only at `/opt/homebrew/opt/openjdk@25`; Spike D uses it by path |

## 3. Assumptions we are relying on

- Single user, single machine, no network exposure of the app.
- The reference app's community edition is the parity target; its hosted features are not.
- You accept that "supported" for a database means tested against a real server of that kind.
- The design may change after each spike; the decision record is the log.
