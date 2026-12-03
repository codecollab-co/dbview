-- DBView demo database for MariaDB 11: database "demo" (in MySQL a schema is a database, so the shop tables live directly in it).
-- Run by scripts/demo/seed.sh as root; throwaway data, deterministic (CRC32 hashes, no RAND()).
SET NAMES utf8mb4;
SET sql_log_bin = 0;
SET SESSION sql_mode = 'STRICT_TRANS_TABLES,NO_ENGINE_SUBSTITUTION';
SET time_zone = '+00:00';
SET SESSION group_concat_max_len = 10000000;

CREATE USER IF NOT EXISTS 'demo'@'%' IDENTIFIED BY 'demo';
CREATE USER IF NOT EXISTS 'demo_ro'@'%' IDENTIFIED BY 'demo_ro';
DROP DATABASE IF EXISTS demo;
CREATE DATABASE demo CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
USE demo;

-- Deterministic pseudo-random helper (dropped at the end) and a table of numbers 1..1,000,000.
DELIMITER //
CREATE FUNCTION h(i BIGINT, salt INT) RETURNS INT UNSIGNED DETERMINISTIC NO SQL RETURN CRC32(CONCAT(i, ':', salt))//
DELIMITER ;
CREATE TABLE _digits (d INT PRIMARY KEY);
INSERT INTO _digits VALUES (0),(1),(2),(3),(4),(5),(6),(7),(8),(9);
CREATE TABLE _nums (n INT PRIMARY KEY);
INSERT INTO _nums SELECT 1 + a.d + 10*b.d + 100*c.d + 1000*d.d + 10000*e.d + 100000*f.d
FROM _digits a, _digits b, _digits c, _digits d, _digits e, _digits f;

-- ---------------------------------------------------------------- categories (self foreign key)
CREATE TABLE categories (
  id          INT AUTO_INCREMENT PRIMARY KEY,
  parent_id   INT NULL,
  name        VARCHAR(100) NOT NULL COMMENT 'Display name',
  slug        VARCHAR(100) NOT NULL,
  description TEXT,
  UNIQUE KEY categories_slug_uq (slug),
  CONSTRAINT categories_parent_fk FOREIGN KEY (parent_id) REFERENCES categories (id) ON DELETE SET NULL
) COMMENT = 'Product categories. parent_id points at another row of this table (a tree three levels deep).';
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Electronics', 'electronics', NULL), ('Home & Garden', 'home-garden', NULL), ('Books', 'books', NULL),
  ('Clothing', 'clothing', NULL), ('Toys', 'toys', NULL), ('Food', 'food', NULL);
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Phones', 'phones', 1), ('Laptops', 'laptops', 1), ('Audio', 'audio', 1), ('Kitchen', 'kitchen', 2), ('Garden tools', 'garden-tools', 2),
  ('Fiction', 'fiction', 3), ('Science', 'science', 3), ('Comics', 'comics', 3), ('Men', 'men', 4), ('Women', 'women', 4), ('Kids', 'kids', 4),
  ('Board games', 'board-games', 5), ('Puzzles', 'puzzles', 5), ('Snacks', 'snacks', 6), ('Tea & coffee', 'tea-coffee', 6);
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Headphones', 'headphones', 9), ('Speakers', 'speakers', 9), ('Gaming laptops', 'gaming-laptops', 8), ('Manga', 'manga', 14), ('Chef knives', 'chef-knives', 10);

-- ---------------------------------------------------------------- customers
CREATE TABLE customers (
  id             BIGINT AUTO_INCREMENT PRIMARY KEY,
  email          VARCHAR(190) NOT NULL,
  full_name      VARCHAR(200) NOT NULL,
  display_name   VARCHAR(200) NULL COMMENT 'Free text with unicode, emoji and right-to-left names. NULL when the customer set none.',
  country        CHAR(2) NOT NULL,
  status         ENUM('active','inactive','banned','pending') NOT NULL DEFAULT 'active',
  birth_date     DATE NULL,
  created_at     DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at     TIMESTAMP NULL ON UPDATE CURRENT_TIMESTAMP,
  last_seen      TIMESTAMP NULL COMMENT 'TIMESTAMP: stored in UTC, shown in the session time zone.',
  preferences    JSON NOT NULL,
  tags           SET('vip','newsletter','beta','wholesale','net30') NOT NULL DEFAULT '',
  bio            MEDIUMTEXT COMMENT 'Long text: some rows hold 50 KB.',
  notes          TEXT COMMENT 'Test for NULL vs empty: NULL, empty string, spaces only, and the text NULL all occur.',
  avatar         BLOB,
  lifetime_value DECIMAL(14,2) NOT NULL DEFAULT 0,
  loyalty_points BIGINT NOT NULL DEFAULT 0 COMMENT 'Some values are above 2^53 (9007199254740992); a UI that uses JavaScript numbers shows them wrong.',
  email_domain   VARCHAR(100) AS (SUBSTRING_INDEX(email, '@', -1)) STORED,
  UNIQUE KEY customers_email_uq (email),
  KEY customers_status_idx (status),
  KEY customers_country_created_idx (country, created_at),
  FULLTEXT KEY customers_name_ft (full_name)
) COMMENT = 'People who bought (or tried to buy) something. About 3,000 rows.';

