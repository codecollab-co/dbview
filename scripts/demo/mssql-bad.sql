-- DBView demo database "demo_bad" (SQL Server): deliberately awkward structure, bad data and slow queries. Run by seed.sh with sqlcmd as sa.
SET NOCOUNT ON;
SET QUOTED_IDENTIFIER ON;
USE master;
GO
IF DB_ID('demo_bad') IS NOT NULL BEGIN ALTER DATABASE demo_bad SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE demo_bad; END
GO
CREATE DATABASE demo_bad;
GO
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo') CREATE LOGIN demo WITH PASSWORD = 'Demo_Pass1!', CHECK_POLICY = OFF;
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo_ro') CREATE LOGIN demo_ro WITH PASSWORD = 'Demo_Ro_Pass1!', CHECK_POLICY = OFF;
GO
USE demo_bad;
GO
CREATE USER demo FOR LOGIN demo;
ALTER ROLE db_owner ADD MEMBER demo;
CREATE USER demo_ro FOR LOGIN demo_ro;
ALTER ROLE db_datareader ADD MEMBER demo_ro;
GO
CREATE SCHEMA bad;
GO
SELECT TOP (300000) CAST(ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS INT) AS n INTO dbo._nums FROM sys.all_objects a CROSS JOIN sys.all_objects b;
GO
CREATE TABLE bad.no_pk (name NVARCHAR(50), qty INT, created DATE);
INSERT INTO bad.no_pk VALUES (N'apple', 1, '2026-01-01'), (N'apple', 1, '2026-01-01'), (N'apple', 1, '2026-01-01'), (N'pear', 2, '2026-01-02'), (NULL, NULL, NULL), (NULL, NULL, NULL);
CREATE TABLE bad.parents (id INT PRIMARY KEY, name NVARCHAR(50));
CREATE TABLE bad.children (id INT PRIMARY KEY, parent_id INT NULL, note NVARCHAR(100));
INSERT INTO bad.parents VALUES (1, N'real parent'), (2, N'another parent');
INSERT INTO bad.children VALUES (1, 1, N'fine'), (2, 2, N'fine'), (3, 99, N'orphan: parent 99 does not exist'), (4, 100, N'orphan'), (5, NULL, N'no parent at all');
ALTER TABLE bad.children WITH NOCHECK ADD CONSTRAINT children_parent_fk FOREIGN KEY (parent_id) REFERENCES bad.parents (id);
CREATE TABLE bad.amounts (id INT PRIMARY KEY, amount DECIMAL(10,2));
INSERT INTO bad.amounts VALUES (1, 10), (2, -5), (3, 0);
ALTER TABLE bad.amounts WITH NOCHECK ADD CONSTRAINT amounts_positive CHECK (amount > 0);
CREATE TABLE bad.[Order] ([select] INT PRIMARY KEY, [from] NVARCHAR(20), [CamelCase] NVARCHAR(20), [first name] NVARCHAR(20), [weird]]bracket] NVARCHAR(20), [ünïcödé] NVARCHAR(20), [emoji🙂] NVARCHAR(20));
INSERT INTO bad.[Order] VALUES (1, N'a', N'b', N'c', N'd', N'e', N'f'), (2, NULL, NULL, NULL, NULL, NULL, NULL);
CREATE TABLE bad.dates_as_text (id INT PRIMARY KEY, d NVARCHAR(30), n NVARCHAR(30), flag NVARCHAR(10));
INSERT INTO bad.dates_as_text VALUES (1, N'2026-12-02', N'10', N'true'), (2, N'02/12/2026', N'10.5', N'Y'), (3, N'12/02/2026', N'1,000.50', N'yes'), (4, N'2026-02-30', N'abc', N'1'),
  (5, N'not a date', N'', N''), (6, N'', NULL, NULL), (7, N' 2026-12-02 ', N' 7 ', N'TRUE'), (8, N'0000-00-00', N'1e3', N'f');
CREATE TABLE bad.exotic_types (id INT PRIMARY KEY, geo GEOGRAPHY, geom GEOMETRY, node HIERARCHYID, anyv SQL_VARIANT, doc XML, ts ROWVERSION, uid UNIQUEIDENTIFIER);
INSERT INTO bad.exotic_types (id, geo, geom, node, anyv, doc, uid) VALUES
  (1, geography::Point(47.65100, -122.34900, 4326), geometry::STGeomFromText('POLYGON((0 0, 4 0, 4 4, 0 4, 0 0))', 0), hierarchyid::Parse('/1/2/'), CAST(N'text' AS SQL_VARIANT), N'<a><b>1</b></a>', NEWID()),
  (2, NULL, NULL, hierarchyid::GetRoot(), CAST(12.5 AS SQL_VARIANT), NULL, NULL);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Spatial, hierarchyid and sql_variant values: the driver has no plain mapping, so the UI must show them as text and not fail.', @level0type = N'SCHEMA', @level0name = N'bad', @level1type = N'TABLE', @level1name = N'exotic_types';
