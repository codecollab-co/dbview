-- DBView demo database for SQLite: .dbview-demo/shop.db. Run by scripts/demo/seed.sh inside .dbview-demo with a new empty file.
-- SQLite has no schemas, functions, procedures, comments or enums; the closest things are used and noted in table _readme.
PRAGMA foreign_keys = ON;

-- Deterministic pseudo-random numbers: _h(k) holds 20 hash columns for every key 1..80100.
CREATE TEMP TABLE _h AS
WITH RECURSIVE n(k) AS (SELECT 1 UNION ALL SELECT k + 1 FROM n WHERE k < 80100)
SELECT k,
  (((k * 2654435761 + 1 * 40503) % 4294967291) * 48271 % 2147483647) AS h1,  (((k * 2654435761 + 2 * 40503) % 4294967291) * 48271 % 2147483647) AS h2,
  (((k * 2654435761 + 3 * 40503) % 4294967291) * 48271 % 2147483647) AS h3,  (((k * 2654435761 + 4 * 40503) % 4294967291) * 48271 % 2147483647) AS h4,
  (((k * 2654435761 + 5 * 40503) % 4294967291) * 48271 % 2147483647) AS h5,  (((k * 2654435761 + 6 * 40503) % 4294967291) * 48271 % 2147483647) AS h6,
  (((k * 2654435761 + 7 * 40503) % 4294967291) * 48271 % 2147483647) AS h7,  (((k * 2654435761 + 8 * 40503) % 4294967291) * 48271 % 2147483647) AS h8,
  (((k * 2654435761 + 9 * 40503) % 4294967291) * 48271 % 2147483647) AS h9,  (((k * 2654435761 + 10 * 40503) % 4294967291) * 48271 % 2147483647) AS h10,
  (((k * 2654435761 + 11 * 40503) % 4294967291) * 48271 % 2147483647) AS h11, (((k * 2654435761 + 12 * 40503) % 4294967291) * 48271 % 2147483647) AS h12,
  (((k * 2654435761 + 13 * 40503) % 4294967291) * 48271 % 2147483647) AS h13, (((k * 2654435761 + 14 * 40503) % 4294967291) * 48271 % 2147483647) AS h14,
  (((k * 2654435761 + 15 * 40503) % 4294967291) * 48271 % 2147483647) AS h15, (((k * 2654435761 + 16 * 40503) % 4294967291) * 48271 % 2147483647) AS h16,
  (((k * 2654435761 + 17 * 40503) % 4294967291) * 48271 % 2147483647) AS h17, (((k * 2654435761 + 20 * 40503) % 4294967291) * 48271 % 2147483647) AS h20,
  (((k * 2654435761 + 30 * 40503) % 4294967291) * 48271 % 2147483647) AS h30
FROM n;
CREATE INDEX temp._h_k ON _h (k);
CREATE TEMP TABLE _first (i INTEGER PRIMARY KEY, s TEXT);
INSERT INTO _first VALUES (0,'Ada'),(1,'José'),(2,'Zoë'),(3,'Søren'),(4,'Priya'),(5,'Łukasz'),(6,'Anna'),(7,'Mohammed'),(8,'Yuki'),(9,'Chen'),
  (10,'Olga'),(11,'Liam'),(12,'Sofia'),(13,'Noah'),(14,'Aisha'),(15,'Hugo'),(16,'Mei'),(17,'Ravi'),(18,'Elena'),(19,'Tom');
CREATE TEMP TABLE _last (i INTEGER PRIMARY KEY, s TEXT);
INSERT INTO _last VALUES (0,'Lovelace'),(1,'García'),(2,'Müller'),(3,'Nguyen'),(4,'Sharma'),(5,'Kowalski'),(6,'Ivanov'),(7,'Hassan'),(8,'Tanaka'),(9,'Silva'),
  (10,'Smith'),(11,'Dubois'),(12,'Rossi'),(13,'Cohen'),(14,'Khan'),(15,'Åberg'),(16,'Wang'),(17,'Patel'),(18,'Novak'),(19,'Brown');

CREATE TABLE _readme (object TEXT PRIMARY KEY, what TEXT NOT NULL);

