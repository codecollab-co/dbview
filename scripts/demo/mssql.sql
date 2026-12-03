-- DBView demo database for SQL Server: database "demo", schema "shop". Run by scripts/demo/seed.sh with sqlcmd as sa; throwaway.
SET NOCOUNT ON;
SET QUOTED_IDENTIFIER ON;
USE master;
GO
IF DB_ID('demo') IS NOT NULL BEGIN ALTER DATABASE demo SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE demo; END
GO
CREATE DATABASE demo;
GO
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo') CREATE LOGIN demo WITH PASSWORD = 'Demo_Pass1!', CHECK_POLICY = OFF;
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo_ro') CREATE LOGIN demo_ro WITH PASSWORD = 'Demo_Ro_Pass1!', CHECK_POLICY = OFF;
GO
USE demo;
GO
CREATE USER demo FOR LOGIN demo;
ALTER ROLE db_owner ADD MEMBER demo;
CREATE USER demo_ro FOR LOGIN demo_ro;
ALTER ROLE db_datareader ADD MEMBER demo_ro;
GO
CREATE SCHEMA shop;
GO
-- numbers 1..1,000,000 (dropped at the end)
SELECT TOP (1000000) CAST(ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS INT) AS n INTO dbo._nums FROM sys.all_objects a CROSS JOIN sys.all_objects b CROSS JOIN sys.all_objects c;
CREATE UNIQUE CLUSTERED INDEX _nums_ix ON dbo._nums (n);
GO
CREATE FUNCTION dbo.h(@i BIGINT, @salt INT) RETURNS INT WITH SCHEMABINDING AS BEGIN RETURN ABS(CAST(SUBSTRING(HASHBYTES('MD5', CONCAT(@i, ':', @salt)), 1, 4) AS INT) % 2147483647); END
GO
-- ---------------------------------------------------------------- categories
CREATE TABLE shop.categories (
  id INT IDENTITY(1,1) PRIMARY KEY,
  parent_id INT NULL CONSTRAINT categories_parent_fk REFERENCES shop.categories (id),
  name NVARCHAR(100) NOT NULL,
  slug NVARCHAR(100) NOT NULL CONSTRAINT categories_slug_uq UNIQUE,
  description NVARCHAR(MAX) NULL
);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Product categories. parent_id points at another row of this table (a tree three levels deep).', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'categories';
INSERT INTO shop.categories (name, slug, parent_id) VALUES
  (N'Electronics', 'electronics', NULL), (N'Home & Garden', 'home-garden', NULL), (N'Books', 'books', NULL), (N'Clothing', 'clothing', NULL), (N'Toys', 'toys', NULL), (N'Food', 'food', NULL),
  (N'Phones', 'phones', 1), (N'Laptops', 'laptops', 1), (N'Audio', 'audio', 1), (N'Kitchen', 'kitchen', 2), (N'Garden tools', 'garden-tools', 2),
  (N'Fiction', 'fiction', 3), (N'Science', 'science', 3), (N'Comics', 'comics', 3), (N'Men', 'men', 4), (N'Women', 'women', 4), (N'Kids', 'kids', 4),
  (N'Board games', 'board-games', 5), (N'Puzzles', 'puzzles', 5), (N'Snacks', 'snacks', 6), (N'Tea & coffee', 'tea-coffee', 6),
  (N'Headphones', 'headphones', 9), (N'Speakers', 'speakers', 9), (N'Gaming laptops', 'gaming-laptops', 8), (N'Manga', 'manga', 14), (N'Chef knives', 'chef-knives', 10);
