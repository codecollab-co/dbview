-- Saved queries: named SQL kept by the user, optionally tied to one connection.
CREATE TABLE saved_query (
  id TEXT PRIMARY KEY,
  connection_id TEXT REFERENCES connection(id) ON DELETE CASCADE,
  folder TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  sql TEXT NOT NULL,
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
-- A NULL connection_id means "any connection"; the expression makes those names unique too.
CREATE UNIQUE INDEX saved_query_name ON saved_query(COALESCE(connection_id, ''), folder, name COLLATE NOCASE);