-- ---------------------------------------------------------------- categories (self foreign key)
CREATE TABLE categories (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  parent_id   INTEGER REFERENCES categories (id) ON DELETE SET NULL,
  name        TEXT NOT NULL,
  slug        TEXT NOT NULL UNIQUE,
  description TEXT
);
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Electronics', 'electronics', NULL), ('Home & Garden', 'home-garden', NULL), ('Books', 'books', NULL),
  ('Clothing', 'clothing', NULL), ('Toys', 'toys', NULL), ('Food', 'food', NULL),
  ('Phones', 'phones', 1), ('Laptops', 'laptops', 1), ('Audio', 'audio', 1), ('Kitchen', 'kitchen', 2), ('Garden tools', 'garden-tools', 2),
  ('Fiction', 'fiction', 3), ('Science', 'science', 3), ('Comics', 'comics', 3), ('Men', 'men', 4), ('Women', 'women', 4), ('Kids', 'kids', 4),
  ('Board games', 'board-games', 5), ('Puzzles', 'puzzles', 5), ('Snacks', 'snacks', 6), ('Tea & coffee', 'tea-coffee', 6),
  ('Headphones', 'headphones', 9), ('Speakers', 'speakers', 9), ('Gaming laptops', 'gaming-laptops', 8), ('Manga', 'manga', 14), ('Chef knives', 'chef-knives', 10);

-- ---------------------------------------------------------------- customers
CREATE TABLE customers (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  email          VARCHAR(190) NOT NULL,
  full_name      VARCHAR(200) NOT NULL,
  display_name   VARCHAR(200),
  country        CHAR(2) NOT NULL,
  status         TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','inactive','banned','pending')),
  birth_date     DATE,
  created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at     DATETIME,
  last_seen      DATETIME,
  preferences    JSON NOT NULL DEFAULT '{}' CHECK (json_valid(preferences)),
  tags           TEXT NOT NULL DEFAULT '[]',
  bio            TEXT,
  notes          TEXT,
  avatar         BLOB,
  lifetime_value DECIMAL(14,2) NOT NULL DEFAULT 0,
  loyalty_points BIGINT NOT NULL DEFAULT 0,
  email_domain   TEXT GENERATED ALWAYS AS (substr(email, instr(email, '@') + 1)) STORED,
  name_length    INTEGER GENERATED ALWAYS AS (length(full_name)) VIRTUAL
);
CREATE UNIQUE INDEX customers_email_lower_idx ON customers (lower(email));
CREATE INDEX customers_status_idx ON customers (status) WHERE status <> 'active';
CREATE INDEX customers_country_created_idx ON customers (country, created_at DESC, lifetime_value);
INSERT INTO _readme VALUES ('customers', 'About 3,000 people. display_name has unicode, emoji and right-to-left text. notes: NULL, empty, spaces only and the text NULL all occur. loyalty_points: some values are above 2^53 (9007199254740992). bio: some rows hold 50 KB. last_seen is NULL for some, tags is a JSON array in text.');

CREATE TRIGGER customers_touch AFTER UPDATE ON customers FOR EACH ROW WHEN NEW.updated_at IS OLD.updated_at
BEGIN UPDATE customers SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id; END;