GO
-- ---------------------------------------------------------------- customers
CREATE TABLE shop.customers (
  id BIGINT IDENTITY(1,1) PRIMARY KEY,
  public_id UNIQUEIDENTIFIER NOT NULL CONSTRAINT customers_public_id_df DEFAULT NEWID(),
  email NVARCHAR(190) NOT NULL,
  full_name NVARCHAR(200) NOT NULL,
  display_name NVARCHAR(200) NULL,
  country CHAR(2) NOT NULL,
  status VARCHAR(10) NOT NULL CONSTRAINT customers_status_df DEFAULT 'active' CONSTRAINT customers_status_ck CHECK (status IN ('active','inactive','banned','pending')),
  birth_date DATE NULL,
  created_at DATETIMEOFFSET(3) NOT NULL CONSTRAINT customers_created_df DEFAULT SYSDATETIMEOFFSET(),
  updated_at DATETIME2(3) NULL,
  last_seen DATETIME2(0) NULL,
  preferences NVARCHAR(MAX) NOT NULL CONSTRAINT customers_prefs_df DEFAULT N'{}' CONSTRAINT customers_prefs_ck CHECK (ISJSON(preferences) = 1),
  bio NVARCHAR(MAX) NULL,
  notes NVARCHAR(MAX) NULL,
  avatar VARBINARY(MAX) NULL,
  lifetime_value DECIMAL(14,2) NOT NULL CONSTRAINT customers_ltv_df DEFAULT 0,
  loyalty_points BIGINT NOT NULL CONSTRAINT customers_points_df DEFAULT 0,
  email_domain AS (SUBSTRING(email, CHARINDEX('@', email) + 1, 100)) PERSISTED,
  row_version ROWVERSION
);
CREATE UNIQUE INDEX customers_email_uq ON shop.customers (email);
CREATE INDEX customers_country_created_idx ON shop.customers (country, created_at DESC) INCLUDE (lifetime_value);
CREATE INDEX customers_inactive_idx ON shop.customers (status) WHERE status <> 'active';
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'People who bought (or tried to buy) something. About 3,000 rows.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'customers';
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Test for NULL vs empty: NULL, empty string, spaces only, and the text NULL all occur.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'customers', @level2type = N'COLUMN', @level2name = N'notes';
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Some values are above 2^53 (9007199254740992); a UI that uses JavaScript numbers shows them wrong.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'customers', @level2type = N'COLUMN', @level2name = N'loyalty_points';
GO
INSERT INTO shop.customers (email, full_name, display_name, country, status, birth_date, created_at, last_seen, preferences, bio, notes, avatar, lifetime_value, loyalty_points)
SELECT
  LOWER(CONCAT(f.s, '.', l.s, n.n, '@example.', CHOOSE(1 + dbo.h(n.n,1) % 4, 'com','org','net','io'))),
  CONCAT(f.s, N' ', l.s),
  CASE n.n % 9 WHEN 0 THEN NULL
    WHEN 1 THEN CONCAT(f.s, N' ', CHOOSE(1 + dbo.h(n.n,2) % 5, N'🙂', N'🚀', N'🎧', N'🐙', N'❤️'))
    WHEN 2 THEN CHOOSE(1 + dbo.h(n.n,3) % 4, N'محمد علي', N'שלום עולם', N'فاطمة الزهراء', N'יוסי כהן')
    WHEN 3 THEN CHOOSE(1 + dbo.h(n.n,3) % 5, N'李雷', N'田中 太郎', N'김민준', N'Ñandú Ç', N'Ωmega Ж')
    ELSE f.s END,
  CHOOSE(1 + dbo.h(n.n,4) % 10, 'US','GB','DE','IN','JP','BR','FR','AE','IL','SE'),
  CHOOSE(1 + dbo.h(n.n,5) % 7, 'active','active','active','active','inactive','pending','banned'),
  CASE WHEN n.n % 17 = 0 THEN NULL ELSE DATEADD(DAY, dbo.h(n.n,6) % 20000, '1950-01-01') END,
  DATEADD(SECOND, dbo.h(n.n,8) % 86400, DATEADD(DAY, dbo.h(n.n,7) % 1400, CAST('2022-01-01 00:00:00 +00:00' AS DATETIMEOFFSET(3)))),
  CASE WHEN n.n % 6 = 0 THEN NULL ELSE DATEADD(DAY, dbo.h(n.n,9) % 330, '2026-01-01') END,
  CONCAT(N'{"newsletter": ', IIF(n.n % 3 = 0, 'true', 'false'), N', "theme": "', CHOOSE(1 + n.n % 3, 'light','dark','auto'), N'", "lang": "', CHOOSE(1 + dbo.h(n.n,10) % 5, 'en','de','hi','ja','pt'), N'", "notifications": {"email": ', IIF(n.n % 2 = 0, 'true', 'false'), N', "sms": ', IIF(n.n % 5 = 0, 'true', 'false'), N'}}'),
  CASE WHEN n.n % 50 = 0 THEN REPLICATE(CAST(CONCAT(N'Lorem ipsum dolor sit amet, consectetur adipiscing elit. 日本語のテキスト 🙂 ', n.n, NCHAR(10)) AS NVARCHAR(MAX)), 600)
       WHEN n.n % 10 = 0 THEN CONCAT(N'Short bio of customer ', n.n) END,
  CASE WHEN n.n % 5 = 0 THEN NULL WHEN n.n % 7 = 0 THEN N'' WHEN n.n % 11 = 0 THEN N'   ' WHEN n.n % 13 = 0 THEN N'NULL' ELSE CONCAT(N'Prefers delivery after ', 9 + n.n % 9, N':00') END,
  CASE WHEN n.n % 10 = 0 THEN CAST(HASHBYTES('MD5', CAST(n.n AS VARCHAR(10))) AS VARBINARY(MAX)) END,
  ROUND((dbo.h(n.n,14) % 5000000) / 100.0, 2),
  CASE WHEN n.n % 100 = 0 THEN 9007199254740993 + n.n ELSE dbo.h(n.n,15) % 100000 END
