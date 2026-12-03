-- Background tasks (import, export, run-file): durable state, progress, checkpoint and a log.
-- A running task whose heartbeat stops is recovered as failed ("app closed") and can be resumed.
CREATE TABLE task (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  connection_id TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued','running','paused','succeeded','failed','cancelled')),
  spec_json TEXT NOT NULL,
  checkpoint_json TEXT NOT NULL DEFAULT '',
  result_json TEXT NOT NULL DEFAULT '',
  artifacts_json TEXT NOT NULL DEFAULT '[]',
  rows_done INTEGER NOT NULL DEFAULT 0,
  bytes_done INTEGER NOT NULL DEFAULT 0,
  total_rows INTEGER,
  total_bytes INTEGER,
  error_json TEXT NOT NULL DEFAULT '',
  owner TEXT NOT NULL DEFAULT '',
  heartbeat_at TEXT NOT NULL DEFAULT '',
  cancel_requested INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX task_state ON task (state, created_at);

CREATE TABLE task_log (
  task_id TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  at TEXT NOT NULL,
  level TEXT NOT NULL,
  line TEXT NOT NULL,
  PRIMARY KEY (task_id, seq)
);
