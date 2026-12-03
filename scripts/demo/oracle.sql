-- DBView demo database for Oracle Free: user (schema) DEMO in FREEPDB1. Run by scripts/demo/seed.sh with sqlplus as SYSTEM; throwaway.
-- Oracle stores '' as NULL, so "empty string" cases cannot exist here: that is a documented difference, not a bug.
SET DEFINE OFF
SET SQLBLANKLINES ON
SET FEEDBACK OFF
SET ECHO OFF
SET SERVEROUTPUT ON
WHENEVER SQLERROR EXIT FAILURE ROLLBACK

BEGIN
  FOR u IN (SELECT username FROM dba_users WHERE username IN ('DEMO', 'DEMO_RO')) LOOP
    FOR s IN (SELECT sid, serial# FROM v$session WHERE username = u.username) LOOP
      EXECUTE IMMEDIATE 'ALTER SYSTEM KILL SESSION ''' || s.sid || ',' || s.serial# || ''' IMMEDIATE';
    END LOOP;
    EXECUTE IMMEDIATE 'DROP USER ' || u.username || ' CASCADE';
  END LOOP;
END;
/
CREATE USER demo IDENTIFIED BY "demo" QUOTA UNLIMITED ON users;
GRANT CREATE SESSION, CREATE TABLE, CREATE VIEW, CREATE SEQUENCE, CREATE PROCEDURE, CREATE TRIGGER, CREATE TYPE, CREATE SYNONYM TO demo;
CREATE USER demo_ro IDENTIFIED BY "demo_ro";
GRANT CREATE SESSION TO demo_ro;

CONNECT demo/demo@//localhost/FREEPDB1
ALTER SESSION SET NLS_DATE_FORMAT = 'YYYY-MM-DD HH24:MI:SS';
ALTER SESSION SET TIME_ZONE = '+00:00';

CREATE TABLE nums_tmp AS SELECT LEVEL AS n FROM dual CONNECT BY LEVEL <= 1000000;
ALTER TABLE nums_tmp ADD PRIMARY KEY (n);

CREATE OR REPLACE FUNCTION rep_clob(p_s VARCHAR2, p_n NUMBER) RETURN CLOB IS
  v CLOB;
BEGIN
  DBMS_LOB.CREATETEMPORARY(v, TRUE);
  FOR i IN 1 .. p_n LOOP DBMS_LOB.WRITEAPPEND(v, LENGTH(p_s), p_s); END LOOP;
  RETURN v;
END;
/
CREATE OR REPLACE FUNCTION rep_blob(p_hex VARCHAR2, p_n NUMBER) RETURN BLOB IS
  v BLOB;
BEGIN
  DBMS_LOB.CREATETEMPORARY(v, TRUE);
  FOR i IN 1 .. p_n LOOP DBMS_LOB.APPEND(v, TO_BLOB(HEXTORAW(p_hex))); END LOOP;
  RETURN v;
END;
/
-- ---------------------------------------------------------------- categories
CREATE TABLE categories (
  id          NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  parent_id   NUMBER REFERENCES categories (id) ON DELETE SET NULL,
  name        VARCHAR2(100) NOT NULL,
  slug        VARCHAR2(100) NOT NULL CONSTRAINT categories_slug_uq UNIQUE,
  description CLOB
);
COMMENT ON TABLE categories IS 'Product categories. parent_id points at another row of this table (a tree three levels deep).';
INSERT INTO categories (name, slug, parent_id)
SELECT name, slug, parent_id FROM (
  SELECT 1 o, 'Electronics' name, 'electronics' slug, CAST(NULL AS NUMBER) parent_id FROM dual UNION ALL SELECT 2, 'Home & Garden', 'home-garden', NULL FROM dual UNION ALL
  SELECT 3, 'Books', 'books', NULL FROM dual UNION ALL SELECT 4, 'Clothing', 'clothing', NULL FROM dual UNION ALL SELECT 5, 'Toys', 'toys', NULL FROM dual UNION ALL SELECT 6, 'Food', 'food', NULL FROM dual UNION ALL
  SELECT 7, 'Phones', 'phones', 1 FROM dual UNION ALL SELECT 8, 'Laptops', 'laptops', 1 FROM dual UNION ALL SELECT 9, 'Audio', 'audio', 1 FROM dual UNION ALL SELECT 10, 'Kitchen', 'kitchen', 2 FROM dual UNION ALL
  SELECT 11, 'Garden tools', 'garden-tools', 2 FROM dual UNION ALL SELECT 12, 'Fiction', 'fiction', 3 FROM dual UNION ALL SELECT 13, 'Science', 'science', 3 FROM dual UNION ALL SELECT 14, 'Comics', 'comics', 3 FROM dual UNION ALL
  SELECT 15, 'Men', 'men', 4 FROM dual UNION ALL SELECT 16, 'Women', 'women', 4 FROM dual UNION ALL SELECT 17, 'Kids', 'kids', 4 FROM dual UNION ALL SELECT 18, 'Board games', 'board-games', 5 FROM dual UNION ALL
  SELECT 19, 'Puzzles', 'puzzles', 5 FROM dual UNION ALL SELECT 20, 'Snacks', 'snacks', 6 FROM dual UNION ALL SELECT 21, 'Tea & coffee', 'tea-coffee', 6 FROM dual UNION ALL
  SELECT 22, 'Headphones', 'headphones', 9 FROM dual UNION ALL SELECT 23, 'Speakers', 'speakers', 9 FROM dual UNION ALL SELECT 24, 'Gaming laptops', 'gaming-laptops', 8 FROM dual UNION ALL
  SELECT 25, 'Manga', 'manga', 14 FROM dual UNION ALL SELECT 26, 'Chef knives', 'chef-knives', 10 FROM dual) ORDER BY o;

-- ---------------------------------------------------------------- customers
CREATE TABLE customers (
  id             NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id      RAW(16) DEFAULT SYS_GUID() NOT NULL,
  email          VARCHAR2(190) NOT NULL,
  full_name      NVARCHAR2(200) NOT NULL,
  display_name   NVARCHAR2(200),
  country        CHAR(2) NOT NULL,
  status         VARCHAR2(10) DEFAULT 'active' NOT NULL CONSTRAINT customers_status_ck CHECK (status IN ('active','inactive','banned','pending')),
  birth_date     DATE,
  created_at     TIMESTAMP(3) WITH TIME ZONE DEFAULT SYSTIMESTAMP NOT NULL,
  updated_at     TIMESTAMP(3),
  last_seen      DATE,
  preferences    VARCHAR2(4000) DEFAULT '{}' NOT NULL CONSTRAINT customers_prefs_ck CHECK (preferences IS JSON),
  bio            CLOB,
  notes          VARCHAR2(4000),
  avatar         BLOB,
  lifetime_value NUMBER(14,2) DEFAULT 0 NOT NULL,
  loyalty_points NUMBER(19) DEFAULT 0 NOT NULL,
  email_domain   VARCHAR2(400) GENERATED ALWAYS AS (SUBSTR(email, INSTR(email, '@') + 1, 100)) VIRTUAL
);
CREATE UNIQUE INDEX customers_email_uq ON customers (LOWER(email));
CREATE INDEX customers_country_created_idx ON customers (country, created_at DESC);
COMMENT ON TABLE customers IS 'People who bought (or tried to buy) something. About 3,000 rows.';
COMMENT ON COLUMN customers.notes IS 'NULL vs empty: Oracle treats an empty string as NULL, so only NULL, spaces only and the text NULL occur.';
COMMENT ON COLUMN customers.loyalty_points IS 'Some values are above 2^53 (9007199254740992); a UI that uses JavaScript numbers shows them wrong.';
COMMENT ON COLUMN customers.bio IS 'Long text (CLOB): some rows hold 50 KB.';

INSERT INTO customers (email, full_name, display_name, country, status, birth_date, created_at, last_seen, preferences, bio, notes, avatar, lifetime_value, loyalty_points)
SELECT LOWER(f || '.' || l || n || '@example.' || DECODE(MOD(ORA_HASH(n || ':1'), 4), 0, 'com', 1, 'org', 2, 'net', 'io')),
  f || ' ' || l,
  CASE MOD(n, 9) WHEN 0 THEN NULL
    WHEN 1 THEN f || ' ' || REGEXP_SUBSTR('🙂,🚀,🎧,🐙,❤️', '[^,]+', 1, MOD(ORA_HASH(n || ':2'), 5) + 1)
    WHEN 2 THEN REGEXP_SUBSTR('محمد علي,שלום עולם,فاطمة الزهراء,יוסי כהן', '[^,]+', 1, MOD(ORA_HASH(n || ':3'), 4) + 1)
    WHEN 3 THEN REGEXP_SUBSTR('李雷,田中 太郎,김민준,Ñandú Ç,Ωmega Ж', '[^,]+', 1, MOD(ORA_HASH(n || ':3'), 5) + 1)
    ELSE f END,
  REGEXP_SUBSTR('US,GB,DE,IN,JP,BR,FR,AE,IL,SE', '[^,]+', 1, MOD(ORA_HASH(n || ':4'), 10) + 1),
  REGEXP_SUBSTR('active,active,active,active,inactive,pending,banned', '[^,]+', 1, MOD(ORA_HASH(n || ':5'), 7) + 1),
  CASE WHEN MOD(n, 17) = 0 THEN NULL ELSE DATE '1950-01-01' + MOD(ORA_HASH(n || ':6'), 20000) END,
  TIMESTAMP '2022-01-01 00:00:00 +00:00' + NUMTODSINTERVAL(MOD(ORA_HASH(n || ':7'), 1400), 'DAY') + NUMTODSINTERVAL(MOD(ORA_HASH(n || ':8'), 86400), 'SECOND'),
  CASE WHEN MOD(n, 6) = 0 THEN NULL ELSE DATE '2026-01-01' + MOD(ORA_HASH(n || ':9'), 330) END,
  '{"newsletter": ' || CASE WHEN MOD(n, 3) = 0 THEN 'true' ELSE 'false' END || ', "theme": "' || DECODE(MOD(n, 3), 0, 'light', 1, 'dark', 'auto') || '", "lang": "' ||
    REGEXP_SUBSTR('en,de,hi,ja,pt', '[^,]+', 1, MOD(ORA_HASH(n || ':10'), 5) + 1) || '", "notifications": {"email": ' || CASE WHEN MOD(n, 2) = 0 THEN 'true' ELSE 'false' END || ', "sms": ' || CASE WHEN MOD(n, 5) = 0 THEN 'true' ELSE 'false' END || '}}',
  CASE WHEN MOD(n, 50) = 0 THEN rep_clob('Lorem ipsum dolor sit amet, consectetur adipiscing elit. 日本語のテキスト 🙂 ' || n || CHR(10), 600)
       WHEN MOD(n, 10) = 0 THEN TO_CLOB('Short bio of customer ' || n) END,
  CASE WHEN MOD(n, 5) = 0 THEN NULL WHEN MOD(n, 11) = 0 THEN '   ' WHEN MOD(n, 13) = 0 THEN 'NULL' ELSE 'Prefers delivery after ' || (9 + MOD(n, 9)) || ':00' END,
  CASE WHEN MOD(n, 10) = 0 THEN TO_BLOB(STANDARD_HASH(TO_CHAR(n), 'MD5')) WHEN MOD(n, 400) = 1 THEN rep_blob('89504E47', 16384) END,
  ROUND(MOD(ORA_HASH(n || ':14'), 5000000) / 100, 2),
  CASE WHEN MOD(n, 100) = 0 THEN 9007199254740993 + n ELSE MOD(ORA_HASH(n || ':15'), 100000) END
FROM (SELECT n, REGEXP_SUBSTR('Ada,José,Zoë,Søren,Priya,Łukasz,Anna,Mohammed,Yuki,Chen,Olga,Liam,Sofia,Noah,Aisha,Hugo,Mei,Ravi,Elena,Tom', '[^,]+', 1, MOD(ORA_HASH(n || ':16'), 20) + 1) f,
             REGEXP_SUBSTR('Lovelace,García,Müller,Nguyen,Sharma,Kowalski,Ivanov,Hassan,Tanaka,Silva,Smith,Dubois,Rossi,Cohen,Khan,Åberg,Wang,Patel,Novak,Brown', '[^,]+', 1, MOD(ORA_HASH(n || ':17'), 20) + 1) l
      FROM nums_tmp WHERE n <= 3000) ORDER BY n;

INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  ('o.brien+tag@example.com', 'Seán O''Brien', 'Seán "the Boss" O''Brien', 'IE', 'active', '{"quote": "it''s \"fine\""}', 'two' || CHR(10) || 'lines' || CHR(9) || 'and a tab', 9223372036854775807, 999999999999.99, NULL, NULL);
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value) VALUES
  ('bobby@example.com', 'Robert''); DROP TABLE customers;--', '🙂🙂🙂', 'US', 'active', '[]', NULL, -9223372036854775807, 0.01);
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value) VALUES
  ('rtl@example.com', 'محمد علي', 'שלום עולם مرحبا', 'AE', 'active', '{"dir": "rtl"}', 'abc ' || UNISTR('\200F') || 'עברית' || UNISTR('\200E') || ' def', 0, 0);
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value) VALUES
  ('zero.width@example.com', 'Zero' || UNISTR('\200B') || 'Width' || UNISTR('\00A0') || 'Name', 'e' || UNISTR('\0301') || ' (combining accent)', 'FR', 'pending', '{}', NULL, 0, 0);
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value) VALUES
  ('long.name@example.com', RPAD('Averyveryverylongname ', 198, 'Averyveryverylongname '), NULL, 'DE', 'inactive', '{}', RPAD('x', 4000, 'x'), 1, 1);
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  ('image@example.com', 'Pixel Person', 'has a real 1x1 PNG avatar', 'US', 'active', '{}', NULL, 7, 12.50, 'Avatar is a real PNG.',
   HEXTORAW('89504E470D0A1A0A0000000D49484452000000010000000108060000001F15C4890000000D49444154789C6364F8CFCF00000302010098A8A4CC0000000049454E44AE426082'));

