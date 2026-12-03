# App store schema

SQLite file `~/.dbview/app.db`. Migrations are numbered SQL files embedded in the binary and applied in order inside a transaction. A `schema_migrations` table records what ran; the migration runner creates it, so it is not part of 0001. Downgrades are not supported; the app refuses to open a file newer than itself.

Pragmas on open: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`.

All ids are UUIDv7 text. Times are UTC ISO 8601 text. No secrets are stored here.

```sql
-- 0001 core
-- schema_migrations is created by the runner before 0001.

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

-- 0002 query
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
CREATE VIRTUAL TABLE history_fts USING fts5(sql, connection_name, content='history', content_rowid='rowid');

CREATE TABLE saved_query (
  id TEXT PRIMARY KEY, connection_id TEXT REFERENCES connection(id) ON DELETE CASCADE,
  folder TEXT NOT NULL DEFAULT '', name TEXT NOT NULL, sql TEXT NOT NULL,
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE workspace_state (id INTEGER PRIMARY KEY CHECK (id = 1), state_json TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE pinned_table (
  connection_id TEXT NOT NULL REFERENCES connection(id) ON DELETE CASCADE,
  catalog TEXT NOT NULL DEFAULT '', schema_name TEXT NOT NULL DEFAULT '', name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (connection_id, catalog, schema_name, name)
);
CREATE TABLE text_folder (id TEXT PRIMARY KEY, path TEXT NOT NULL UNIQUE, position INTEGER NOT NULL DEFAULT 0);

-- 0003 tasks
CREATE TABLE task (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('import','export','run-file','copy-table','driver-download')),
  state TEXT NOT NULL CHECK (state IN ('queued','running','completed','failed','cancelled')),
  title TEXT NOT NULL, spec_json TEXT NOT NULL, checkpoint_json TEXT NOT NULL DEFAULT '{}',
  done INTEGER NOT NULL DEFAULT 0, total INTEGER, error_message TEXT,
  artifact_path TEXT, error_artifact_path TEXT,
  created_at TEXT NOT NULL, started_at TEXT, finished_at TEXT
);
CREATE TABLE task_log (task_id TEXT NOT NULL REFERENCES task(id) ON DELETE CASCADE, seq INTEGER NOT NULL, at TEXT NOT NULL, level TEXT NOT NULL, message TEXT NOT NULL, PRIMARY KEY (task_id, seq));
CREATE TABLE import_template (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, template_json TEXT NOT NULL, updated_at TEXT NOT NULL);

-- 0004 dashboards and ER
CREATE TABLE dashboard (id TEXT PRIMARY KEY, name TEXT NOT NULL, layout_json TEXT NOT NULL DEFAULT '[]', refresh_json TEXT NOT NULL DEFAULT '{"rule":"never"}', updated_at TEXT NOT NULL);
CREATE TABLE chart (
  id TEXT PRIMARY KEY, dashboard_id TEXT REFERENCES dashboard(id) ON DELETE SET NULL,
  connection_id TEXT REFERENCES connection(id) ON DELETE SET NULL, name TEXT NOT NULL,
  sql TEXT NOT NULL, chart_type TEXT NOT NULL, mapping_json TEXT NOT NULL, options_json TEXT NOT NULL DEFAULT '{}', updated_at TEXT NOT NULL
);
CREATE TABLE er_layout (connection_id TEXT NOT NULL REFERENCES connection(id) ON DELETE CASCADE, scope TEXT NOT NULL, layout_json TEXT NOT NULL, PRIMARY KEY (connection_id, scope));

-- 0005 AI
CREATE TABLE ai_provider (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('anthropic','openai-compatible','gemini')),
  name TEXT NOT NULL, base_url TEXT NOT NULL DEFAULT '', default_model TEXT NOT NULL DEFAULT '',
  secret_ref TEXT NOT NULL DEFAULT '', options_json TEXT NOT NULL DEFAULT '{}', is_local INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL
);
CREATE TABLE ai_preset (id TEXT PRIMARY KEY, name TEXT NOT NULL, system_text TEXT NOT NULL, default_intent TEXT NOT NULL DEFAULT 'free_chat');
CREATE TABLE chat (id TEXT PRIMARY KEY, title TEXT NOT NULL, connection_id TEXT, provider_id TEXT, model TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE chat_message (
  id TEXT PRIMARY KEY, chat_id TEXT NOT NULL REFERENCES chat(id) ON DELETE CASCADE, seq INTEGER NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('user','assistant','tool')),
  content_json TEXT NOT NULL, sent_context TEXT, input_tokens INTEGER, output_tokens INTEGER, stop_reason TEXT, created_at TEXT NOT NULL,
  UNIQUE (chat_id, seq)
);
CREATE VIRTUAL TABLE chat_fts USING fts5(text, content='', contentless_delete=1);
CREATE TABLE pending_action (
  id TEXT PRIMARY KEY, connection_id TEXT NOT NULL, caller TEXT NOT NULL, sql TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('pending','approved','rejected','expired','done','failed')),
  created_at TEXT NOT NULL, expires_at TEXT NOT NULL, result_json TEXT
);

-- 0006 drivers
CREATE TABLE driver_file (id TEXT PRIMARY KEY, type_id TEXT NOT NULL, file_name TEXT NOT NULL, sha256 TEXT NOT NULL, source TEXT NOT NULL, added_at TEXT NOT NULL);
```

## Notes

- `history` keeps SQL text. Setting `history.keepSql=false` stores a hash instead.
- Retention runs at start and once a day: delete history older than the limit, and keep at most 50,000 rows.
- `connection.secret_ref` points to the keychain item; deleting a connection deletes the item first.
- JSON columns hold versioned documents (`{"v":1,...}`); the Go side decodes them into sealed union types and rejects unknown kinds with a clear error.
- Backup: the app can copy the file with `VACUUM INTO` while running.
