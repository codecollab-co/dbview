-- AI: providers (no keys, only a keychain reference), presets, chats with full-text search,
-- and per-connection limits on what may be sent to a model.
CREATE TABLE ai_provider (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('anthropic','openai-compatible','gemini')),
  name TEXT NOT NULL, base_url TEXT NOT NULL DEFAULT '', default_model TEXT NOT NULL DEFAULT '',
  secret_ref TEXT NOT NULL DEFAULT '', options_json TEXT NOT NULL DEFAULT '{}',
  is_local INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL
);
CREATE TABLE ai_preset (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, system_text TEXT NOT NULL, default_intent TEXT NOT NULL DEFAULT 'free_chat'
);
CREATE TABLE chat (
  id TEXT PRIMARY KEY, title TEXT NOT NULL, connection_id TEXT, provider_id TEXT, model TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE INDEX chat_updated ON chat(updated_at DESC);
CREATE TABLE chat_message (
  id TEXT PRIMARY KEY, chat_id TEXT NOT NULL REFERENCES chat(id) ON DELETE CASCADE, seq INTEGER NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('user','assistant','tool')),
  content_json TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', sent_context TEXT,
  usage_in INTEGER NOT NULL DEFAULT 0, usage_out INTEGER NOT NULL DEFAULT 0,
  usage_cache_read INTEGER NOT NULL DEFAULT 0, usage_cache_write INTEGER NOT NULL DEFAULT 0,
  stop_reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
  UNIQUE (chat_id, seq)
);
-- Contentless: the text is indexed, not stored twice. The rowid is chat_message's rowid.
CREATE VIRTUAL TABLE chat_fts USING fts5(text, content='', contentless_delete=1);
CREATE TABLE ai_context_policy (
  connection_id TEXT PRIMARY KEY, policy_json TEXT NOT NULL, updated_at TEXT NOT NULL
);