INSERT INTO customers (email, full_name, display_name, country, status, birth_date, created_at, last_seen, preferences, tags, bio, notes, avatar, lifetime_value, loyalty_points)
SELECT
  lower(f.s) || '.' || lower(l.s) || h.k || '@example.' || json_extract('["com","org","net","io"]', '$[' || (h.h1 % 4) || ']'),
  f.s || ' ' || l.s,
  CASE h.k % 9 WHEN 0 THEN NULL
    WHEN 1 THEN f.s || ' ' || json_extract('["🙂","🚀","🎧","🐙","👩🏽‍💻","🇮🇳","❤️"]', '$[' || (h.h2 % 7) || ']')
    WHEN 2 THEN json_extract('["محمد علي","שלום עולם","فاطمة الزهراء","יוסי כהן"]', '$[' || (h.h3 % 4) || ']')
    WHEN 3 THEN json_extract('["李雷","田中 太郎","김민준","Ñandú Ç","Ωmega Ж"]', '$[' || (h.h3 % 5) || ']')
    ELSE f.s END,
  json_extract('["US","GB","DE","IN","JP","BR","FR","AE","IL","SE"]', '$[' || (h.h4 % 10) || ']'),
  json_extract('["active","active","active","active","inactive","pending","banned"]', '$[' || (h.h5 % 7) || ']'),
  CASE WHEN h.k % 17 = 0 THEN NULL ELSE date('1950-01-01', '+' || (h.h6 % 20000) || ' days') END,
  datetime('2022-01-01', '+' || (h.h7 % 1400) || ' days', '+' || (h.h8 % 86400) || ' seconds'),
  CASE WHEN h.k % 6 = 0 THEN NULL ELSE datetime('2026-01-01', '+' || (h.h9 % 330) || ' days') END,
  json_object('newsletter', json(CASE WHEN h.k % 3 = 0 THEN 'true' ELSE 'false' END), 'theme', json_extract('["light","dark","auto"]', '$[' || (h.k % 3) || ']'),
              'lang', json_extract('["en","de","hi","ja","pt"]', '$[' || (h.h10 % 5) || ']'),
              'notifications', json_object('email', json(CASE WHEN h.k % 2 = 0 THEN 'true' ELSE 'false' END), 'sms', json(CASE WHEN h.k % 5 = 0 THEN 'true' ELSE 'false' END))),
  CASE h.k % 4 WHEN 0 THEN '[]' WHEN 1 THEN '["vip"]' WHEN 2 THEN '["newsletter","beta"]' ELSE '["wholesale","net30",null]' END,
  CASE WHEN h.k % 50 = 0 THEN replace(hex(zeroblob(600)), '00', 'Lorem ipsum dolor sit amet, consectetur adipiscing elit. 日本語のテキスト 🙂 ' || h.k || char(10))
       WHEN h.k % 10 = 0 THEN 'Short bio of customer ' || h.k END,
  CASE WHEN h.k % 5 = 0 THEN NULL WHEN h.k % 7 = 0 THEN '' WHEN h.k % 11 = 0 THEN '   ' WHEN h.k % 13 = 0 THEN 'NULL'
       ELSE 'Prefers delivery after ' || (9 + h.k % 9) || ':00' END,
  CASE WHEN h.k % 10 = 0 THEN unhex(substr(hex(h.k || 'seed-seed-seed'), 1, 32)) WHEN h.k % 400 = 1 THEN unhex(replace(hex(zeroblob(32768)), '00', '89ab')) END,
  round((h.h14 % 5000000) / 100.0, 2),
  CASE WHEN h.k % 100 = 0 THEN 9007199254740993 + h.k ELSE h.h15 % 100000 END
FROM _h h JOIN _first f ON f.i = h.h16 % 20 JOIN _last l ON l.i = h.h17 % 20
WHERE h.k <= 3000 ORDER BY h.k;

INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  ('o.brien+tag@example.com', 'Seán O''Brien', 'Seán "the Boss" O''Brien', 'IE', 'active', '{"quote": "it''s \"fine\""}', 'two' || char(10) || 'lines' || char(9) || 'and a tab', 9223372036854775807, 999999999999.99, NULL, NULL),
  ('bobby@example.com', 'Robert''); DROP TABLE customers;--', '🙂🙂🙂', 'US', 'active', '[]', NULL, -9223372036854775807, 0.01, NULL, NULL),
  ('rtl@example.com', 'محمد علي', 'שלום עולם مرحبا', 'AE', 'active', '{"dir": "rtl"}', 'abc ' || char(8207) || 'עברית' || char(8206) || ' def', 0, 0, NULL, NULL),
  ('zero.width@example.com', 'Zero' || char(8203) || 'Width' || char(160) || 'Name', 'e' || char(769) || ' (combining accent)', 'FR', 'pending', '{}', NULL, 0, 0, NULL, NULL),
  ('long.name@example.com', replace(hex(zeroblob(12)), '00', 'Averyveryverylongname '), NULL, 'DE', 'inactive', '{}', replace(hex(zeroblob(5000)), '00', 'xx'), 1, 1, NULL, NULL),
  ('image@example.com', 'Pixel Person', 'has a real 1x1 PNG avatar', 'US', 'active', '{}', NULL, 7, 12.50, 'Avatar is a real PNG.',
     x'89504E470D0A1A0A0000000D49484452000000010000000108060000001F15C4890000000D49444154789C6364F8CFCF00000302010098A8A4CC0000000049454E44AE426082');