DELIMITER //
CREATE TRIGGER customers_bi BEFORE INSERT ON customers FOR EACH ROW
BEGIN SET NEW.email = LOWER(TRIM(NEW.email)); END//
DELIMITER ;

INSERT INTO customers (email, full_name, display_name, country, status, birth_date, created_at, last_seen, preferences, tags, bio, notes, avatar, lifetime_value, loyalty_points)
SELECT
  CONCAT(LOWER(ELT(1 + h(g,16) % 20, 'Ada','José','Zoë','Søren','Priya','Łukasz','Anna','Mohammed','Yuki','Chen','Olga','Liam','Sofia','Noah','Aisha','Hugo','Mei','Ravi','Elena','Tom')),
         '.', LOWER(ELT(1 + h(g,17) % 20, 'Lovelace','García','Müller','Nguyen','Sharma','Kowalski','Ivanov','Hassan','Tanaka','Silva','Smith','Dubois','Rossi','Cohen','Khan','Åberg','Wang','Patel','Novak','Brown')),
         g, '@example.', ELT(1 + h(g,1) % 4, 'com','org','net','io')),
  CONCAT(ELT(1 + h(g,16) % 20, 'Ada','José','Zoë','Søren','Priya','Łukasz','Anna','Mohammed','Yuki','Chen','Olga','Liam','Sofia','Noah','Aisha','Hugo','Mei','Ravi','Elena','Tom'), ' ',
         ELT(1 + h(g,17) % 20, 'Lovelace','García','Müller','Nguyen','Sharma','Kowalski','Ivanov','Hassan','Tanaka','Silva','Smith','Dubois','Rossi','Cohen','Khan','Åberg','Wang','Patel','Novak','Brown')),
  CASE g % 9 WHEN 0 THEN NULL
    WHEN 1 THEN CONCAT(ELT(1 + h(g,16) % 20, 'Ada','José','Zoë','Søren','Priya','Łukasz','Anna','Mohammed','Yuki','Chen','Olga','Liam','Sofia','Noah','Aisha','Hugo','Mei','Ravi','Elena','Tom'), ' ', ELT(1 + h(g,2) % 7, '🙂','🚀','🎧','🐙','👩🏽‍💻','🇮🇳','❤️'))
    WHEN 2 THEN ELT(1 + h(g,3) % 4, 'محمد علي','שלום עולם','فاطمة الزهراء','יוסי כהן')
    WHEN 3 THEN ELT(1 + h(g,3) % 5, '李雷','田中 太郎','김민준','Ñandú Ç','Ωmega Ж')
    ELSE ELT(1 + h(g,16) % 20, 'Ada','José','Zoë','Søren','Priya','Łukasz','Anna','Mohammed','Yuki','Chen','Olga','Liam','Sofia','Noah','Aisha','Hugo','Mei','Ravi','Elena','Tom') END,
  ELT(1 + h(g,4) % 10, 'US','GB','DE','IN','JP','BR','FR','AE','IL','SE'),
  ELT(1 + h(g,5) % 7, 'active','active','active','active','inactive','pending','banned'),
  CASE WHEN g % 17 = 0 THEN NULL ELSE DATE_ADD('1950-01-01', INTERVAL h(g,6) % 20000 DAY) END,
  TIMESTAMPADD(SECOND, h(g,8) % 86400, DATE_ADD('2022-01-01', INTERVAL h(g,7) % 1400 DAY)),
  CASE WHEN g % 6 = 0 THEN NULL ELSE DATE_ADD('2026-01-01 00:00:00', INTERVAL h(g,9) % 330 DAY) END,
  JSON_OBJECT('newsletter', g % 3 = 0, 'theme', ELT(1 + g % 3, 'light','dark','auto'), 'lang', ELT(1 + h(g,10) % 5, 'en','de','hi','ja','pt'),
              'notifications', JSON_OBJECT('email', g % 2 = 0, 'sms', g % 5 = 0)),
  ELT(1 + g % 4, '', 'vip', 'newsletter,beta', 'wholesale,net30'),
  CASE WHEN g % 50 = 0 THEN REPEAT(CONCAT('Lorem ipsum dolor sit amet, consectetur adipiscing elit. 日本語のテキスト 🙂 ', g, '\n'), 600)
       WHEN g % 10 = 0 THEN CONCAT('Short bio of customer ', g) END,
  CASE WHEN g % 5 = 0 THEN NULL WHEN g % 7 = 0 THEN '' WHEN g % 11 = 0 THEN '   ' WHEN g % 13 = 0 THEN 'NULL'
       ELSE CONCAT('Prefers delivery after ', 9 + g % 9, ':00') END,
  CASE WHEN g % 10 = 0 THEN UNHEX(MD5(g)) WHEN g % 400 = 1 THEN UNHEX(REPEAT(MD5(g), 2048)) END,
  ROUND((h(g,14) % 5000000) / 100.0, 2),
  CASE WHEN g % 100 = 0 THEN 9007199254740993 + g ELSE h(g,15) % 100000 END