-- ---------------------------------------------------------------- products
CREATE TABLE products (
  id              NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  sku             VARCHAR2(20) NOT NULL CONSTRAINT products_sku_uq UNIQUE,
  name            VARCHAR2(200) NOT NULL,
  category_id     NUMBER NOT NULL CONSTRAINT products_category_fk REFERENCES categories (id),
  price           NUMBER(12,4) NOT NULL CONSTRAINT products_price_ck CHECK (price >= 0),
  cost            NUMBER(12,4),
  weight_kg       BINARY_DOUBLE,
  attributes      VARCHAR2(4000) CONSTRAINT products_attrs_ck CHECK (attributes IS JSON),
  description     CLOB,
  image           BLOB,
  in_stock        NUMBER(1) DEFAULT 1 NOT NULL CONSTRAINT products_stock_ck CHECK (in_stock IN (0, 1)),
  release_date    DATE,
  discontinued_at TIMESTAMP WITH TIME ZONE
);
CREATE INDEX products_category_idx ON products (category_id);
COMMENT ON TABLE products IS 'About 500 products. price has four decimals on purpose. in_stock is 0 or 1 (older Oracle versions have no BOOLEAN column).';
INSERT INTO products (sku, name, category_id, price, cost, weight_kg, attributes, description, image, in_stock, release_date, discontinued_at)
SELECT 'SKU-' || LPAD(n, 5, '0'),
  REGEXP_SUBSTR('Pro,Mini,Ultra,Classic,Eco,Smart,Turbo,Nano', '[^,]+', 1, MOD(ORA_HASH(n || ':1'), 8) + 1) || ' ' ||
  REGEXP_SUBSTR('Phone,Laptop,Headset,Kettle,Novel,Shirt,Puzzle,Tea,Spade,Speaker,Jacket,Camera', '[^,]+', 1, MOD(ORA_HASH(n || ':2'), 12) + 1) || ' ' || n,
  1 + MOD(ORA_HASH(n || ':3'), 25),
  ROUND(MOD(ORA_HASH(n || ':4'), 200000) / 100 + 0.99, 4),
  CASE WHEN MOD(n, 9) = 0 THEN NULL ELSE ROUND(MOD(ORA_HASH(n || ':4'), 150000) / 100, 4) END,
  CASE WHEN MOD(n, 12) = 0 THEN NULL ELSE MOD(ORA_HASH(n || ':5'), 20000) / 1000 END,
  CASE WHEN MOD(n, 20) = 0 THEN NULL ELSE '{"color": "' || REGEXP_SUBSTR('red,blue,black,white,green', '[^,]+', 1, MOD(ORA_HASH(n || ':9'), 5) + 1) || '", "warranty_months": ' || 12 * (1 + MOD(ORA_HASH(n || ':10'), 3)) ||
    ', "eco": ' || CASE WHEN MOD(n, 3) = 0 THEN 'true' ELSE 'false' END || ', "specs": {"rating": ' || TO_CHAR(MOD(ORA_HASH(n || ':11'), 50) / 10, 'FM0.0') || ', "tags": ["a", "b' || MOD(n, 5) || '"]}}' END,
  CASE WHEN MOD(n, 25) = 0 THEN rep_clob('A long product description that wraps over many lines. ' || CHR(10), 300) ELSE TO_CLOB('Description of product ' || n) END,
  CASE WHEN MOD(n, 30) = 0 THEN rep_blob('89504E47', 200) END,
  CASE WHEN MOD(n, 7) <> 0 THEN 1 ELSE 0 END,
  DATE '2018-01-01' + MOD(ORA_HASH(n || ':12'), 3000),
  CASE WHEN MOD(n, 40) = 0 THEN TIMESTAMP '2025-06-01 12:00:00 +05:30' END