-- ---------------------------------------------------------------- products
CREATE TABLE products (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  sku             TEXT NOT NULL UNIQUE,
  name            TEXT NOT NULL,
  category_id     INTEGER NOT NULL REFERENCES categories (id),
  price           DECIMAL(12,4) NOT NULL CHECK (price >= 0),
  price_cents     INTEGER GENERATED ALWAYS AS (CAST(round(price * 100) AS INTEGER)) VIRTUAL,
  cost            DECIMAL(12,4),
  weight_kg       REAL,
  dims_cm         JSON,
  attributes      JSON,
  description     TEXT,
  image           BLOB,
  in_stock        BOOLEAN NOT NULL DEFAULT 1,
  release_date    DATE,
  discontinued_at DATETIME
);
CREATE INDEX products_category_idx ON products (category_id);
INSERT INTO _readme VALUES ('products', 'About 500 products. price is DECIMAL(12,4): SQLite stores it as a floating point number, so 0.1 + 0.2 style rounding shows; price_cents is the exact whole-number twin. in_stock is 0 or 1 (BOOLEAN is only a name here).');
INSERT INTO products (sku, name, category_id, price, cost, weight_kg, dims_cm, attributes, description, image, in_stock, release_date, discontinued_at)
SELECT 'SKU-' || substr('00000' || h.k, -5),
  json_extract('["Pro","Mini","Ultra","Classic","Eco","Smart","Turbo","Nano"]', '$[' || (h.h1 % 8) || ']') || ' ' ||
  json_extract('["Phone","Laptop","Headset","Kettle","Novel","Shirt","Puzzle","Tea","Spade","Speaker","Jacket","Camera"]', '$[' || (h.h2 % 12) || ']') || ' ' || h.k,
  1 + h.h3 % 25,
  round((h.h4 % 200000) / 100.0 + 0.99, 4),
  CASE WHEN h.k % 9 = 0 THEN NULL ELSE round((h.h4 % 150000) / 100.0, 4) END,
  CASE WHEN h.k % 12 = 0 THEN NULL ELSE (h.h5 % 20000) / 1000.0 END,
  CASE WHEN h.k % 4 = 0 THEN NULL ELSE json_array(h.h6 % 90 + 1, h.h7 % 90 + 1, h.h8 % 90 + 1) END,
  CASE WHEN h.k % 20 = 0 THEN NULL ELSE json_object('color', json_extract('["red","blue","black","white","green"]', '$[' || (h.h9 % 5) || ']'),
        'warranty_months', 12 * (1 + h.h10 % 3), 'eco', json(CASE WHEN h.k % 3 = 0 THEN 'true' ELSE 'false' END),
        'specs', json_object('rating', (h.h11 % 50) / 10.0, 'tags', json_array('a', 'b' || (h.k % 5)))) END,
  CASE WHEN h.k % 25 = 0 THEN replace(hex(zeroblob(300)), '00', 'A long product description that wraps over many lines. ' || char(10)) ELSE 'Description of product ' || h.k END,
  CASE WHEN h.k % 30 = 0 THEN unhex(replace(hex(zeroblob(200)), '00', '89504e47')) END,
  h.k % 7 <> 0,
  date('2018-01-01', '+' || (h.h10 % 3000) || ' days'),
  CASE WHEN h.k % 40 = 0 THEN '2025-06-01T12:00:00+05:30' END
FROM _h h WHERE h.k <= 500 ORDER BY h.k;
CREATE VIRTUAL TABLE product_fts USING fts5 (name, description, content = 'products', content_rowid = 'id');
INSERT INTO product_fts (rowid, name, description) SELECT id, name, description FROM products;
INSERT INTO _readme VALUES ('product_fts', 'FTS5 full-text index over products. Try: SELECT name FROM product_fts WHERE product_fts MATCH ''laptop''. Its shadow tables (product_fts_data, _idx, _docsize, _config) show up in the tree.');