FROM (SELECT n AS g FROM _nums WHERE n <= 3000) s;

INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  ('o.brien+tag@example.com', 'Seán O''Brien', 'Seán "the Boss" O''Brien', 'IE', 'active', '{"quote": "it''s \\"fine\\""}', 'two\nlines\tand a tab', 9223372036854775807, 999999999999.99, NULL, NULL),
  ('bobby@example.com', 'Robert''); DROP TABLE customers;--', '🙂🙂🙂', 'US', 'active', '[]', NULL, -9223372036854775807, 0.01, NULL, NULL),
  ('rtl@example.com', 'محمد علي', 'שלום עולם مرحبا', 'AE', 'active', '{"dir": "rtl"}', CONCAT('abc ', CONVERT(UNHEX('E2808F') USING utf8mb4), 'עברית', CONVERT(UNHEX('E2808E') USING utf8mb4), ' def'), 0, 0, NULL, NULL),
  ('zero.width@example.com', CONCAT('Zero', CONVERT(UNHEX('E2808B') USING utf8mb4), 'Width', CONVERT(UNHEX('C2A0') USING utf8mb4), 'Name'), CONCAT('e', CONVERT(UNHEX('CC81') USING utf8mb4), ' (combining accent)'), 'FR', 'pending', '{}', NULL, 0, 0, NULL, NULL),
  ('long.name@example.com', REPEAT('Averyveryverylongname ', 9), NULL, 'DE', 'inactive', '{}', REPEAT('x', 10000), 1, 1, NULL, NULL),
  ('image@example.com', 'Pixel Person', 'has a real 1x1 PNG avatar', 'US', 'active', '{}', NULL, 7, 12.50, 'Avatar is a real PNG.',
     FROM_BASE64('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='));