FROM nums_tmp WHERE n <= 500 ORDER BY n;

-- ---------------------------------------------------------------- orders, items, payments
CREATE TABLE orders (
  id               NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id      NUMBER NOT NULL CONSTRAINT orders_customer_fk REFERENCES customers (id),
  status           VARCHAR2(10) DEFAULT 'new' NOT NULL CONSTRAINT orders_status_ck CHECK (status IN ('new','paid','shipped','delivered','cancelled','refunded')),
  placed_at        TIMESTAMP(0) WITH TIME ZONE NOT NULL,
  shipped_at       TIMESTAMP(0) WITH TIME ZONE,
  total            NUMBER(14,2) DEFAULT 0 NOT NULL,
  currency         CHAR(3) DEFAULT 'USD' NOT NULL,
  shipping_address VARCHAR2(500) CONSTRAINT orders_addr_ck CHECK (shipping_address IS JSON),
  notes            VARCHAR2(500)
);
CREATE INDEX orders_customer_idx ON orders (customer_id);
CREATE INDEX orders_placed_idx ON orders (placed_at);
CREATE INDEX orders_status_placed_idx ON orders (status, placed_at);
COMMENT ON TABLE orders IS 'About 8,000 orders; total is the sum of order_items.';
INSERT INTO orders (customer_id, status, placed_at, currency, shipping_address, notes)
SELECT 1 + MOD(ORA_HASH(n || ':1'), 3000),
  REGEXP_SUBSTR('new,paid,shipped,delivered,delivered,delivered,cancelled,refunded', '[^,]+', 1, MOD(ORA_HASH(n || ':2'), 8) + 1),
  TIMESTAMP '2025-01-01 00:00:00 +00:00' + NUMTODSINTERVAL(MOD(ORA_HASH(n || ':3'), 700), 'DAY') + NUMTODSINTERVAL(MOD(ORA_HASH(n || ':4'), 86400), 'SECOND'),
  REGEXP_SUBSTR('USD,USD,EUR,GBP,INR,JPY', '[^,]+', 1, MOD(ORA_HASH(n || ':5'), 6) + 1),
  CASE WHEN MOD(n, 10) = 0 THEN NULL ELSE '{"city": "' || REGEXP_SUBSTR('Pune,Berlin,Osaka,Austin,Lyon', '[^,]+', 1, MOD(ORA_HASH(n || ':6'), 5) + 1) || '", "zip": "' || LPAD(MOD(ORA_HASH(n || ':7'), 99999), 5, '0') || '", "gift": ' || CASE WHEN MOD(n, 9) = 0 THEN 'true' ELSE 'false' END || '}' END,
  CASE WHEN MOD(n, 6) = 0 THEN NULL WHEN MOD(n, 33) = 0 THEN 'Leave with the neighbour 🏠' END