-- ---------------------------------------------------------------- orders, items, payments
CREATE TABLE orders (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  customer_id      INTEGER NOT NULL REFERENCES customers (id) ON DELETE RESTRICT,
  status           TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new','paid','shipped','delivered','cancelled','refunded')),
  placed_at        DATETIME NOT NULL,
  shipped_at       DATETIME,
  total            DECIMAL(14,2) NOT NULL DEFAULT 0,
  currency         CHAR(3) NOT NULL DEFAULT 'USD',
  shipping_address JSON,
  notes            TEXT
);
CREATE INDEX orders_customer_idx ON orders (customer_id);
CREATE INDEX orders_placed_idx ON orders (placed_at);
CREATE INDEX orders_open_idx ON orders (status, placed_at) WHERE status IN ('new', 'paid');
INSERT INTO orders (customer_id, status, placed_at, shipped_at, currency, shipping_address, notes)
SELECT 1 + h.h1 % 3000,
  json_extract('["new","paid","shipped","delivered","delivered","delivered","cancelled","refunded"]', '$[' || (h.h2 % 8) || ']'),
  datetime('2025-01-01', '+' || (h.h3 % 700) || ' days', '+' || (h.h4 % 86400) || ' seconds'),
  NULL,
  json_extract('["USD","USD","EUR","GBP","INR","JPY"]', '$[' || (h.h5 % 6) || ']'),
  CASE WHEN h.k % 10 = 0 THEN NULL ELSE json_object('city', json_extract('["Pune","Berlin","Osaka","Austin","Lyon"]', '$[' || (h.h6 % 5) || ']'), 'zip', substr('00000' || (h.h10 % 99999), -5), 'gift', json(CASE WHEN h.k % 9 = 0 THEN 'true' ELSE 'false' END)) END,
  CASE WHEN h.k % 6 = 0 THEN NULL WHEN h.k % 20 = 0 THEN '' WHEN h.k % 33 = 0 THEN 'Leave with the neighbour 🏠' END
FROM _h h WHERE h.k <= 8000 ORDER BY h.k;
UPDATE orders SET shipped_at = datetime(placed_at, '+2 days', '+3 hours') WHERE status IN ('shipped', 'delivered', 'refunded');
INSERT INTO _readme VALUES ('orders', 'About 8,000 orders; total is the sum of order_items. Timestamps are text in UTC (YYYY-MM-DD HH:MM:SS).');

CREATE TABLE order_items (
  order_id   INTEGER NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
  line_no    INTEGER NOT NULL,
  product_id INTEGER NOT NULL REFERENCES products (id),
  quantity   INTEGER NOT NULL CHECK (quantity > 0),
  unit_price DECIMAL(12,4) NOT NULL,
  discount   DECIMAL(5,4) NOT NULL DEFAULT 0,
  line_total DECIMAL(14,2) GENERATED ALWAYS AS (round(quantity * unit_price * (1 - discount), 2)) STORED,
  PRIMARY KEY (order_id, line_no)
) WITHOUT ROWID;
CREATE INDEX order_items_product_idx ON order_items (product_id);
INSERT INTO _readme VALUES ('order_items', 'WITHOUT ROWID table with a composite primary key (order_id, line_no). About 24,000 rows.');
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5)
INSERT INTO order_items (order_id, line_no, product_id, quantity, unit_price, discount)
SELECT o.id, n.i, p.id, 1 + hh.h2 % 5, p.price, CASE WHEN hh.h3 % 4 = 0 THEN 0.1 ELSE 0 END
FROM orders o JOIN _h ho ON ho.k = o.id JOIN n ON n.i <= 1 + ho.h20 % 5
JOIN _h hh ON hh.k = o.id * 10 + n.i JOIN products p ON p.id = 1 + hh.h1 % 500;
UPDATE orders SET total = (SELECT round(sum(line_total), 2) FROM order_items i WHERE i.order_id = orders.id);

