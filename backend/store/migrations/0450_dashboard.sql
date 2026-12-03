-- Charts (a saved SELECT with a chart type and a column mapping), dashboards (a grid of tiles) and the last result of a chart.
-- connection_id has no foreign key: deleting a connection leaves its charts, which then say the connection is gone.
CREATE TABLE chart (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  connection_id TEXT NOT NULL,
  catalog TEXT NOT NULL DEFAULT '',
  schema_name TEXT NOT NULL DEFAULT '',
  sql TEXT NOT NULL,
  type TEXT NOT NULL,
  mapping_json TEXT NOT NULL DEFAULT '{}',
  options_json TEXT NOT NULL DEFAULT '{}',
  params_json TEXT NOT NULL DEFAULT '[]',
  row_limit INTEGER NOT NULL DEFAULT 0,
  timeout_sec INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX chart_name ON chart (name COLLATE NOCASE);

CREATE TABLE dashboard (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  tiles_json TEXT NOT NULL DEFAULT '[]',
  refresh_json TEXT NOT NULL DEFAULT '{"rule":"manual"}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX dashboard_name ON dashboard (name COLLATE NOCASE);

-- The newest result per chart and key (the key hashes the SQL, the connection, the limit and the variable values).
CREATE TABLE chart_cache (
  chart_id TEXT NOT NULL REFERENCES chart(id) ON DELETE CASCADE,
  cache_key TEXT NOT NULL,
  ran_at TEXT NOT NULL,
  result_json TEXT NOT NULL,
  PRIMARY KEY (chart_id, cache_key)
);
CREATE INDEX chart_cache_ran ON chart_cache (chart_id, ran_at);
