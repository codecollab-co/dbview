-- Approvals for statements an agent may not run on its own, and their audit trail.
CREATE TABLE approval (
  id TEXT PRIMARY KEY,
  connection_id TEXT NOT NULL, connection_name TEXT NOT NULL,
  catalog TEXT NOT NULL DEFAULT '', schema_name TEXT NOT NULL DEFAULT '',
  sql TEXT NOT NULL, kind TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', caller TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected','expired','used')),
  created_at TEXT NOT NULL, expires_at TEXT NOT NULL,
  decided_at TEXT, decided_by TEXT, used_at TEXT
);
CREATE INDEX approval_status ON approval(status, created_at DESC);

-- No foreign key to connection: the trail outlives a deleted connection.
CREATE TABLE approval_audit (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  approval_id TEXT NOT NULL REFERENCES approval(id) ON DELETE CASCADE,
  at TEXT NOT NULL, event TEXT NOT NULL, actor TEXT NOT NULL, detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX approval_audit_approval ON approval_audit(approval_id, seq);
