DBView for Windows
==================

Files in this folder
  dbview-app.exe      the desktop app (double-click it)
  dbview.exe          the command line tool (also the MCP server for AI agents)
  dbview-bridge.jar   the SQL Server and Oracle bridge (needs Java 17 or newer, only for those two databases)

Needs
  Windows 10 or 11 with the Microsoft Edge WebView2 runtime (part of Windows 11 and of current Edge installs;
  if the window stays blank, install the "Evergreen Runtime" from Microsoft)
  Java 17+ only for SQL Server and Oracle

The files are not code-signed. Windows SmartScreen may say "Windows protected your PC":
click "More info", then "Run anyway". Unblock the zip first (right-click, Properties, Unblock) to avoid it for every file.

Your data (connections, history, logs) is in %USERPROFILE%\.dbview; set DBVIEW_HOME to use another folder.
Saved passwords go to the Windows Credential Manager.

This Windows build has been compiled and self-tested on a CI runner, not tried by hand on a real PC yet.
