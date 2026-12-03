-- Workspace: one JSON document the UI owns (open tabs, editor text, layout, result positions).
-- revision counts saves so two windows cannot overwrite each other unnoticed.
CREATE TABLE workspace_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  state_json TEXT NOT NULL,
  revision INTEGER NOT NULL,
  updated_at TEXT NOT NULL
);
