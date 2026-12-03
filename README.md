# DBView

A fast, lightweight desktop database client with built-in AI, a terminal, and cloud tunnels.

Status: working, tested, not yet released. The desktop app (macOS), the command line tool and the web build run over one Go core.

What it does:
- Connects to PostgreSQL, MySQL, MariaDB, SQLite, SQL Server and Oracle, with SSH and cloud tunnels.
- Explorer tree, SQL console (Monaco) with results, paging, filters, editing with commit and rollback, import and export.
- Table designer, ER diagrams, schema compare, dashboards, test-data generator, task list.
- Bring-your-own AI provider, an MCP server and a CLI for agents. Writes are blocked by default and need approval.
- Read-only connections are enforced by a default-deny SQL guard (on SQL Server and Oracle the guard is the only fence).

What is not proven yet: the desktop window by hand (menus, Cmd+Q), a real driver download, a real company proxy, a real AWS run. See `_plan_docs/13-user-test-guide.md` for how to test and what is not covered.

- `backend/` Go module, lint config and `bin/`: core, CLI, MCP, desktop entry; tests in `backend/tests/`
- `frontend/` React + TypeScript app; tests in `frontend/tests/`

- `_architecture_docs/` how the system is structured
- `_design_docs/` detailed designs, API, UI
- `_plan_docs/` feature list, build plan, test plan, parity check

## Install and first run (macOS, from source)

Needs (versions used for the checks): macOS 13 or newer, Xcode command line tools (`xcode-select --install`), Go 1.27, Node 26 with pnpm 12, Wails CLI v3.1.0 (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`, installs into `~/go/bin`), a JDK 17 or newer to build the SQL Server and Oracle bridge (`brew install openjdk@25`; `JAVA_HOME` defaults to `/opt/homebrew/opt/openjdk@25`), and Docker only for the demo databases. Running the finished app needs Java only when you open a SQL Server or Oracle connection.

```
make build-all     # CLI, frontend, bridge jar and the desktop binary in backend/bin/
make package       # bin/DBView.app for this Mac (ad-hoc signed); make package-dmg also writes a .dmg
make package-check # proves the bundle: contents, plist, signature, bridge jar, a launch in the real web view
make demo-up       # optional: demo databases in Docker (see _plan_docs/13-user-test-guide.md)
make run           # the app on the demo home; or: open bin/DBView.app
```

`open bin/DBView.app` is the normal start. Ad-hoc signing makes the app open on the Mac that built it; on another Mac Gatekeeper refuses it until you right-click, Open (or sign with a Developer ID, below). The data folder is `~/.dbview` (set `DBVIEW_HOME` to use another); logs are in `~/.dbview/logs/dbview.log`, Go crashes in `~/.dbview/logs/crash.log`. Passwords go to the login keychain (service `dbview`). The command line tool is inside the app (`DBView.app/Contents/MacOS/dbview`); link it with `ln -s /Applications/DBView.app/Contents/MacOS/dbview ~/.local/bin/dbview`.

Distribute: `SIGN_IDENTITY="Developer ID Application: Your Name (TEAMID)" make package-dmg` signs with the hardened runtime, then `xcrun notarytool submit bin/DBView-*.dmg --keychain-profile <profile> --wait` and `xcrun stapler staple bin/DBView-*.dmg`. This needs a paid Apple Developer account and has not been run.

## Credit

Frontend layout inspired by Chat2DB and DBeaver. All code, text, icons and colours in this project are original.

## License

Apache License 2.0, Copyright 2026 codecollab-co. See `LICENSE` and `NOTICE`.