FROM dbo._nums n
CROSS APPLY (SELECT CHOOSE(1 + dbo.h(n.n,16) % 20, N'Ada',N'José',N'Zoë',N'Søren',N'Priya',N'Łukasz',N'Anna',N'Mohammed',N'Yuki',N'Chen',N'Olga',N'Liam',N'Sofia',N'Noah',N'Aisha',N'Hugo',N'Mei',N'Ravi',N'Elena',N'Tom')) f(s)
CROSS APPLY (SELECT CHOOSE(1 + dbo.h(n.n,17) % 20, N'Lovelace',N'García',N'Müller',N'Nguyen',N'Sharma',N'Kowalski',N'Ivanov',N'Hassan',N'Tanaka',N'Silva',N'Smith',N'Dubois',N'Rossi',N'Cohen',N'Khan',N'Åberg',N'Wang',N'Patel',N'Novak',N'Brown')) l(s)
WHERE n.n <= 3000 ORDER BY n.n;
GO
INSERT INTO shop.customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  (N'o.brien+tag@example.com', N'Seán O''Brien', N'Seán "the Boss" O''Brien', 'IE', 'active', N'{"quote": "it''s \"fine\""}', CONCAT(N'two', NCHAR(10), N'lines', NCHAR(9), N'and a tab'), 9223372036854775807, 999999999999.99, NULL, NULL),
  (N'bobby@example.com', N'Robert''); DROP TABLE customers;--', N'🙂🙂🙂', 'US', 'active', N'[]', NULL, -9223372036854775807, 0.01, NULL, NULL),
  (N'rtl@example.com', N'محمد علي', N'שלום עולם مرحبا', 'AE', 'active', N'{"dir": "rtl"}', CONCAT(N'abc ', NCHAR(8207), N'עברית', NCHAR(8206), N' def'), 0, 0, NULL, NULL),
  (N'zero.width@example.com', CONCAT(N'Zero', NCHAR(8203), N'Width', NCHAR(160), N'Name'), CONCAT(N'e', NCHAR(769), N' (combining accent)'), 'FR', 'pending', N'{}', NULL, 0, 0, NULL, NULL),
  (N'long.name@example.com', REPLICATE(N'Averyveryverylongname ', 9), NULL, 'DE', 'inactive', N'{}', REPLICATE(CAST(N'x' AS NVARCHAR(MAX)), 10000), 1, 1, NULL, NULL),
  (N'image@example.com', N'Pixel Person', N'has a real 1x1 PNG avatar', 'US', 'active', N'{}', NULL, 7, 12.50, N'Avatar is a real PNG.',
     0x89504E470D0A1A0A0000000D49484452000000010000000108060000001F15C4890000000D49444154789C6364F8CFCF00000302010098A8A4CC0000000049454E44AE426082);