-- ---------------------------------------------------------------- products
CREATE TABLE products (
  id              INT AUTO_INCREMENT PRIMARY KEY,
  sku             VARCHAR(20) NOT NULL,
  name            VARCHAR(200) NOT NULL,
  category_id     INT NOT NULL,
  price           DECIMAL(12,4) NOT NULL,
  cost            DECIMAL(12,4) NULL,
  weight_kg       DOUBLE NULL,
  dims_cm         JSON NULL COMMENT 'Array: [width, height, depth].',
  attributes      JSON NULL,
  description     TEXT,
  image           BLOB,
  in_stock        BOOLEAN NOT NULL DEFAULT TRUE,
  release_date    DATE,
  discontinued_at DATETIME NULL,
  UNIQUE KEY products_sku_uq (sku),
  KEY products_category_idx (category_id),
  CONSTRAINT products_category_fk FOREIGN KEY (category_id) REFERENCES categories (id),
  CONSTRAINT products_price_ck CHECK (price >= 0)
) COMMENT = 'About 500 products. price has four decimals on purpose.';
INSERT INTO products (sku, name, category_id, price, cost, weight_kg, dims_cm, attributes, description, image, in_stock, release_date, discontinued_at)
SELECT CONCAT('SKU-', LPAD(g, 5, '0')),
  CONCAT(ELT(1 + h(g,1) % 8, 'Pro','Mini','Ultra','Classic','Eco','Smart','Turbo','Nano'), ' ',
         ELT(1 + h(g,2) % 12, 'Phone','Laptop','Headset','Kettle','Novel','Shirt','Puzzle','Tea','Spade','Speaker','Jacket','Camera'), ' ', g),
  1 + h(g,3) % 25,
  ROUND((h(g,4) % 200000) / 100.0 + 0.99, 4),
  CASE WHEN g % 9 = 0 THEN NULL ELSE ROUND((h(g,4) % 150000) / 100.0, 4) END,
  CASE WHEN g % 12 = 0 THEN NULL ELSE (h(g,5) % 20000) / 1000.0 END,
  CASE WHEN g % 4 = 0 THEN NULL ELSE JSON_ARRAY(h(g,6) % 90 + 1, h(g,7) % 90 + 1, h(g,8) % 90 + 1) END,
  CASE WHEN g % 20 = 0 THEN NULL ELSE JSON_OBJECT('color', ELT(1 + h(g,9) % 5, 'red','blue','black','white','green'),
         'warranty_months', 12 * (1 + h(g,10) % 3), 'eco', g % 3 = 0,
         'specs', JSON_OBJECT('rating', (h(g,11) % 50) / 10.0, 'tags', JSON_ARRAY('a', CONCAT('b', g % 5)))) END,
  CASE WHEN g % 25 = 0 THEN REPEAT('A long product description that wraps over many lines. \n', 300) ELSE CONCAT('Description of product ', g) END,
  CASE WHEN g % 30 = 0 THEN UNHEX(REPEAT('89504e47', 200)) END,
  g % 7 <> 0,
  DATE_ADD('2018-01-01', INTERVAL h(g,12) % 3000 DAY),
  CASE WHEN g % 40 = 0 THEN '2025-06-01 12:00:00' END
FROM (SELECT n AS g FROM _nums WHERE n <= 500) s;

-- ---------------------------------------------------------------- orders, items, payments
CREATE TABLE orders (
  id               BIGINT AUTO_INCREMENT PRIMARY KEY,
  customer_id      BIGINT NOT NULL,
  status           ENUM('new','paid','shipped','delivered','cancelled','refunded') NOT NULL DEFAULT 'new',
  placed_at        DATETIME NOT NULL,
  shipped_at       DATETIME NULL,
  total            DECIMAL(14,2) NOT NULL DEFAULT 0,
  currency         CHAR(3) NOT NULL DEFAULT 'USD',
  shipping_address JSON NULL,
  notes            TEXT,
  KEY orders_customer_idx (customer_id),
  KEY orders_placed_idx (placed_at),
  KEY orders_status_placed_idx (status, placed_at),
  CONSTRAINT orders_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id) ON DELETE RESTRICT
) COMMENT = 'About 8,000 orders; total is the sum of order_items.';
INSERT INTO orders (customer_id, status, placed_at, currency, shipping_address, notes)
SELECT 1 + h(g,1) % 3000,
  ELT(1 + h(g,2) % 8, 'new','paid','shipped','delivered','delivered','delivered','cancelled','refunded'),
  TIMESTAMPADD(SECOND, h(g,4) % 86400, DATE_ADD('2025-01-01', INTERVAL h(g,3) % 700 DAY)),
  ELT(1 + h(g,5) % 6, 'USD','USD','EUR','GBP','INR','JPY'),
  CASE WHEN g % 10 = 0 THEN NULL ELSE JSON_OBJECT('city', ELT(1 + h(g,6) % 5, 'Pune','Berlin','Osaka','Austin','Lyon'), 'zip', LPAD(h(g,7) % 99999, 5, '0'), 'gift', g % 9 = 0) END,
  CASE WHEN g % 6 = 0 THEN NULL WHEN g % 20 = 0 THEN '' WHEN g % 33 = 0 THEN 'Leave with the neighbour 🏠' END
FROM (SELECT n AS g FROM _nums WHERE n <= 8000) s;
UPDATE orders SET shipped_at = placed_at + INTERVAL '2 3' DAY_HOUR WHERE status IN ('shipped', 'delivered', 'refunded');

