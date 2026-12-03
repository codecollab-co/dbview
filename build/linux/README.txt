DBView for Linux
================

Files in this folder
  dbview-app          the desktop app
  dbview              the command line tool (also the MCP server for AI agents)
  dbview-bridge.jar   the SQL Server and Oracle bridge (needs Java 17 or newer, only for those two databases)
  dbview.desktop      a menu entry; dbview.png is its icon

Needs
  GTK 4 and WebKitGTK 6.0 (Ubuntu 24.04 / Debian 13: sudo apt install libgtk-4-1 libwebkitgtk-6.0-4)
  a keyring service for saved passwords (GNOME Keyring or KWallet through the Secret Service API)
  Java 17+ only for SQL Server and Oracle (sudo apt install openjdk-17-jre)

Run
  ./dbview-app
  ./dbview --help

Install for one user
  mkdir -p ~/.local/opt/dbview ~/.local/bin ~/.local/share/applications ~/.local/share/icons/hicolor/512x512/apps
  cp dbview-app dbview dbview-bridge.jar ~/.local/opt/dbview/
  ln -sf ~/.local/opt/dbview/dbview-app ~/.local/bin/dbview-app
  ln -sf ~/.local/opt/dbview/dbview ~/.local/bin/dbview
  cp dbview.desktop ~/.local/share/applications/
  cp dbview.png ~/.local/share/icons/hicolor/512x512/apps/
  (keep dbview-bridge.jar next to the real files; the symlinks are followed)

Your data (connections, history, logs) is in ~/.dbview; set DBVIEW_HOME to use another folder.
Logs: ~/.dbview/logs/dbview.log

This Linux build has been compiled and self-tested on a CI runner (Ubuntu 24.04), not tried by hand on a desktop yet.
