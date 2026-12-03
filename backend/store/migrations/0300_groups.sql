-- Connection groups: colour and collapsed state. Order is the existing position columns.
ALTER TABLE conn_group ADD COLUMN color TEXT NOT NULL DEFAULT '';
ALTER TABLE conn_group ADD COLUMN collapsed INTEGER NOT NULL DEFAULT 0;
-- History search and filters read these.
CREATE INDEX IF NOT EXISTS history_status ON history(status, at DESC);
