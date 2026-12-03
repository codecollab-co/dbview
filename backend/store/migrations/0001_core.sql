CREATE TABLE conn_group (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, parent_id TEXT REFERENCES conn_group(id) ON DELETE SET NULL,
  position INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE connection (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL COLLATE NOCASE,
  type_id TEXT NOT NULL,
  group_id TEXT REFERENCES conn_group(id) ON DELETE SET NULL,
  position INTEGER NOT NULL DEFAULT 0,
  color TEXT NOT NULL DEFAULT '',
  environment TEXT NOT NULL DEFAULT 'dev',
  mode TEXT NOT NULL DEFAULT 'read-only' CHECK (mode IN ('read-only','ask','full')),
  agent_policy TEXT NOT NULL DEFAULT 'none' CHECK (agent_policy IN ('none','read','write-with-approval')),
  host TEXT NOT NULL DEFAULT '', port INTEGER NOT NULL DEFAULT 0,
  database TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '',
  secret_ref TEXT NOT NULL DEFAULT '',
  options_json TEXT NOT NULL DEFAULT '{}',
  tls_json TEXT NOT NULL DEFAULT '{}',
  tunnel_json TEXT NOT NULL DEFAULT '{"kind":"none"}',
  credential_json TEXT NOT NULL DEFAULT '{"kind":"password"}',
  watermark TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  UNIQUE (group_id, name)
);
-- UNIQUE (group_id, name) does not apply while group_id is NULL, so ungrouped names need their own index.
CREATE UNIQUE INDEX connection_name_ungrouped ON connection(name) WHERE group_id IS NULL;

CREATE TABLE setting (key TEXT PRIMARY KEY, value_json TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE shortcut (command TEXT PRIMARY KEY, binding TEXT NOT NULL);
