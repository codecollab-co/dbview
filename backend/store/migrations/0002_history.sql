CREATE TABLE history (
  id TEXT PRIMARY KEY, at TEXT NOT NULL,
  connection_id TEXT, connection_name TEXT NOT NULL,
  catalog TEXT NOT NULL DEFAULT '', schema_name TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL CHECK (kind IN ('query','admin','task','agent')),
  sql TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('ok','failed','cancelled','blocked')),
  duration_ms INTEGER NOT NULL DEFAULT 0, rows INTEGER, error_code TEXT, error_message TEXT,
  caller TEXT NOT NULL DEFAULT 'ui'
);
CREATE INDEX history_at ON history(at DESC);
CREATE INDEX history_conn ON history(connection_id, at DESC);
