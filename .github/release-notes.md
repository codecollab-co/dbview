DBView {{VERSION}}: a desktop database client for PostgreSQL, MySQL, MariaDB, SQLite, SQL Server and Oracle, with a built-in command line tool (`dbview`), an MCP server for AI agents, and a bring-your-own-key AI assistant.

## Status

DBView was developed and tested on macOS. The Windows and Linux builds compile and pass the checks listed in the job summary of [the build that made this release]({{RUN_URL}}): the command line tool runs and answers a SQLite query, and the desktop app starts in a self-test on a CI runner (a hidden window; on Linux a window on a virtual display), renders its UI, opens Settings and an SQL console, and shuts down cleanly. They have not been tried by hand on a real Windows or Linux machine yet, so expect rough edges there.

Known limits:
- On SQL Server and Oracle the read-only fence is the SQL guard only (there is no session-level read-only switch to back it up). On the other databases the server enforces it as well.
- Not exercised yet: downloading a JDBC driver for real, running behind a company proxy, and AWS tunnels with a real account.
- The builds are not code-signed (see below).

## Downloads

| File | What it is |
| --- | --- |
| `DBView-{{VERSION}}-macos-arm64.dmg`, `.zip` | Desktop app for Apple Silicon Macs (macOS 13 or newer), with `dbview` inside |
| `DBView-{{VERSION}}-macos-amd64.dmg`, `.zip` | The same for Intel Macs |
| `DBView-{{VERSION}}-windows-amd64.zip` | Desktop app `dbview-app.exe` and `dbview.exe` for 64-bit Windows 10 and 11 |
| `DBView-{{VERSION}}-linux-amd64.tar.gz`, `-linux-arm64.tar.gz` | Desktop app and `dbview` for Linux, with a menu entry and an icon |
| `dbview-cli-{{VERSION}}-<os>-<arch>.tar.gz` / `.zip` | The command line tool alone (darwin arm64 and amd64, linux amd64 and arm64, windows amd64); no GTK or WebKit needed |
| `SHA256SUMS` | Checksums of every file above |

Every archive carries `dbview-bridge.jar`, the bridge for SQL Server and Oracle. It needs Java 17 or newer, and only when you open one of those two databases.

## Install and run

**macOS.** The app is ad-hoc signed, not notarized by Apple. Open the `.dmg`, drag DBView to Applications, then right-click it and choose Open the first time. If macOS says the app is damaged or cannot be checked, remove the quarantine flag once: `xattr -d com.apple.quarantine /Applications/DBView.app`. The command line tool is inside the app: `ln -s /Applications/DBView.app/Contents/MacOS/dbview ~/.local/bin/dbview`.

**Windows.** Unzip anywhere and run `dbview-app.exe`. The files are not signed, so SmartScreen shows "Windows protected your PC": click "More info", then "Run anyway". The app needs the Microsoft Edge WebView2 runtime (already there on Windows 11 and on most Windows 10 machines with Edge; otherwise install the Evergreen runtime from Microsoft). Saved passwords go to the Windows Credential Manager.

**Linux.** Unpack the archive and run `./dbview-app`. It needs GTK 4 and WebKitGTK 6.0 (Ubuntu 24.04 or newer: `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4`) and a keyring service that speaks the Secret Service API (GNOME Keyring or KWallet; libsecret) for saved passwords. `README.txt` in the archive shows how to add a menu entry.

**Command line only.** Unpack `dbview-cli-{{VERSION}}-<os>-<arch>`, put `dbview` on your PATH and run `dbview --help`. On macOS the same quarantine note applies to downloaded binaries.

Your data lives in `~/.dbview` (set `DBVIEW_HOME` to use another folder).

## Verify a download

```
shasum -a 256 -c SHA256SUMS --ignore-missing     # macOS and Linux
```
On Windows: `Get-FileHash .\DBView-{{VERSION}}-windows-amd64.zip -Algorithm SHA256`, then compare with the list below.