GO
-- ---------------------------------------------------------------- products
CREATE TABLE shop.products (
  id INT IDENTITY(1,1) PRIMARY KEY,
  sku VARCHAR(20) NOT NULL CONSTRAINT products_sku_uq UNIQUE,
  name NVARCHAR(200) NOT NULL,
  category_id INT NOT NULL CONSTRAINT products_category_fk REFERENCES shop.categories (id),
  price DECIMAL(12,4) NOT NULL CONSTRAINT products_price_ck CHECK (price >= 0),
  cost DECIMAL(12,4) NULL,
  weight_kg FLOAT NULL,
  attributes NVARCHAR(MAX) NULL CONSTRAINT products_attrs_ck CHECK (attributes IS NULL OR ISJSON(attributes) = 1),
  description NVARCHAR(MAX) NULL,
  image VARBINARY(MAX) NULL,
  in_stock BIT NOT NULL CONSTRAINT products_stock_df DEFAULT 1,
  release_date DATE NULL,
  discontinued_at DATETIMEOFFSET NULL
);
CREATE INDEX products_category_idx ON shop.products (category_id);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'About 500 products. price has four decimals on purpose.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'products';
GO
INSERT INTO shop.products (sku, name, category_id, price, cost, weight_kg, attributes, description, image, in_stock, release_date, discontinued_at)
SELECT CONCAT('SKU-', RIGHT(CONCAT('00000', n.n), 5)),
  CONCAT(CHOOSE(1 + dbo.h(n.n,1) % 8, N'Pro',N'Mini',N'Ultra',N'Classic',N'Eco',N'Smart',N'Turbo',N'Nano'), N' ',
         CHOOSE(1 + dbo.h(n.n,2) % 12, N'Phone',N'Laptop',N'Headset',N'Kettle',N'Novel',N'Shirt',N'Puzzle',N'Tea',N'Spade',N'Speaker',N'Jacket',N'Camera'), N' ', n.n),
  1 + dbo.h(n.n,3) % 25,
  ROUND((dbo.h(n.n,4) % 200000) / 100.0 + 0.99, 4),
  CASE WHEN n.n % 9 = 0 THEN NULL ELSE ROUND((dbo.h(n.n,4) % 150000) / 100.0, 4) END,
  CASE WHEN n.n % 12 = 0 THEN NULL ELSE (dbo.h(n.n,5) % 20000) / 1000.0 END,
  CASE WHEN n.n % 20 = 0 THEN NULL ELSE CONCAT(N'{"color": "', CHOOSE(1 + dbo.h(n.n,9) % 5, 'red','blue','black','white','green'), N'", "warranty_months": ', 12 * (1 + dbo.h(n.n,10) % 3), N', "eco": ', IIF(n.n % 3 = 0, 'true', 'false'), N', "specs": {"rating": ', (dbo.h(n.n,11) % 50) / 10.0, N', "tags": ["a", "b', n.n % 5, N'"]}}') END,
  CASE WHEN n.n % 25 = 0 THEN REPLICATE(CAST(CONCAT(N'A long product description that wraps over many lines. ', NCHAR(10)) AS NVARCHAR(MAX)), 300) ELSE CONCAT(N'Description of product ', n.n) END,
  CASE WHEN n.n % 30 = 0 THEN CAST(REPLICATE(CAST(0x89504E47 AS VARBINARY(MAX)), 200) AS VARBINARY(MAX)) END,
  IIF(n.n % 7 <> 0, 1, 0),
  DATEADD(DAY, dbo.h(n.n,12) % 3000, '2018-01-01'),
  CASE WHEN n.n % 40 = 0 THEN CAST('2025-06-01 12:00:00 +05:30' AS DATETIMEOFFSET) END
FROM dbo._nums n WHERE n.n <= 500 ORDER BY n.n;
GO
-- ---------------------------------------------------------------- orders, items, payments
CREATE TABLE shop.orders (
  id BIGINT IDENTITY(1,1) PRIMARY KEY,
  customer_id BIGINT NOT NULL CONSTRAINT orders_customer_fk REFERENCES shop.customers (id),
  status VARCHAR(10) NOT NULL CONSTRAINT orders_status_df DEFAULT 'new' CONSTRAINT orders_status_ck CHECK (status IN ('new','paid','shipped','delivered','cancelled','refunded')),
  placed_at DATETIMEOFFSET(0) NOT NULL,
  shipped_at DATETIMEOFFSET(0) NULL,
  total DECIMAL(14,2) NOT NULL CONSTRAINT orders_total_df DEFAULT 0,
  currency CHAR(3) NOT NULL CONSTRAINT orders_currency_df DEFAULT 'USD',
  shipping_address NVARCHAR(MAX) NULL CONSTRAINT orders_addr_ck CHECK (shipping_address IS NULL OR ISJSON(shipping_address) = 1),
  notes NVARCHAR(MAX) NULL
);
CREATE INDEX orders_customer_idx ON shop.orders (customer_id);
CREATE INDEX orders_placed_idx ON shop.orders (placed_at);
CREATE INDEX orders_open_idx ON shop.orders (status, placed_at) WHERE status IN ('new', 'paid');
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'About 8,000 orders; total is the sum of order_items.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'orders';
GO
INSERT INTO shop.orders (customer_id, status, placed_at, currency, shipping_address, notes)
SELECT 1 + dbo.h(n.n,1) % 3000,
  CHOOSE(1 + dbo.h(n.n,2) % 8, 'new','paid','shipped','delivered','delivered','delivered','cancelled','refunded'),
  DATEADD(SECOND, dbo.h(n.n,4) % 86400, DATEADD(DAY, dbo.h(n.n,3) % 700, CAST('2025-01-01 00:00:00 +00:00' AS DATETIMEOFFSET(0)))),
  CHOOSE(1 + dbo.h(n.n,5) % 6, 'USD','USD','EUR','GBP','INR','JPY'),
  CASE WHEN n.n % 10 = 0 THEN NULL ELSE CONCAT(N'{"city": "', CHOOSE(1 + dbo.h(n.n,6) % 5, 'Pune','Berlin','Osaka','Austin','Lyon'), N'", "zip": "', RIGHT(CONCAT('00000', dbo.h(n.n,7) % 99999), 5), N'", "gift": ', IIF(n.n % 9 = 0, 'true', 'false'), N'}') END,
  CASE WHEN n.n % 6 = 0 THEN NULL WHEN n.n % 20 = 0 THEN N'' WHEN n.n % 33 = 0 THEN N'Leave with the neighbour 🏠' END