CREATE TABLE order_items (
  order_id   BIGINT NOT NULL,
  line_no    SMALLINT NOT NULL,
  product_id INT NOT NULL,
  quantity   INT NOT NULL,
  unit_price DECIMAL(12,4) NOT NULL,
  discount   DECIMAL(5,4) NOT NULL DEFAULT 0,
  line_total DECIMAL(14,2) AS (ROUND(quantity * unit_price * (1 - discount), 2)) STORED,
  PRIMARY KEY (order_id, line_no),
  KEY order_items_product_idx (product_id),
  CONSTRAINT order_items_order_fk FOREIGN KEY (order_id) REFERENCES orders (id) ON DELETE CASCADE,
  CONSTRAINT order_items_product_fk FOREIGN KEY (product_id) REFERENCES products (id),
  CONSTRAINT order_items_qty_ck CHECK (quantity > 0)
) COMMENT = 'Composite primary key (order_id, line_no). About 20,000 rows.';
INSERT INTO order_items (order_id, line_no, product_id, quantity, unit_price, discount)
SELECT o.id, n.n, p.id, 1 + h(o.id * 10 + n.n, 2) % 5, p.price, CASE WHEN h(o.id * 10 + n.n, 3) % 4 = 0 THEN 0.1 ELSE 0 END
FROM orders o
JOIN _nums n ON n.n <= 1 + h(o.id, 20) % 5
JOIN products p ON p.id = 1 + h(o.id * 10 + n.n, 1) % 500;
UPDATE orders o JOIN (SELECT order_id, SUM(line_total) t FROM order_items GROUP BY order_id) s ON s.order_id = o.id SET o.total = s.t;

CREATE TABLE payments (
  id           CHAR(36) PRIMARY KEY,
  order_id     BIGINT NOT NULL,
  method       ENUM('card','paypal','bank_transfer','voucher','crypto') NOT NULL,
  amount       DECIMAL(14,2) NOT NULL,
  paid_at      DATETIME NULL,
  provider_ref VARCHAR(40) NULL,
  raw_response JSON NULL,
  KEY payments_order_idx (order_id),
  CONSTRAINT payments_order_fk FOREIGN KEY (order_id) REFERENCES orders (id) ON DELETE CASCADE
);
INSERT INTO payments (id, order_id, method, amount, paid_at, provider_ref, raw_response)
SELECT CONCAT_WS('-', SUBSTR(MD5(CONCAT('pay', o.id)), 1, 8), SUBSTR(MD5(CONCAT('pay', o.id)), 9, 4), SUBSTR(MD5(CONCAT('pay', o.id)), 13, 4), SUBSTR(MD5(CONCAT('pay', o.id)), 17, 4), SUBSTR(MD5(CONCAT('pay', o.id)), 21, 12)),
  o.id, ELT(1 + h(o.id,30) % 7, 'card','card','card','paypal','bank_transfer','voucher','crypto'), o.total,
  CASE WHEN o.status = 'new' THEN NULL ELSE o.placed_at + INTERVAL 5 MINUTE END,
  CASE WHEN o.id % 8 = 0 THEN NULL ELSE CONCAT('ref_', SUBSTR(MD5(o.id), 1, 12)) END,
  CASE WHEN o.id % 3 = 0 THEN JSON_OBJECT('ok', o.status <> 'cancelled', 'code', 200 + (o.id % 3), 'trace', JSON_ARRAY(1, 2.50, 'x', NULL)) END
FROM orders o WHERE o.status <> 'cancelled';

-- ---------------------------------------------------------------- audit log, trigger, view, routines, event
CREATE TABLE audit_log (
  id         BIGINT AUTO_INCREMENT PRIMARY KEY,
  table_name VARCHAR(64) NOT NULL,
  row_id     BIGINT NOT NULL,
  old_value  VARCHAR(100),
  new_value  VARCHAR(100),
  changed_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
) COMMENT = 'Filled by the trigger orders_audit_trg: change an order status and a row appears here.';
DELIMITER //
CREATE TRIGGER orders_audit_trg AFTER UPDATE ON orders FOR EACH ROW
BEGIN
  IF NOT (NEW.status <=> OLD.status) THEN
    INSERT INTO audit_log (table_name, row_id, old_value, new_value) VALUES ('orders', NEW.id, OLD.status, NEW.status);
  END IF;