FROM nums_tmp WHERE n <= 8000 ORDER BY n;
UPDATE orders SET shipped_at = placed_at + INTERVAL '2 03:00:00' DAY TO SECOND WHERE status IN ('shipped', 'delivered', 'refunded');

CREATE TABLE order_items (
  order_id   NUMBER NOT NULL CONSTRAINT order_items_order_fk REFERENCES orders (id) ON DELETE CASCADE,
  line_no    NUMBER(5) NOT NULL,
  product_id NUMBER NOT NULL CONSTRAINT order_items_product_fk REFERENCES products (id),
  quantity   NUMBER NOT NULL CONSTRAINT order_items_qty_ck CHECK (quantity > 0),
  unit_price NUMBER(12,4) NOT NULL,
  discount   NUMBER(5,4) DEFAULT 0 NOT NULL,
  line_total NUMBER(14,2) GENERATED ALWAYS AS (ROUND(quantity * unit_price * (1 - discount), 2)) VIRTUAL,
  CONSTRAINT order_items_pk PRIMARY KEY (order_id, line_no)
);
CREATE INDEX order_items_product_idx ON order_items (product_id);
COMMENT ON TABLE order_items IS 'Composite primary key (order_id, line_no). About 24,000 rows.';
INSERT INTO order_items (order_id, line_no, product_id, quantity, unit_price, discount)
SELECT o.id, n.n, p.id, 1 + MOD(ORA_HASH((o.id * 10 + n.n) || ':2'), 5), p.price, CASE WHEN MOD(ORA_HASH((o.id * 10 + n.n) || ':3'), 4) = 0 THEN 0.1 ELSE 0 END
FROM orders o JOIN nums_tmp n ON n.n <= 1 + MOD(ORA_HASH(o.id || ':20'), 5)
JOIN products p ON p.id = 1 + MOD(ORA_HASH((o.id * 10 + n.n) || ':1'), 500);
UPDATE orders o SET total = (SELECT NVL(SUM(line_total), 0) FROM order_items i WHERE i.order_id = o.id);