CREATE TABLE payments (
  id           TEXT PRIMARY KEY,
  order_id     INTEGER NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
  method       TEXT NOT NULL CHECK (method IN ('card','paypal','bank_transfer','voucher','crypto')),
  amount       DECIMAL(14,2) NOT NULL,
  paid_at      DATETIME,
  provider_ref TEXT,
  raw_response JSON
);
CREATE INDEX payments_order_idx ON payments (order_id);
INSERT INTO payments
SELECT lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-a' || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6))),
  o.id, json_extract('["card","card","card","paypal","bank_transfer","voucher","crypto"]', '$[' || (h.h30 % 7) || ']'), o.total,
  CASE WHEN o.status = 'new' THEN NULL ELSE datetime(o.placed_at, '+5 minutes') END,
  CASE WHEN o.id % 8 = 0 THEN NULL ELSE 'ref_' || substr(hex(o.id * 7919), 1, 12) END,
  CASE WHEN o.id % 3 = 0 THEN json_object('ok', json(CASE WHEN o.status <> 'cancelled' THEN 'true' ELSE 'false' END), 'code', 200 + o.id % 3, 'trace', json_array(1, 2.5, 'x', NULL)) END
FROM orders o JOIN _h h ON h.k = o.id WHERE o.status <> 'cancelled';

-- ---------------------------------------------------------------- audit log, trigger, view
CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  table_name TEXT NOT NULL,
  row_id     INTEGER NOT NULL,
  old_value  TEXT,
  new_value  TEXT,
  changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO _readme VALUES ('audit_log', 'Filled by the trigger orders_audit_trg: change an order status and a row appears here.');
CREATE TRIGGER orders_audit_trg AFTER UPDATE OF status ON orders FOR EACH ROW WHEN NEW.status IS NOT OLD.status
BEGIN INSERT INTO audit_log (table_name, row_id, old_value, new_value) VALUES ('orders', NEW.id, OLD.status, NEW.status); END;

CREATE VIEW order_summary AS
SELECT o.id AS order_id, c.id AS customer_id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total,
       count(i.line_no) AS line_count, coalesce(sum(i.quantity), 0) AS units
FROM orders o JOIN customers c ON c.id = o.customer_id LEFT JOIN order_items i ON i.order_id = o.id
GROUP BY o.id;
INSERT INTO _readme VALUES ('order_summary', 'View: one row per order with the customer name and line counts.');
CREATE VIEW v_slow_count AS
WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 60000000) SELECT count(*) AS counted FROM c;
INSERT INTO _readme VALUES ('v_slow_count', 'View that counts to 60 million with a recursive query (several seconds): use it to test Cancel. SQLite has no sleep function.');

-- ---------------------------------------------------------------- type zoo, text zoo, time zones
CREATE TABLE type_zoo (
  id    INTEGER PRIMARY KEY,
  note  TEXT,
  i     INTEGER,
  r     REAL,
  n_dec NUMERIC,
  t     TEXT,
  b     BLOB,
  j     JSON,
  d     DATE,
  dt    DATETIME,
  anyv  ANY
);
INSERT INTO _readme VALUES ('type_zoo', 'SQLite stores a value, not a column type: the same column can hold an integer, text and a blob. Row 1 ordinary, 2 maximums, 3 minimums, 4 all NULL, 5 to 9 float oddities and mixed types in one column.');
INSERT INTO type_zoo VALUES
 (1, 'ordinary values', 1, 1.5, 12.34, 'text', x'00ff10', '{"a": [1, 2, {"b": null}]}', '2026-12-02', '2026-12-02 13:45:10.123', 1),
 (2, 'maximums', 9223372036854775807, 1.7976931348623157e308, 1e308, replace(hex(zeroblob(2000)), '00', 'long '), x'ffffffffffffffff', '[]', '9999-12-31', '9999-12-31 23:59:59.999', 9223372036854775807),
 (3, 'minimums', -9223372036854775808, 5e-324, -1e308, '', x'', 'null', '0001-01-01', '0001-01-01 00:00:00', -9223372036854775808),
 (4, 'all NULL', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL),
 (5, 'infinity from 9e999 (REAL)', 9007199254740993, 9e999, 9e999, 'inf', NULL, NULL, NULL, NULL, 9e999),
 (6, 'negative infinity', -9007199254740993, -9e999, -9e999, '-inf', NULL, NULL, NULL, NULL, -9e999),
 (7, 'float rounding', 9007199254740992, 0.1 + 0.2, 0.1 + 0.2, '0.1 + 0.2', NULL, NULL, NULL, NULL, 0.1 + 0.2),
 (8, 'text stored in integer column', 'not a number', 'not a real', 'abc', 123, 'text in blob column', 'not json', 'not a date', 'not a datetime', 'text'),
 (9, 'unix epoch in a date column', 0, 0, 0, '0', x'00', '0', 1764676800, 1764676800, x'cafe');