END//

CREATE FUNCTION customer_total(p_customer BIGINT) RETURNS DECIMAL(14,2) READS SQL DATA
BEGIN
  RETURN (SELECT COALESCE(SUM(total), 0) FROM orders WHERE customer_id = p_customer AND status NOT IN ('cancelled', 'refunded'));
END//

CREATE PROCEDURE top_customers(IN p_limit INT)
BEGIN
  SELECT c.id AS customer_id, c.full_name, customer_total(c.id) AS total FROM customers c ORDER BY total DESC, c.id LIMIT p_limit;
END//

CREATE PROCEDURE cancel_stale_orders(IN p_days INT, OUT p_cancelled INT)
BEGIN
  UPDATE orders SET status = 'cancelled' WHERE status = 'new' AND placed_at < NOW() - INTERVAL p_days DAY;
  SET p_cancelled = ROW_COUNT();
END//

CREATE FUNCTION slow_value(p_seconds INT) RETURNS INT NO SQL
BEGIN DO SLEEP(p_seconds); RETURN p_seconds; END//
DELIMITER ;

CREATE VIEW order_summary AS
SELECT o.id AS order_id, c.id AS customer_id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total,
       COUNT(i.line_no) AS line_count, COALESCE(SUM(i.quantity), 0) AS units
FROM orders o JOIN customers c ON c.id = o.customer_id LEFT JOIN order_items i ON i.order_id = o.id
GROUP BY o.id, c.id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total;

CREATE EVENT purge_old_audit ON SCHEDULE EVERY 1 DAY DISABLE COMMENT 'Disabled on purpose: only here so the tree shows an event.'
DO DELETE FROM audit_log WHERE changed_at < NOW() - INTERVAL 365 DAY;

-- ---------------------------------------------------------------- type zoo, text zoo, time zones
CREATE TABLE type_zoo (
  id         INT PRIMARY KEY,
  note       VARCHAR(100),
  i8 TINYINT, i8u TINYINT UNSIGNED, i16 SMALLINT, i24 MEDIUMINT, i32 INT, i64 BIGINT, i64u BIGINT UNSIGNED,
  n_exact DECIMAL(38,10), n_max DECIMAL(65,30),
  f32 FLOAT, f64 DOUBLE,
  b BOOLEAN, bits BIT(8),
  chr CHAR(5), vchr VARCHAR(10), tiny TINYTEXT, txt TEXT, medium MEDIUMTEXT,
  bin BINARY(4), vbin VARBINARY(10), blb BLOB,
  d DATE, t TIME(6), dt DATETIME(6), ts TIMESTAMP(6) NULL, yr YEAR,
  en ENUM('small','medium','large'), st SET('a','b','c'),
  js JSON, pt POINT
) COMMENT = 'One row per interesting value for every common MariaDB type. Row 1 ordinary, 2 maximums, 3 minimums, 4 all NULL.';
INSERT INTO type_zoo VALUES
 (1, 'ordinary values', 1, 1, 1, 1, 1, 1, 1, 1.5, 1.5, 1.5, 1.5, TRUE, b'10100101', 'ab', 'abc', 'tiny', 'text', 'medium', 'abcd', 'abc', 0x00ff10,
  '2026-12-02', '13:45:10.123456', '2026-12-02 13:45:10.123456', '2026-12-02 13:45:10.123456', 2026, 'medium', 'a,c', '{"a": [1, 2, {"b": null}]}', ST_GeomFromText('POINT(1.5 2.5)')),
 (2, 'maximums', 127, 255, 32767, 8388607, 2147483647, 9223372036854775807, 18446744073709551615, 9999999999999999999999999999.9999999999, 99999999999999999999999999999999999.999999999999999999999999999999,
  3.40282e38, 1.7976931348623157e308, FALSE, b'11111111', 'zzzzz', 'zzzzzzzzzz', REPEAT('t', 255), REPEAT('long ', 2000), REPEAT('m', 100000), 'zzzz', 'zzzzzzzzzz', 0xffffffffffffffff,
  '9999-12-31', '838:59:59.000000', '9999-12-31 23:59:59.999999', '2038-01-19 03:14:07.999999', 2155, 'large', 'a,b,c', '[]', ST_GeomFromText('POINT(180 90)')),
 (3, 'minimums', -128, 0, -32768, -8388608, -2147483648, -9223372036854775808, 0, -9999999999999999999999999999.9999999999, -0.000000000000000000000000000001,
  1.17549e-38, 2.2250738585072014e-308, NULL, b'00000000', '', '', '', '', '', '', '', '',
  '1000-01-01', '-838:59:59.000000', '1000-01-01 00:00:00.000000', '1970-01-01 00:00:01.000000', 1901, 'small', '', 'null', ST_GeomFromText('POINT(-180 -90)'));