CREATE TABLE payments (
  id           RAW(16) PRIMARY KEY,
  order_id     NUMBER NOT NULL CONSTRAINT payments_order_fk REFERENCES orders (id) ON DELETE CASCADE,
  method       VARCHAR2(15) NOT NULL CONSTRAINT payments_method_ck CHECK (method IN ('card','paypal','bank_transfer','voucher','crypto')),
  amount       NUMBER(14,2) NOT NULL,
  paid_at      TIMESTAMP(0) WITH TIME ZONE,
  provider_ref VARCHAR2(40),
  raw_response VARCHAR2(500) CONSTRAINT payments_raw_ck CHECK (raw_response IS JSON)
);
CREATE INDEX payments_order_idx ON payments (order_id);
INSERT INTO payments
SELECT STANDARD_HASH('pay' || o.id, 'MD5'), o.id, REGEXP_SUBSTR('card,card,card,paypal,bank_transfer,voucher,crypto', '[^,]+', 1, MOD(ORA_HASH(o.id || ':30'), 7) + 1), o.total,
  CASE WHEN o.status = 'new' THEN NULL ELSE o.placed_at + INTERVAL '5' MINUTE END,
  CASE WHEN MOD(o.id, 8) = 0 THEN NULL ELSE 'ref_' || LOWER(SUBSTR(RAWTOHEX(STANDARD_HASH(TO_CHAR(o.id), 'MD5')), 1, 12)) END,
  CASE WHEN MOD(o.id, 3) = 0 THEN '{"ok": ' || CASE WHEN o.status <> 'cancelled' THEN 'true' ELSE 'false' END || ', "code": ' || (200 + MOD(o.id, 3)) || ', "trace": [1, 2.50, "x", null]}' END
FROM orders o WHERE o.status <> 'cancelled';

-- ---------------------------------------------------------------- audit log, trigger, view, routines, sequence
CREATE TABLE audit_log (
  id         NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  table_name VARCHAR2(64) NOT NULL,
  row_id     NUMBER NOT NULL,
  old_value  VARCHAR2(100),
  new_value  VARCHAR2(100),
  changed_at TIMESTAMP(3) DEFAULT SYSTIMESTAMP NOT NULL
);
COMMENT ON TABLE audit_log IS 'Filled by the trigger orders_audit_trg: change an order status and a row appears here.';
CREATE OR REPLACE TRIGGER orders_audit_trg AFTER UPDATE OF status ON orders FOR EACH ROW
BEGIN
  IF :NEW.status <> :OLD.status THEN
    INSERT INTO audit_log (table_name, row_id, old_value, new_value) VALUES ('orders', :NEW.id, :OLD.status, :NEW.status);
  END IF;
END;
/
CREATE OR REPLACE VIEW order_summary AS
SELECT o.id AS order_id, c.id AS customer_id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total,
       COUNT(i.line_no) AS line_count, NVL(SUM(i.quantity), 0) AS units