FROM dbo._nums n WHERE n.n <= 8000 ORDER BY n.n;
UPDATE shop.orders SET shipped_at = DATEADD(HOUR, 51, placed_at) WHERE status IN ('shipped', 'delivered', 'refunded');
GO
CREATE TABLE shop.order_items (
  order_id BIGINT NOT NULL CONSTRAINT order_items_order_fk REFERENCES shop.orders (id) ON DELETE CASCADE,
  line_no SMALLINT NOT NULL,
  product_id INT NOT NULL CONSTRAINT order_items_product_fk REFERENCES shop.products (id),
  quantity INT NOT NULL CONSTRAINT order_items_qty_ck CHECK (quantity > 0),
  unit_price DECIMAL(12,4) NOT NULL,
  discount DECIMAL(5,4) NOT NULL CONSTRAINT order_items_discount_df DEFAULT 0,
  line_total AS (ROUND(quantity * unit_price * (1 - discount), 2)) PERSISTED,
  CONSTRAINT order_items_pk PRIMARY KEY (order_id, line_no)
);
CREATE INDEX order_items_product_idx ON shop.order_items (product_id);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Composite primary key (order_id, line_no). About 24,000 rows.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'order_items';
GO
INSERT INTO shop.order_items (order_id, line_no, product_id, quantity, unit_price, discount)
SELECT o.id, n.n, p.id, 1 + dbo.h(o.id * 10 + n.n, 2) % 5, p.price, CASE WHEN dbo.h(o.id * 10 + n.n, 3) % 4 = 0 THEN 0.1 ELSE 0 END
FROM shop.orders o JOIN dbo._nums n ON n.n <= 1 + dbo.h(o.id, 20) % 5
JOIN shop.products p ON p.id = 1 + dbo.h(o.id * 10 + n.n, 1) % 500;
UPDATE o SET total = s.t FROM shop.orders o JOIN (SELECT order_id, SUM(line_total) t FROM shop.order_items GROUP BY order_id) s ON s.order_id = o.id;
GO
CREATE TABLE shop.payments (
  id UNIQUEIDENTIFIER NOT NULL PRIMARY KEY,
  order_id BIGINT NOT NULL CONSTRAINT payments_order_fk REFERENCES shop.orders (id) ON DELETE CASCADE,
  method VARCHAR(15) NOT NULL CONSTRAINT payments_method_ck CHECK (method IN ('card','paypal','bank_transfer','voucher','crypto')),
  amount DECIMAL(14,2) NOT NULL,
  paid_at DATETIMEOFFSET(0) NULL,
  provider_ref VARCHAR(40) NULL,
  raw_response NVARCHAR(MAX) NULL
);
CREATE INDEX payments_order_idx ON shop.payments (order_id);
INSERT INTO shop.payments (id, order_id, method, amount, paid_at, provider_ref, raw_response)
SELECT CAST(HASHBYTES('MD5', CONCAT('pay', o.id)) AS UNIQUEIDENTIFIER), o.id,
  CHOOSE(1 + dbo.h(o.id,30) % 7, 'card','card','card','paypal','bank_transfer','voucher','crypto'), o.total,
  CASE WHEN o.status = 'new' THEN NULL ELSE DATEADD(MINUTE, 5, o.placed_at) END,
  CASE WHEN o.id % 8 = 0 THEN NULL ELSE CONCAT('ref_', LOWER(SUBSTRING(CONVERT(VARCHAR(32), HASHBYTES('MD5', CAST(o.id AS VARCHAR(20))), 2), 1, 12))) END,
  CASE WHEN o.id % 3 = 0 THEN CONCAT(N'{"ok": ', IIF(o.status <> 'cancelled', 'true', 'false'), N', "code": ', 200 + o.id % 3, N', "trace": [1, 2.50, "x", null]}') END