CREATE TABLE bad.huge_cell (id INT PRIMARY KEY, label NVARCHAR(50), body NVARCHAR(MAX), blb VARBINARY(MAX));
INSERT INTO bad.huge_cell VALUES (1, N'5 MB single line', REPLICATE(CAST(N'0123456789' AS NVARCHAR(MAX)), 524288), NULL), (2, N'2 MB binary', NULL, CAST(REPLICATE(CAST(0x00FF7F80 AS VARBINARY(MAX)), 524288) AS VARBINARY(MAX)));
CREATE TABLE bad.empty_table (id INT PRIMARY KEY, name NVARCHAR(50), created DATETIME2 DEFAULT SYSUTCDATETIME());
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Zero rows: the empty state of the grid.', @level0type = N'SCHEMA', @level0name = N'bad', @level1type = N'TABLE', @level1name = N'empty_table';
CREATE TABLE bad.versioned (id INT PRIMARY KEY, price DECIMAL(10,2), valid_from DATETIME2 GENERATED ALWAYS AS ROW START NOT NULL, valid_to DATETIME2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (valid_from, valid_to))
  WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = bad.versioned_history));
INSERT INTO bad.versioned (id, price) VALUES (1, 10), (2, 20);
UPDATE bad.versioned SET price = 11 WHERE id = 1;
DECLARE @cols NVARCHAR(MAX) = (SELECT STRING_AGG(CAST(CONCAT('col_', RIGHT(CONCAT('000', n), 3), ' NVARCHAR(20)') AS NVARCHAR(MAX)), ', ') FROM dbo._nums WHERE n <= 250);
EXEC (N'CREATE TABLE bad.wide_table (id INT PRIMARY KEY, ' + @cols + N')');
DECLARE @vals NVARCHAR(MAX) = (SELECT STRING_AGG(CAST(CONCAT('CONCAT(''v'', n, ''_', n, ''')') AS NVARCHAR(MAX)), ', ') FROM dbo._nums WHERE n <= 250);
EXEC (N'INSERT INTO bad.wide_table SELECT n, ' + @vals + N' FROM dbo._nums WHERE n <= 50');
GO
CREATE VIEW bad.v_divide_by_zero AS SELECT n, 100 / (n - 5) AS result FROM (VALUES (1),(2),(3),(4),(5),(6),(7),(8),(9),(10)) v(n);
GO
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'SELECT * fails at row 5 (division by zero).', @level0type = N'SCHEMA', @level0name = N'bad', @level1type = N'VIEW', @level1name = N'v_divide_by_zero';
GO
CREATE PROCEDURE bad.always_fails AS BEGIN THROW 50001, 'this procedure always fails', 1; END
GO
CREATE PROCEDURE bad.noisy AS BEGIN
  RAISERROR('informational message one', 10, 1) WITH NOWAIT; SELECT 'first result set' AS msg; RAISERROR('informational message two', 10, 1) WITH NOWAIT; SELECT 'second result set' AS msg, 2 AS n;
END
GO
CREATE PROCEDURE bad.slow @seconds INT = 10 AS
BEGIN
  DECLARE @t CHAR(8) = CONVERT(CHAR(8), DATEADD(SECOND, @seconds, 0), 108);
  WAITFOR DELAY @t;
  SELECT @seconds AS slept_seconds;
END
GO
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'EXEC bad.slow 30 sleeps 30 seconds. Cancel it from the toolbar; the connection must stay usable.', @level0type = N'SCHEMA', @level0name = N'bad', @level1type = N'PROCEDURE', @level1name = N'slow';
GO
CREATE TABLE bad.unindexed_events (id BIGINT, user_id INT, kind VARCHAR(5), payload VARCHAR(70), at DATETIME2(0));
INSERT INTO bad.unindexed_events SELECT n, n % 5000, CHOOSE(1 + n % 4, 'a','b','c','d'), CONCAT(CONVERT(VARCHAR(32), HASHBYTES('MD5', CAST(n AS VARCHAR(10))), 2), CONVERT(VARCHAR(32), HASHBYTES('MD5', CAST(n * 7 AS VARCHAR(10))), 2)), DATEADD(SECOND, n * 10, '2026-01-01') FROM dbo._nums;
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'No primary key, no index. Try: SELECT COUNT(*) FROM bad.unindexed_events a JOIN bad.unindexed_events b ON a.payload = b.payload;', @level0type = N'SCHEMA', @level0name = N'bad', @level1type = N'TABLE', @level1name = N'unindexed_events';
GO
DROP TABLE dbo._nums;
CREATE TABLE dbo._demo_meta (k VARCHAR(40) PRIMARY KEY, v VARCHAR(100) NOT NULL);
INSERT INTO dbo._demo_meta VALUES ('version', '1'), ('seeded_at', CONVERT(VARCHAR(30), SYSUTCDATETIME(), 121));
GO