FROM orders o JOIN customers c ON c.id = o.customer_id LEFT JOIN order_items i ON i.order_id = o.id
GROUP BY o.id, c.id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total;
COMMENT ON TABLE order_summary IS 'One row per order with customer name and line counts.';
CREATE OR REPLACE FUNCTION customer_total(p_customer NUMBER) RETURN NUMBER IS
  v NUMBER;
BEGIN
  SELECT NVL(SUM(total), 0) INTO v FROM orders WHERE customer_id = p_customer AND status NOT IN ('cancelled', 'refunded');
  RETURN v;
END;
/
CREATE OR REPLACE PROCEDURE cancel_stale_orders(p_days IN NUMBER, p_cancelled OUT NUMBER) IS
BEGIN
  UPDATE orders SET status = 'cancelled' WHERE status = 'new' AND placed_at < SYSTIMESTAMP - NUMTODSINTERVAL(p_days, 'DAY');
  p_cancelled := SQL%ROWCOUNT;
END;
/
CREATE OR REPLACE FUNCTION slow_count(p_seconds NUMBER DEFAULT 10) RETURN NUMBER IS
  v NUMBER;
BEGIN
  DBMS_SESSION.SLEEP(p_seconds);
  SELECT COUNT(*) INTO v FROM orders;
  RETURN v;
END;
/
CREATE SEQUENCE invoice_seq START WITH 100000 INCREMENT BY 1;

-- ---------------------------------------------------------------- type zoo, text zoo, time zones
CREATE TABLE type_zoo (
  id        NUMBER(5) PRIMARY KEY,
  note      VARCHAR2(100),
  n_int     NUMBER(38), n_exact NUMBER(38,18), n_any NUMBER, bf BINARY_FLOAT, bd BINARY_DOUBLE,
  chr       CHAR(5), vchr VARCHAR2(10), nchr NVARCHAR2(10), clb CLOB, nclb NCLOB, rw RAW(16), blb BLOB,
  d         DATE, ts TIMESTAMP(9), tstz TIMESTAMP(6) WITH TIME ZONE, tsltz TIMESTAMP(6) WITH LOCAL TIME ZONE,
  iv_ym     INTERVAL YEAR(4) TO MONTH, iv_ds INTERVAL DAY(5) TO SECOND(6)
);
COMMENT ON TABLE type_zoo IS 'One row per interesting value for every classic Oracle type. Row 1 ordinary, 2 maximums, 3 minimums, 4 all NULL, 5 to 7 float oddities.';
INSERT INTO type_zoo VALUES (1, 'ordinary values', 1, 1.5, 1.5, 1.5, 1.5, 'ab', 'abc', N'abc', TO_CLOB('text'), TO_NCLOB('ntext'), HEXTORAW('00FF10'), HEXTORAW('00FF10'),
  DATE '2026-12-02', TIMESTAMP '2026-12-02 13:45:10.123456789', TIMESTAMP '2026-12-02 13:45:10.123456 +05:30', TIMESTAMP '2026-12-02 13:45:10.123456 +00:00', INTERVAL '1-2' YEAR TO MONTH, INTERVAL '3 04:05:06.789' DAY TO SECOND);
INSERT INTO type_zoo VALUES (2, 'maximums', 99999999999999999999999999999999999999, 12345678901234567890.123456789012345678, 9.99999999999999999999999999999999999999E125, 3.40282347E+38f, 1.7976931348623157E+308d,
  'zzzzz', 'zzzzzzzzzz', N'zzzzzzzzzz', rep_clob('long ', 2000), TO_NCLOB('n'), HEXTORAW('FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF'), HEXTORAW('FFFFFFFF'),
  DATE '9999-12-31', TIMESTAMP '9999-12-31 23:59:59.999999999', TIMESTAMP '9999-12-31 23:59:59.999999 -12:00', TIMESTAMP '9999-12-31 23:59:59.999999 +00:00', INTERVAL '9999-11' YEAR(4) TO MONTH, INTERVAL '99999 23:59:59.999999' DAY(5) TO SECOND(6));
INSERT INTO type_zoo VALUES (3, 'minimums', -99999999999999999999999999999999999999, -12345678901234567890.123456789012345678, -1E-130, -3.40282347E+38f, 2.2250738585072014E-308d,
  ' ', ' ', N' ', NULL, NULL, HEXTORAW('00'), HEXTORAW('00'),
  DATE '-4712-01-01', TIMESTAMP '0001-01-01 00:00:00.000000000', TIMESTAMP '0001-01-01 00:00:00.000000 +14:00', TIMESTAMP '0001-01-01 00:00:00.000000 +00:00', INTERVAL '-9999-11' YEAR(4) TO MONTH, INTERVAL '-99999 23:59:59.999999' DAY(5) TO SECOND(6));
INSERT INTO type_zoo (id, note) VALUES (4, 'all NULL');
INSERT INTO type_zoo (id, note, bf, bd) VALUES (5, 'floating special values', BINARY_FLOAT_NAN, BINARY_DOUBLE_NAN);
INSERT INTO type_zoo (id, note, bf, bd) VALUES (6, 'infinities', BINARY_FLOAT_INFINITY, -BINARY_DOUBLE_INFINITY);
INSERT INTO type_zoo (id, note, n_any, bd) VALUES (7, 'float rounding', 0.1 + 0.2, 0.1 + 0.2);