CREATE TABLE strict_zoo (id INTEGER PRIMARY KEY, label TEXT NOT NULL, n INTEGER, r REAL, b BLOB, any_value ANY) STRICT;
INSERT INTO strict_zoo VALUES (1, 'STRICT table: types are enforced', 1, 1.5, x'01', 'anything'), (2, 'NULLs', NULL, NULL, NULL, NULL), (3, 'ANY column holds a real', 3, 3.0, x'03', 3.25);

CREATE TABLE text_zoo (id INTEGER PRIMARY KEY AUTOINCREMENT, label TEXT NOT NULL, val TEXT);
INSERT INTO _readme VALUES ('text_zoo', 'Strings that break naive UIs: NULL vs empty, quotes, newlines, unicode, emoji, right-to-left, control characters, huge values.');
INSERT INTO text_zoo (label, val) VALUES
 ('NULL', NULL), ('empty string', ''), ('one space', ' '), ('the word NULL', 'NULL'), ('the word null in lower case', 'null'), ('zero', '0'), ('false', 'false'),
 ('leading and trailing spaces', '   padded   '), ('newline', 'line one' || char(10) || 'line two'), ('CRLF', 'a' || char(13, 10) || 'b'), ('tab', 'a' || char(9) || 'b'), ('single quote', 'it''s'),
 ('double quote', 'say "hi"'), ('backslash', 'C:\Users\demo\file.txt'), ('percent and underscore', '100%_sure'), ('SQL injection lookalike', '''; DROP TABLE x; --'),
 ('HTML', '<script>alert(1)</script> &amp; <b>bold</b>'), ('JSON in text', '{"a": 1, "b": [true, null]}'), ('CSV trap', 'a,"b",c' || char(10) || '1,2,3'),
 ('emoji', '😀🎉🚀👨‍👩‍👧‍👦🏳️‍🌈'), ('emoji with skin tone', '👋🏽'), ('flags', '🇮🇳🇯🇵🇩🇪'), ('Hindi', 'नमस्ते दुनिया'), ('Japanese', 'こんにちは世界'), ('Chinese', '你好，世界'),
 ('Arabic (right to left)', 'مرحبا بالعالم'), ('Hebrew (right to left)', 'שלום עולם'), ('mixed direction', 'Order #42 من أحمد to שרה'), ('combining accents', 'e' || char(769) || ' vs ' || char(233)),
 ('zero-width space', 'a' || char(8203) || 'b'), ('right-to-left override', 'abc' || char(8238) || 'def'), ('non-breaking space', 'a' || char(160) || 'b'), ('wide characters', 'ＡＢＣ１２３'),
 ('ESC and bell control characters', 'a' || char(27) || '[31mred' || char(7)), ('very long line, no spaces', replace(hex(zeroblob(5000)), '00', 'abcdefghij')),
 ('100 KB of lines', (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 15000) SELECT group_concat('line ' || i, char(10)) FROM n)),
 ('1 MB text', replace(hex(zeroblob(65536)), '00', '0123456789abcdef')),
 ('NUL character inside (text is cut by some clients)', 'before' || char(0) || 'after');

CREATE TABLE tz_samples (id INTEGER PRIMARY KEY, label TEXT NOT NULL, iso_with_offset TEXT, utc_text DATETIME, unix_seconds INTEGER, julian REAL, tz_name TEXT);
INSERT INTO _readme VALUES ('tz_samples', 'SQLite has no time zone type. The same instants as ISO text with an offset, as UTC text, as unix seconds and as a Julian day. The UI must not shift any of them.');
INSERT INTO tz_samples VALUES
 (1, 'UTC midnight', '2026-03-29T00:00:00+00:00', '2026-03-29 00:00:00', 1774742400, 2461128.5, 'UTC'),
 (2, 'India +05:30', '2026-03-29T05:30:00+05:30', '2026-03-29 00:00:00', 1774742400, 2461128.5, 'Asia/Kolkata'),
 (3, 'Nepal +05:45', '2026-03-29T05:45:00+05:45', '2026-03-29 00:00:00', 1774742400, 2461128.5, 'Asia/Kathmandu'),
 (4, 'New York -04:00 (DST)', '2026-03-28T20:00:00-04:00', '2026-03-29 00:00:00', 1774742400, 2461128.5, 'America/New_York'),
 (5, 'microseconds', '2026-12-02T10:11:12.123456+00:00', '2026-12-02 10:11:12.123456', 1764670272, 2461381.9244, 'UTC'),
 (6, 'unix epoch', '1970-01-01T00:00:00Z', '1970-01-01 00:00:00', 0, 2440587.5, 'UTC'),
 (7, 'year 9999', '9999-12-31T23:59:59Z', '9999-12-31 23:59:59', 253402300799, 5373484.4999, 'UTC'),
 (8, 'NULL', NULL, NULL, NULL, NULL, NULL);

-- ---------------------------------------------------------------- big_events: 1,000,000 rows
CREATE TABLE big_events (
  id          INTEGER PRIMARY KEY,
  occurred_at DATETIME NOT NULL,
  user_id     INTEGER NOT NULL,
  event_type  TEXT NOT NULL,
  amount      DECIMAL(12,2),
  payload     JSON,
  ip          TEXT,
  note        TEXT
);
INSERT INTO _readme VALUES ('big_events', '1,000,000 rows. Use it to test streaming, paging, scrolling, export and Cancel. No index except the primary key and event_type.');
WITH RECURSIVE n(g) AS (SELECT 1 UNION ALL SELECT g + 1 FROM n WHERE g < 1000000)
INSERT INTO big_events
SELECT g, datetime('2025-01-01', '+' || (g * 30) || ' seconds'), 1 + ((g * 2654435761 + 40503) % 4294967291 * 48271 % 2147483647) % 50000,
  json_extract('["page_view","click","login","logout","purchase","refund","error","signup"]', '$[' || (((g * 2654435761 + 81006) % 4294967291 * 48271 % 2147483647) % 8) || ']'),
  CASE WHEN g % 3 = 0 THEN NULL ELSE (((g * 2654435761 + 121509) % 4294967291 * 48271 % 2147483647) % 1000000) / 100.0 END,
  json_object('session', substr(hex(g * 7919), 1, 8), 'n', g % 100, 'ok', json(CASE WHEN g % 9 <> 0 THEN 'true' ELSE 'false' END)),
  '10.' || (g % 256) || '.' || (g * 7 % 256) || '.' || (g % 254 + 1),
  CASE WHEN g % 10 = 0 THEN 'event number ' || g || ' 🙂' WHEN g % 10 = 1 THEN '' END
FROM n;
CREATE INDEX big_events_type_idx ON big_events (event_type);

-- ---------------------------------------------------------------- a small read-only reference file next to this one (made read-only by seed.sh)
ATTACH DATABASE 'reference-readonly.db' AS ref;
CREATE TABLE ref.categories AS SELECT * FROM main.categories;
CREATE TABLE ref.products AS SELECT id, sku, name, category_id, price FROM main.products;
CREATE TABLE ref._readme (what TEXT);
INSERT INTO ref._readme VALUES ('Read-only file: seed.sh removed the write permission. Any write fails with "attempt to write a readonly database".');
DETACH DATABASE ref;

INSERT INTO _readme VALUES ('_readme', 'This table. SQLite has no table comments, schemas, procedures or functions, so notes live here.');
INSERT INTO _readme VALUES ('_demo_meta', 'version 1');
CREATE TABLE _demo_meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
INSERT INTO _demo_meta VALUES ('version', '1'), ('seeded_at', datetime('now'));
ANALYZE;