FROM shop.orders o WHERE o.status <> 'cancelled';
GO
-- ---------------------------------------------------------------- audit log, trigger, view, function, procedures, sequence
CREATE TABLE shop.audit_log (
  id BIGINT IDENTITY(1,1) PRIMARY KEY, table_name VARCHAR(64) NOT NULL, row_id BIGINT NOT NULL, old_value VARCHAR(100) NULL, new_value VARCHAR(100) NULL,
  changed_at DATETIME2(3) NOT NULL CONSTRAINT audit_changed_df DEFAULT SYSUTCDATETIME()
);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Filled by the trigger orders_audit_trg: change an order status and a row appears here.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'audit_log';
GO
CREATE TRIGGER shop.orders_audit_trg ON shop.orders AFTER UPDATE AS
BEGIN
  SET NOCOUNT ON;
  INSERT INTO shop.audit_log (table_name, row_id, old_value, new_value)
  SELECT 'orders', i.id, d.status, i.status FROM inserted i JOIN deleted d ON d.id = i.id WHERE i.status <> d.status;
END
GO
CREATE VIEW shop.order_summary AS
SELECT o.id AS order_id, c.id AS customer_id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total,
       COUNT(i.line_no) AS line_count, COALESCE(SUM(i.quantity), 0) AS units
FROM shop.orders o JOIN shop.customers c ON c.id = o.customer_id LEFT JOIN shop.order_items i ON i.order_id = o.id
GROUP BY o.id, c.id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total;
GO
CREATE FUNCTION shop.customer_total(@customer BIGINT) RETURNS DECIMAL(14,2) AS
BEGIN RETURN (SELECT COALESCE(SUM(total), 0) FROM shop.orders WHERE customer_id = @customer AND status NOT IN ('cancelled', 'refunded')); END
GO
CREATE PROCEDURE shop.top_customers @limit INT = 10 AS
BEGIN SELECT TOP (@limit) c.id AS customer_id, c.full_name, shop.customer_total(c.id) AS total FROM shop.customers c ORDER BY total DESC, c.id; END
GO
CREATE PROCEDURE shop.cancel_stale_orders @days INT, @cancelled INT OUTPUT AS
BEGIN UPDATE shop.orders SET status = 'cancelled' WHERE status = 'new' AND placed_at < DATEADD(DAY, -@days, SYSDATETIMEOFFSET()); SET @cancelled = @@ROWCOUNT; END
GO
CREATE PROCEDURE shop.slow_count @seconds INT = 10 AS
BEGIN
  DECLARE @t CHAR(8) = CONVERT(CHAR(8), DATEADD(SECOND, @seconds, 0), 108);
  WAITFOR DELAY @t;
  SELECT COUNT(*) AS orders FROM shop.orders;
