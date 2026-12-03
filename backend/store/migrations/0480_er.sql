-- Saved ER diagrams: which tables are shown, where, and the view. The document is the UI's own JSON.
-- A diagram belongs to one connection and goes with it.
CREATE TABLE er_diagram (
  id TEXT PRIMARY KEY,
  connection_id TEXT NOT NULL REFERENCES connection(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  database TEXT NOT NULL DEFAULT '',
  schema TEXT NOT NULL DEFAULT '',
  state_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX er_diagram_name ON er_diagram(connection_id, name COLLATE NOCASE);