INSERT INTO type_zoo (id, note) VALUES (4, 'all NULL');
INSERT INTO type_zoo (id, note, f32, f64) VALUES (7, 'float rounding', 0.1, 0.1 + 0.2);

CREATE TABLE text_zoo (
  id    INT AUTO_INCREMENT PRIMARY KEY,
  label VARCHAR(100) NOT NULL,
  val   LONGTEXT
) COMMENT = 'Strings that break naive UIs: NULL vs empty, quotes, newlines, unicode, emoji, right-to-left, control characters, huge values.';
INSERT INTO text_zoo (label, val) VALUES
 ('NULL', NULL), ('empty string', ''), ('one space', ' '), ('the word NULL', 'NULL'), ('the word null in lower case', 'null'), ('zero', '0'), ('false', 'false'),
 ('leading and trailing spaces', '   padded   '), ('newline', 'line one\nline two'), ('CRLF', 'a\r\nb'), ('tab', 'a\tb'), ('single quote', 'it''s'),
 ('double quote', 'say "hi"'), ('backslash', 'C:\\Users\\demo\\file.txt'), ('percent and underscore', '100%_sure'), ('SQL injection lookalike', '''; DROP TABLE x; --'),
 ('HTML', '<script>alert(1)</script> &amp; <b>bold</b>'), ('JSON in text', '{"a": 1, "b": [true, null]}'), ('CSV trap', 'a,"b",c\n1,2,3'),
 ('emoji', '😀🎉🚀👨‍👩‍👧‍👦🏳️‍🌈'), ('emoji with skin tone', '👋🏽'), ('flags', '🇮🇳🇯🇵🇩🇪'), ('Hindi', 'नमस्ते दुनिया'), ('Japanese', 'こんにちは世界'), ('Chinese', '你好，世界'),
 ('Arabic (right to left)', 'مرحبا بالعالم'), ('Hebrew (right to left)', 'שלום עולם'), ('mixed direction', 'Order #42 من أحمد to שרה'),
 ('combining accents', CONCAT('e', CONVERT(UNHEX('CC81') USING utf8mb4), ' vs ', CONVERT(UNHEX('C3A9') USING utf8mb4))),
 ('zero-width space', CONCAT('a', CONVERT(UNHEX('E2808B') USING utf8mb4), 'b')), ('right-to-left override', CONCAT('abc', CONVERT(UNHEX('E280AE') USING utf8mb4), 'def')),
 ('non-breaking space', CONCAT('a', CONVERT(UNHEX('C2A0') USING utf8mb4), 'b')), ('wide characters', 'ＡＢＣ１２３'),
 ('ESC and bell control characters', CONCAT('a', CHAR(27), '[31mred', CHAR(7))), ('very long line, no spaces', REPEAT('abcdefghij', 5000)),
 ('100 KB of lines', (SELECT GROUP_CONCAT(CONCAT('line ', n) ORDER BY n SEPARATOR '\n') FROM _nums WHERE n <= 15000)),
 ('1 MB text', REPEAT('0123456789abcdef', 65536));

CREATE TABLE tz_samples (
  id      INT PRIMARY KEY,
  label   VARCHAR(100) NOT NULL,
  ts      TIMESTAMP NULL COMMENT 'TIMESTAMP is converted to the session time zone: SET time_zone = ''+05:30'' and watch it move.',
  dt      DATETIME NULL COMMENT 'DATETIME never moves.',
  tz_name VARCHAR(40)
) COMMENT = 'The same instants as the PostgreSQL tz_samples (UTC values; MySQL has no zone offset in a literal column).';
INSERT INTO tz_samples VALUES
 (1, 'UTC midnight', '2026-03-29 00:00:00', '2026-03-29 00:00:00', 'UTC'),
 (2, 'India +05:30 (value is 5:30 earlier in UTC)', '2026-03-29 00:00:00', '2026-03-29 05:30:00', 'Asia/Kolkata'),
 (3, 'microseconds are cut: no fractional part here', '2026-12-02 10:11:12', '2026-12-02 10:11:12', 'UTC'),
 (4, 'unix epoch + 1 s (the first TIMESTAMP)', '1970-01-01 00:00:01', '1970-01-01 00:00:01', 'UTC'),
 (5, 'last TIMESTAMP second (year 2038)', '2038-01-19 03:14:07', '2038-01-19 03:14:07', 'UTC'),
 (6, 'DATETIME far future', NULL, '9999-12-31 23:59:59', 'UTC'),
 (7, 'DATETIME far past', NULL, '1000-01-01 00:00:00', 'UTC'),
 (8, 'NULL', NULL, NULL, NULL);

-- ---------------------------------------------------------------- big_events: 1,000,000 rows
CREATE TABLE big_events (
  id          BIGINT AUTO_INCREMENT PRIMARY KEY,
  occurred_at DATETIME NOT NULL,
  user_id     INT NOT NULL,
  event_type  VARCHAR(20) NOT NULL,
  amount      DECIMAL(12,2) NULL,
  payload     JSON NULL,
  ip          VARCHAR(15),
  note        TEXT,
  KEY big_events_type_idx (event_type)
) COMMENT = '1,000,000 rows. Use it to test streaming, paging, scrolling, export and Cancel. No index except the primary key and event_type.';
INSERT INTO big_events (id, occurred_at, user_id, event_type, amount, payload, ip, note)
SELECT n, TIMESTAMPADD(SECOND, n * 30, '2025-01-01 00:00:00'), 1 + CRC32(CONCAT(n, ':1')) % 50000,
  ELT(1 + CRC32(CONCAT(n, ':2')) % 8, 'page_view','click','login','logout','purchase','refund','error','signup'),
  CASE WHEN n % 3 = 0 THEN NULL ELSE (CRC32(CONCAT(n, ':3')) % 1000000) / 100.0 END,
  JSON_OBJECT('session', SUBSTR(MD5(n), 1, 8), 'n', n % 100, 'ok', n % 9 <> 0),
  CONCAT('10.', CRC32(CONCAT(n, ':4')) % 256, '.', CRC32(CONCAT(n, ':5')) % 256, '.', CRC32(CONCAT(n, ':6')) % 254 + 1),
  CASE WHEN n % 10 = 0 THEN CONCAT('event number ', n, ' 🙂') WHEN n % 10 = 1 THEN '' END
FROM _nums;


-- ---------------------------------------------------------------- MariaDB-only features
CREATE SEQUENCE invoice_seq START WITH 100000 INCREMENT BY 1;
CREATE TABLE maria_types (
  id    INT AUTO_INCREMENT PRIMARY KEY,
  uid   UUID NOT NULL,
  ip4   INET4,
  ip6   INET6,
  note  VARCHAR(100)
) COMMENT = 'MariaDB native UUID, INET4 and INET6 column types.';
INSERT INTO maria_types (uid, ip4, ip6, note) VALUES
  ('a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11', '192.168.1.10', '::1', 'ordinary'),
  ('00000000-0000-0000-0000-000000000000', '255.255.255.255', 'ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff', 'extremes'),
  ('ffffffff-ffff-ffff-ffff-ffffffffffff', NULL, NULL, 'NULL addresses');
CREATE TABLE price_history (
  product_id INT NOT NULL PRIMARY KEY,
  price      DECIMAL(12,4) NOT NULL
) WITH SYSTEM VERSIONING COMMENT = 'System-versioned: UPDATE a row, then SELECT * FROM price_history FOR SYSTEM_TIME ALL.';
INSERT INTO price_history SELECT id, price FROM products WHERE id <= 20;
UPDATE price_history SET price = price * 1.1 WHERE product_id <= 5;

-- ---------------------------------------------------------------- cleanup helpers, accounts
DROP FUNCTION h;
DROP TABLE _nums;
DROP TABLE _digits;
CREATE TABLE _demo_meta (k VARCHAR(40) PRIMARY KEY, v VARCHAR(100) NOT NULL);
INSERT INTO _demo_meta VALUES ('version', '1'), ('seeded_at', NOW());
GRANT ALL PRIVILEGES ON demo.* TO 'demo'@'%';
GRANT SELECT, SHOW VIEW ON demo.* TO 'demo_ro'@'%';
ANALYZE TABLE customers, products, orders, order_items, payments, big_events;