CREATE TABLE text_zoo (id NUMBER GENERATED ALWAYS AS IDENTITY PRIMARY KEY, label VARCHAR2(100) NOT NULL, val CLOB);
COMMENT ON TABLE text_zoo IS 'Strings that break naive UIs: NULL vs empty (Oracle has no empty string), quotes, newlines, unicode, emoji, right-to-left, control characters, huge values.';
INSERT INTO text_zoo (label, val)
SELECT label, val FROM (
 SELECT 1 o, 'NULL' label, TO_CLOB(NULL) val FROM dual UNION ALL
 SELECT 2, 'empty string (stored as NULL in Oracle)', TO_CLOB('') FROM dual UNION ALL
 SELECT 3, 'one space', TO_CLOB(' ') FROM dual UNION ALL SELECT 4, 'the word NULL', TO_CLOB('NULL') FROM dual UNION ALL SELECT 5, 'the word null in lower case', TO_CLOB('null') FROM dual UNION ALL
 SELECT 6, 'zero', TO_CLOB('0') FROM dual UNION ALL SELECT 7, 'false', TO_CLOB('false') FROM dual UNION ALL SELECT 8, 'leading and trailing spaces', TO_CLOB('   padded   ') FROM dual UNION ALL
 SELECT 9, 'newline', TO_CLOB('line one' || CHR(10) || 'line two') FROM dual UNION ALL SELECT 10, 'CRLF', TO_CLOB('a' || CHR(13) || CHR(10) || 'b') FROM dual UNION ALL SELECT 11, 'tab', TO_CLOB('a' || CHR(9) || 'b') FROM dual UNION ALL
 SELECT 12, 'single quote', TO_CLOB('it''s') FROM dual UNION ALL SELECT 13, 'double quote', TO_CLOB('say "hi"') FROM dual UNION ALL SELECT 14, 'backslash', TO_CLOB('C:\Users\demo\file.txt') FROM dual UNION ALL
 SELECT 15, 'percent and underscore', TO_CLOB('100%_sure') FROM dual UNION ALL SELECT 16, 'SQL injection lookalike', TO_CLOB('''; DROP TABLE x; --') FROM dual UNION ALL
 SELECT 17, 'HTML', TO_CLOB('<script>alert(1)</script> &amp; <b>bold</b>') FROM dual UNION ALL SELECT 18, 'JSON in text', TO_CLOB('{"a": 1, "b": [true, null]}') FROM dual UNION ALL
 SELECT 19, 'CSV trap', TO_CLOB('a,"b",c' || CHR(10) || '1,2,3') FROM dual UNION ALL SELECT 20, 'emoji', TO_CLOB('😀🎉🚀👨‍👩‍👧‍👦🏳️‍🌈') FROM dual UNION ALL
 SELECT 21, 'emoji with skin tone', TO_CLOB('👋🏽') FROM dual UNION ALL SELECT 22, 'flags', TO_CLOB('🇮🇳🇯🇵🇩🇪') FROM dual UNION ALL SELECT 23, 'Hindi', TO_CLOB('नमस्ते दुनिया') FROM dual UNION ALL
 SELECT 24, 'Japanese', TO_CLOB('こんにちは世界') FROM dual UNION ALL SELECT 25, 'Chinese', TO_CLOB('你好，世界') FROM dual UNION ALL SELECT 26, 'Arabic (right to left)', TO_CLOB('مرحبا بالعالم') FROM dual UNION ALL
 SELECT 27, 'Hebrew (right to left)', TO_CLOB('שלום עולם') FROM dual UNION ALL SELECT 28, 'mixed direction', TO_CLOB('Order #42 من أحمد to שרה') FROM dual UNION ALL
 SELECT 29, 'combining accents', TO_CLOB('e' || UNISTR('\0301') || ' vs ' || UNISTR('\00E9')) FROM dual UNION ALL SELECT 30, 'zero-width space', TO_CLOB('a' || UNISTR('\200B') || 'b') FROM dual UNION ALL
 SELECT 31, 'right-to-left override', TO_CLOB('abc' || UNISTR('\202E') || 'def') FROM dual UNION ALL SELECT 32, 'non-breaking space', TO_CLOB('a' || UNISTR('\00A0') || 'b') FROM dual UNION ALL
 SELECT 33, 'wide characters', TO_CLOB('ＡＢＣ１２３') FROM dual UNION ALL SELECT 34, 'ESC and bell control characters', TO_CLOB('a' || CHR(27) || '[31mred' || CHR(7)) FROM dual UNION ALL
 SELECT 35, 'very long line, no spaces', rep_clob('abcdefghij', 5000) FROM dual UNION ALL
 SELECT 36, '100 KB of lines', rep_clob('line of text with some padding in it' || CHR(10), 3000) FROM dual UNION ALL
 SELECT 37, '1 MB text', rep_clob('0123456789abcdef', 65536) FROM dual) ORDER BY o;

CREATE TABLE tz_samples (id NUMBER(5) PRIMARY KEY, label VARCHAR2(100) NOT NULL, tstz TIMESTAMP(3) WITH TIME ZONE, ts TIMESTAMP(3), tsltz TIMESTAMP(3) WITH LOCAL TIME ZONE, tz_name VARCHAR2(40));
COMMENT ON TABLE tz_samples IS 'TIMESTAMP WITH TIME ZONE keeps the offset; plain TIMESTAMP has none; WITH LOCAL TIME ZONE is shown in the session time zone (+00:00 here).';
INSERT INTO tz_samples VALUES (1, 'UTC midnight', TIMESTAMP '2026-03-29 00:00:00 +00:00', TIMESTAMP '2026-03-29 00:00:00', TIMESTAMP '2026-03-29 00:00:00 +00:00', 'UTC');
INSERT INTO tz_samples VALUES (2, 'India +05:30', TIMESTAMP '2026-03-29 05:30:00 +05:30', TIMESTAMP '2026-03-29 05:30:00', TIMESTAMP '2026-03-29 05:30:00 +05:30', 'Asia/Kolkata');
INSERT INTO tz_samples VALUES (3, 'Nepal +05:45', TIMESTAMP '2026-03-29 05:45:00 +05:45', TIMESTAMP '2026-03-29 05:45:00', TIMESTAMP '2026-03-29 05:45:00 +05:45', 'Asia/Kathmandu');
INSERT INTO tz_samples VALUES (4, 'New York -04:00 (DST)', TIMESTAMP '2026-03-28 20:00:00 -04:00', TIMESTAMP '2026-03-28 20:00:00', TIMESTAMP '2026-03-28 20:00:00 -04:00', 'America/New_York');
INSERT INTO tz_samples VALUES (5, 'named region Europe/Berlin', TIMESTAMP '2026-03-29 03:00:00 Europe/Berlin', TIMESTAMP '2026-03-29 03:00:00', TIMESTAMP '2026-03-29 03:00:00 Europe/Berlin', 'Europe/Berlin');
INSERT INTO tz_samples VALUES (6, 'year 9999', TIMESTAMP '9999-12-31 12:00:00 +00:00', TIMESTAMP '9999-12-31 12:00:00', NULL, NULL);
INSERT INTO tz_samples VALUES (7, 'NULL', NULL, NULL, NULL, NULL);

-- ---------------------------------------------------------------- big_events: 1,000,000 rows
CREATE TABLE big_events (
  id          NUMBER PRIMARY KEY,
  occurred_at TIMESTAMP(0) NOT NULL,
  user_id     NUMBER NOT NULL,
  event_type  VARCHAR2(20) NOT NULL,
  amount      NUMBER(12,2),
  payload     VARCHAR2(200),
  ip          VARCHAR2(15),
  note        VARCHAR2(100)
);
COMMENT ON TABLE big_events IS '1,000,000 rows. Use it to test streaming, paging, scrolling, export and Cancel.';
INSERT /*+ APPEND */ INTO big_events
SELECT n, TIMESTAMP '2025-01-01 00:00:00' + NUMTODSINTERVAL(n * 30, 'SECOND'), 1 + MOD(ORA_HASH(n || ':1'), 50000),
  DECODE(MOD(ORA_HASH(n || ':2'), 8), 0, 'page_view', 1, 'click', 2, 'login', 3, 'logout', 4, 'purchase', 5, 'refund', 6, 'error', 'signup'),
  CASE WHEN MOD(n, 3) = 0 THEN NULL ELSE MOD(ORA_HASH(n || ':3'), 1000000) / 100 END,
  '{"n": ' || MOD(n, 100) || ', "ok": ' || CASE WHEN MOD(n, 9) <> 0 THEN 'true' ELSE 'false' END || '}',
  '10.' || MOD(ORA_HASH(n || ':4'), 256) || '.' || MOD(ORA_HASH(n || ':5'), 256) || '.' || (MOD(ORA_HASH(n || ':6'), 254) + 1),
  CASE WHEN MOD(n, 10) = 0 THEN 'event number ' || n || ' 🙂' END
FROM nums_tmp;
COMMIT;
CREATE INDEX big_events_type_idx ON big_events (event_type);

-- ---------------------------------------------------------------- cleanup, accounts
DROP FUNCTION rep_clob;
DROP FUNCTION rep_blob;
DROP TABLE nums_tmp PURGE;
CREATE TABLE demo_meta (k VARCHAR2(40) PRIMARY KEY, v VARCHAR2(100) NOT NULL);
INSERT INTO demo_meta VALUES ('version', '1');
INSERT INTO demo_meta VALUES ('seeded_at', TO_CHAR(SYSTIMESTAMP, 'YYYY-MM-DD HH24:MI:SS'));
COMMIT;
BEGIN
  FOR t IN (SELECT table_name FROM user_tables) LOOP EXECUTE IMMEDIATE 'GRANT SELECT ON demo.' || t.table_name || ' TO demo_ro'; END LOOP;
  FOR v IN (SELECT view_name FROM user_views) LOOP EXECUTE IMMEDIATE 'GRANT SELECT ON demo.' || v.view_name || ' TO demo_ro'; END LOOP;
  DBMS_STATS.GATHER_SCHEMA_STATS('DEMO');
END;
/
EXIT