END
GO
CREATE SEQUENCE shop.invoice_seq START WITH 100000 INCREMENT BY 1;
GO
-- ---------------------------------------------------------------- type zoo, text zoo, time zones
CREATE TABLE shop.type_zoo (
  id INT PRIMARY KEY, note NVARCHAR(100),
  i8 TINYINT, i16 SMALLINT, i32 INT, i64 BIGINT, n_exact DECIMAL(38,18), money_amt MONEY, small_money SMALLMONEY, f64 FLOAT, f32 REAL, b BIT,
  chr CHAR(5), vchr VARCHAR(10), nchr NVARCHAR(10), txt NVARCHAR(MAX), vbin VARBINARY(MAX),
  d DATE, t TIME(7), dt DATETIME, dt2 DATETIME2(7), sdt SMALLDATETIME, dto DATETIMEOFFSET(7),
  uid UNIQUEIDENTIFIER, doc XML, anyv SQL_VARIANT
);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'One row per interesting value for every common SQL Server type. Row 1 ordinary, 2 maximums, 3 minimums, 4 all NULL.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'type_zoo';
GO
INSERT INTO shop.type_zoo VALUES
 (1, N'ordinary values', 1, 1, 1, 1, 1.5, 12.34, 12.34, 1.5, 1.5, 1, 'ab', 'abc', N'abc', N'text', 0x00FF10, '2026-12-02', '13:45:10.1234567', '2026-12-02 13:45:10.123', '2026-12-02 13:45:10.1234567', '2026-12-02 13:45', '2026-12-02 13:45:10.1234567 +05:30',
  'A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11', N'<root><item id="1">x</item></root>', CAST(N'variant text' AS SQL_VARIANT)),
 (2, N'maximums', 255, 32767, 2147483647, 9223372036854775807, 12345678901234567890.123456789012345678, 922337203685477.5807, 214748.3647, 1.7976931348623157E308, 3.4028235E38, 0, 'zzzzz', 'zzzzzzzzzz', N'zzzzzzzzzz', REPLICATE(CAST(N'long ' AS NVARCHAR(MAX)), 2000), 0xFFFFFFFFFFFFFFFF,
  '9999-12-31', '23:59:59.9999999', '9999-12-31 23:59:59.997', '9999-12-31 23:59:59.9999999', '2079-06-06 23:59', '9999-12-31 09:59:59.9999999 -14:00',
  'FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF', N'<a/>', CAST(9223372036854775807 AS SQL_VARIANT)),
 (3, N'minimums', 0, -32768, -2147483648, -9223372036854775808, -12345678901234567890.123456789012345678, -922337203685477.5808, -214748.3648, -1.7976931348623157E308, -3.4028235E38, NULL, '', '', N'', N'', 0x,
  '0001-01-01', '00:00:00', '1753-01-01 00:00:00', '0001-01-01 00:00:00', '1900-01-01 00:00', '0001-01-01 14:00:00 +14:00',
  '00000000-0000-0000-0000-000000000000', N'<?xml version="1.0"?><x/>', CAST(CAST('2026-12-02' AS DATE) AS SQL_VARIANT));
INSERT INTO shop.type_zoo (id, note) VALUES (4, N'all NULL');
GO
CREATE TABLE shop.text_zoo (id INT IDENTITY(1,1) PRIMARY KEY, label NVARCHAR(100) NOT NULL, val NVARCHAR(MAX) NULL);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'Strings that break naive UIs: NULL vs empty, quotes, newlines, unicode, emoji, right-to-left, control characters, huge values.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'text_zoo';
GO
INSERT INTO shop.text_zoo (label, val) VALUES
 (N'NULL', NULL), (N'empty string', N''), (N'one space', N' '), (N'the word NULL', N'NULL'), (N'the word null in lower case', N'null'), (N'zero', N'0'), (N'false', N'false'),
 (N'leading and trailing spaces', N'   padded   '), (N'newline', CONCAT(N'line one', NCHAR(10), N'line two')), (N'CRLF', CONCAT(N'a', NCHAR(13), NCHAR(10), N'b')), (N'tab', CONCAT(N'a', NCHAR(9), N'b')), (N'single quote', N'it''s'),
 (N'double quote', N'say "hi"'), (N'backslash', N'C:\Users\demo\file.txt'), (N'percent and underscore', N'100%_sure'), (N'SQL injection lookalike', N'''; DROP TABLE x; --'),
 (N'HTML', N'<script>alert(1)</script> &amp; <b>bold</b>'), (N'JSON in text', N'{"a": 1, "b": [true, null]}'), (N'CSV trap', CONCAT(N'a,"b",c', NCHAR(10), N'1,2,3')),
 (N'emoji', N'😀🎉🚀👨‍👩‍👧‍👦🏳️‍🌈'), (N'emoji with skin tone', N'👋🏽'), (N'flags', N'🇮🇳🇯🇵🇩🇪'), (N'Hindi', N'नमस्ते दुनिया'), (N'Japanese', N'こんにちは世界'), (N'Chinese', N'你好，世界'),
 (N'Arabic (right to left)', N'مرحبا بالعالم'), (N'Hebrew (right to left)', N'שלום עולם'), (N'mixed direction', N'Order #42 من أحمد to שרה'), (N'combining accents', CONCAT(N'e', NCHAR(769), N' vs ', NCHAR(233))),
 (N'zero-width space', CONCAT(N'a', NCHAR(8203), N'b')), (N'right-to-left override', CONCAT(N'abc', NCHAR(8238), N'def')), (N'non-breaking space', CONCAT(N'a', NCHAR(160), N'b')), (N'wide characters', N'ＡＢＣ１２３'),
 (N'ESC and bell control characters', CONCAT(N'a', NCHAR(27), N'[31mred', NCHAR(7))), (N'very long line, no spaces', REPLICATE(CAST(N'abcdefghij' AS NVARCHAR(MAX)), 5000)),
 (N'100 KB of lines', (SELECT STRING_AGG(CAST(CONCAT(N'line ', n) AS NVARCHAR(MAX)), NCHAR(10)) FROM dbo._nums WHERE n <= 15000)),
 (N'1 MB text', REPLICATE(CAST(N'0123456789abcdef' AS NVARCHAR(MAX)), 65536));
GO
CREATE TABLE shop.tz_samples (id INT PRIMARY KEY, label NVARCHAR(100) NOT NULL, dto DATETIMEOFFSET(3) NULL, dt2 DATETIME2(3) NULL, tz_name VARCHAR(40) NULL);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'datetimeoffset keeps the offset; datetime2 has none. The same instants as the PostgreSQL tz_samples.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'tz_samples';
INSERT INTO shop.tz_samples VALUES
 (1, N'UTC midnight', '2026-03-29 00:00:00 +00:00', '2026-03-29 00:00:00', 'UTC'),
 (2, N'India +05:30', '2026-03-29 05:30:00 +05:30', '2026-03-29 05:30:00', 'Asia/Kolkata'),
 (3, N'Nepal +05:45', '2026-03-29 05:45:00 +05:45', '2026-03-29 05:45:00', 'Asia/Kathmandu'),
 (4, N'New York -04:00 (DST)', '2026-03-28 20:00:00 -04:00', '2026-03-28 20:00:00', 'America/New_York'),
 (5, N'microseconds', '2026-12-02 10:11:12.123 +00:00', '2026-12-02 10:11:12.123', 'UTC'),
 (6, N'year 9999 at -14:00', '9999-12-31 09:59:59 -14:00', '9999-12-31 10:00:00', NULL),
 (7, N'NULL', NULL, NULL, NULL);
GO
-- ---------------------------------------------------------------- big_events: 1,000,000 rows
CREATE TABLE shop.big_events (
  id BIGINT NOT NULL PRIMARY KEY, occurred_at DATETIME2(0) NOT NULL, user_id INT NOT NULL, event_type VARCHAR(20) NOT NULL,
  amount DECIMAL(12,2) NULL, payload NVARCHAR(200) NULL, ip VARCHAR(15) NULL, note NVARCHAR(100) NULL
);
EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'1,000,000 rows. Use it to test streaming, paging, scrolling, export and Cancel.', @level0type = N'SCHEMA', @level0name = N'shop', @level1type = N'TABLE', @level1name = N'big_events';
GO
INSERT INTO shop.big_events
SELECT n, DATEADD(SECOND, n * 30, '2025-01-01'), 1 + ABS(CAST(SUBSTRING(x.v, 1, 4) AS INT) % 2147483647) % 50000,
  CHOOSE(1 + ABS(CAST(SUBSTRING(x.v, 5, 4) AS INT) % 2147483647) % 8, 'page_view','click','login','logout','purchase','refund','error','signup'),
  CASE WHEN n % 3 = 0 THEN NULL ELSE (ABS(CAST(SUBSTRING(x.v, 9, 4) AS INT) % 2147483647) % 1000000) / 100.0 END,
  CONCAT('{"n": ', n % 100, ', "ok": ', IIF(n % 9 <> 0, 'true', 'false'), '}'),
  CONCAT('10.', CAST(SUBSTRING(x.v, 13, 1) AS TINYINT), '.', CAST(SUBSTRING(x.v, 14, 1) AS TINYINT), '.', CAST(SUBSTRING(x.v, 15, 1) AS TINYINT) % 254 + 1),
  CASE WHEN n % 10 = 0 THEN CONCAT(N'event number ', n, N' 🙂') WHEN n % 10 = 1 THEN N'' END
FROM dbo._nums CROSS APPLY (SELECT HASHBYTES('MD5', CAST(n AS VARCHAR(10))) AS v) x;
CREATE INDEX big_events_type_idx ON shop.big_events (event_type);
GO
-- ---------------------------------------------------------------- cleanup, meta
DROP FUNCTION dbo.h;
DROP TABLE dbo._nums;
CREATE TABLE dbo._demo_meta (k VARCHAR(40) PRIMARY KEY, v VARCHAR(100) NOT NULL);
INSERT INTO dbo._demo_meta VALUES ('version', '1'), ('seeded_at', CONVERT(VARCHAR(30), SYSUTCDATETIME(), 121));
GO
