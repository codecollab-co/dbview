-- DBView demo database for PostgreSQL: database "demo", schema "shop".
-- Run by scripts/demo/seed.sh as role demo inside an empty database; throwaway data, deterministic (no random()).
SET client_min_messages = warning;
CREATE SCHEMA shop;
SET search_path = shop, pg_temp;

-- Deterministic pseudo-random helper (session-temporary; not part of the demo).
CREATE FUNCTION pg_temp.h(i bigint, salt int) RETURNS int LANGUAGE sql IMMUTABLE AS
$$ SELECT ('x' || substr(md5(i::text || ':' || salt::text), 1, 7))::bit(28)::int $$;

-- ---------------------------------------------------------------- types
CREATE TYPE customer_status AS ENUM ('active', 'inactive', 'banned', 'pending');
CREATE TYPE order_status AS ENUM ('new', 'paid', 'shipped', 'delivered', 'cancelled', 'refunded');
CREATE TYPE payment_method AS ENUM ('card', 'paypal', 'bank_transfer', 'voucher', 'crypto');
CREATE TYPE address_t AS (street text, city text, postcode text, country char(2));
CREATE DOMAIN email_t AS text CHECK (VALUE ~ '^[^@\s]+@[^@\s]+$');

-- ---------------------------------------------------------------- categories (self foreign key)
CREATE TABLE categories (
  id         integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  parent_id  integer REFERENCES categories (id) ON DELETE SET NULL,
  name       text NOT NULL,
  slug       text NOT NULL UNIQUE,
  description text
);
COMMENT ON TABLE categories IS 'Product categories. parent_id points at another row of this table (a tree three levels deep).';
COMMENT ON COLUMN categories.parent_id IS 'NULL for a top-level category.';
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Electronics', 'electronics', NULL), ('Home & Garden', 'home-garden', NULL), ('Books', 'books', NULL),
  ('Clothing', 'clothing', NULL), ('Toys', 'toys', NULL), ('Food', 'food', NULL);
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Phones', 'phones', 1), ('Laptops', 'laptops', 1), ('Audio', 'audio', 1),
  ('Kitchen', 'kitchen', 2), ('Garden tools', 'garden-tools', 2),
  ('Fiction', 'fiction', 3), ('Science', 'science', 3), ('Comics', 'comics', 3),
  ('Men', 'men', 4), ('Women', 'women', 4), ('Kids', 'kids', 4),
  ('Board games', 'board-games', 5), ('Puzzles', 'puzzles', 5),
  ('Snacks', 'snacks', 6), ('Tea & coffee', 'tea-coffee', 6);
INSERT INTO categories (name, slug, parent_id) VALUES
  ('Headphones', 'headphones', 9), ('Speakers', 'speakers', 9), ('Gaming laptops', 'gaming-laptops', 8),
  ('Manga', 'manga', 14), ('Chef knives', 'chef-knives', 10);

-- ---------------------------------------------------------------- customers
CREATE TABLE customers (
  id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email           email_t NOT NULL,
  full_name       text NOT NULL,
  display_name    text,
  country         char(2) NOT NULL,
  status          customer_status NOT NULL DEFAULT 'active',
  birth_date      date,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz,
  last_seen       timestamp,
  preferences     jsonb NOT NULL DEFAULT '{}',
  tags            text[] NOT NULL DEFAULT '{}',
  billing_address address_t,
  bio             text,
  notes           text,
  avatar          bytea,
  lifetime_value  numeric(14,2) NOT NULL DEFAULT 0,
  loyalty_points  bigint NOT NULL DEFAULT 0,
  email_domain    text GENERATED ALWAYS AS (split_part(email, '@', 2)) STORED,
  CONSTRAINT customers_loyalty_nonneg CHECK (loyalty_points >= -9223372036854775807)
);
COMMENT ON TABLE customers IS 'People who bought (or tried to buy) something. About 3,000 rows.';
COMMENT ON COLUMN customers.display_name IS 'Free text with unicode, emoji and right-to-left names. NULL when the customer set none.';
COMMENT ON COLUMN customers.notes IS 'Test for NULL vs empty: NULL, empty string, spaces only, and the text NULL all occur.';
COMMENT ON COLUMN customers.loyalty_points IS 'Some values are above 2^53 (9007199254740992); a UI that uses JavaScript numbers shows them wrong.';
COMMENT ON COLUMN customers.last_seen IS 'timestamp WITHOUT time zone, on purpose.';
COMMENT ON COLUMN customers.bio IS 'Long text: some rows hold 50 KB.';
CREATE UNIQUE INDEX customers_email_lower_idx ON customers (lower(email));
CREATE INDEX customers_status_idx ON customers (status) WHERE status <> 'active';
CREATE INDEX customers_prefs_gin ON customers USING gin (preferences jsonb_path_ops);
CREATE INDEX customers_country_created_idx ON customers (country, created_at DESC) INCLUDE (lifetime_value);
CREATE INDEX customers_tags_gin ON customers USING gin (tags);

INSERT INTO customers (email, full_name, display_name, country, status, birth_date, created_at, last_seen,
                       preferences, tags, billing_address, bio, notes, avatar, lifetime_value, loyalty_points)
SELECT
  lower(f.s) || '.' || lower(l.s) || g || '@example.' || (ARRAY['com','org','net','io'])[1 + pg_temp.h(g,1) % 4],
  f.s || ' ' || l.s,
  CASE WHEN g % 9 = 0 THEN NULL
       WHEN g % 9 = 1 THEN f.s || ' ' || (ARRAY['🙂','🚀','🎧','🐙','👩🏽‍💻','🇮🇳','❤️'])[1 + pg_temp.h(g,2) % 7]
       WHEN g % 9 = 2 THEN (ARRAY['محمد علي','שלום עולם','فاطمة الزهراء','יוסי כהן'])[1 + pg_temp.h(g,3) % 4]
       WHEN g % 9 = 3 THEN (ARRAY['李雷','田中 太郎','김민준','Ñandú Ç','Ωmega Ж'])[1 + pg_temp.h(g,3) % 5]
       ELSE f.s END,
  (ARRAY['US','GB','DE','IN','JP','BR','FR','AE','IL','SE'])[1 + pg_temp.h(g,4) % 10],
  (ARRAY['active','active','active','active','inactive','pending','banned'])[1 + pg_temp.h(g,5) % 7]::customer_status,
  CASE WHEN g % 17 = 0 THEN NULL ELSE date '1950-01-01' + (pg_temp.h(g,6) % 20000) END,
  timestamptz '2022-01-01 00:00:00+00' + (pg_temp.h(g,7) % 1400) * interval '1 day' + (pg_temp.h(g,8) % 86400) * interval '1 second',
  CASE WHEN g % 6 = 0 THEN NULL ELSE timestamp '2026-01-01 00:00:00' + (pg_temp.h(g,9) % 330) * interval '1 day' END,
  jsonb_build_object('newsletter', g % 3 = 0, 'theme', (ARRAY['light','dark','auto'])[1 + g % 3],
                     'lang', (ARRAY['en','de','hi','ja','pt'])[1 + pg_temp.h(g,10) % 5],
                     'notifications', jsonb_build_object('email', g % 2 = 0, 'sms', g % 5 = 0)),
  CASE g % 4 WHEN 0 THEN '{}'::text[] WHEN 1 THEN ARRAY['vip'] WHEN 2 THEN ARRAY['newsletter','beta'] ELSE ARRAY['wholesale','net30',NULL] END,
  CASE WHEN g % 8 = 0 THEN NULL
       ELSE ROW((pg_temp.h(g,11) % 300 + 1) || ' Main Street', (ARRAY['Springfield','Pune','Berlin','Osaka','Lyon'])[1 + pg_temp.h(g,12) % 5],
                lpad((pg_temp.h(g,13) % 99999)::text, 5, '0'), 'US')::address_t END,
  CASE WHEN g % 50 = 0 THEN repeat('Lorem ipsum dolor sit amet, consectetur adipiscing elit. 日本語のテキスト 🙂 ' || g || E'\n', 600)
       WHEN g % 10 = 0 THEN 'Short bio of customer ' || g END,
  CASE WHEN g % 5 = 0 THEN NULL WHEN g % 7 = 0 THEN '' WHEN g % 11 = 0 THEN '   ' WHEN g % 13 = 0 THEN 'NULL'
       ELSE 'Prefers delivery after ' || (9 + g % 9) || ':00' END,
  CASE WHEN g % 10 = 0 THEN decode(md5(g::text), 'hex') WHEN g % 400 = 1 THEN decode(repeat(md5(g::text), 4096), 'hex') END,
  round((pg_temp.h(g,14) % 5000000) / 100.0, 2),
  CASE WHEN g % 100 = 0 THEN 9007199254740993 + g ELSE pg_temp.h(g,15) % 100000 END
FROM generate_series(1, 3000) g
JOIN (VALUES (0,'Ada'),(1,'José'),(2,'Zoë'),(3,'Søren'),(4,'Priya'),(5,'Łukasz'),(6,'Anna'),(7,'Mohammed'),(8,'Yuki'),(9,'Chen'),
             (10,'Olga'),(11,'Liam'),(12,'Sofia'),(13,'Noah'),(14,'Aisha'),(15,'Hugo'),(16,'Mei'),(17,'Ravi'),(18,'Elena'),(19,'Tom')) f(n, s)
  ON f.n = pg_temp.h(g,16) % 20
JOIN (VALUES (0,'Lovelace'),(1,'García'),(2,'Müller'),(3,'Nguyen'),(4,'Sharma'),(5,'Kowalski'),(6,'Ivanov'),(7,'Hassan'),(8,'Tanaka'),(9,'Silva'),
             (10,'Smith'),(11,'Dubois'),(12,'Rossi'),(13,'Cohen'),(14,'Khan'),(15,'Åberg'),(16,'Wang'),(17,'Patel'),(18,'Novak'),(19,'Brown')) l(n, s)
  ON l.n = pg_temp.h(g,17) % 20
ORDER BY g;

-- Hand-made rows with awkward values (ids 3001 and up).
INSERT INTO customers (email, full_name, display_name, country, status, preferences, notes, loyalty_points, lifetime_value, bio, avatar) VALUES
  ('o.brien+tag@example.com', E'Seán O''Brien', E'Seán "the Boss" O''Brien', 'IE', 'active', '{"quote": "it''s \"fine\""}', E'two\nlines\tand a tab', 9223372036854775807, 999999999999.99, NULL, NULL),
  ('bobby@example.com', $$Robert'); DROP TABLE customers;--$$, '🙂🙂🙂', 'US', 'active', '[]', NULL, -9223372036854775807, 0.01, NULL, NULL),
  ('rtl@example.com', 'محمد علي', 'שלום עולם مرحبا', 'AE', 'active', '{"dir": "rtl"}', 'abc ‏עברית‎ def', 0, 0, NULL, NULL),
  ('zero.width@example.com', 'Zero' || U&'\200B' || 'Width' || U&'\00A0' || 'Name', 'e' || U&'\0301' || ' (combining accent)', 'FR', 'pending', '{}', NULL, 0, 0, NULL, NULL),
  ('long.name@example.com', repeat('Averyveryverylongname ', 12), NULL, 'DE', 'inactive', '{}', repeat('x', 10000), 1, 1, NULL, NULL),
  ('image@example.com', 'Pixel Person', 'has a real 1x1 PNG avatar', 'US', 'active', '{}', NULL, 7, 12.50, 'Avatar is a real PNG.',
     decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64'));

-- ---------------------------------------------------------------- products
CREATE TABLE products (
  id            integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  sku           text NOT NULL UNIQUE,
  name          text NOT NULL,
  category_id   integer NOT NULL REFERENCES categories (id),
  price         numeric(12,4) NOT NULL CHECK (price >= 0),
  cost          numeric(12,4),
  weight_kg     double precision,
  dims_cm       integer[],
  attributes    jsonb,
  description   text,
  image         bytea,
  in_stock      boolean NOT NULL DEFAULT true,
  release_date  date,
  discontinued_at timestamptz
);
COMMENT ON TABLE products IS 'About 500 products. price has four decimals on purpose.';
COMMENT ON COLUMN products.dims_cm IS 'Array: {width, height, depth}.';
CREATE INDEX products_category_idx ON products (category_id);
CREATE INDEX products_name_trgm_like ON products (lower(name) text_pattern_ops);
CREATE INDEX products_attrs_gin ON products USING gin (attributes);

INSERT INTO products (sku, name, category_id, price, cost, weight_kg, dims_cm, attributes, description, image, in_stock, release_date, discontinued_at)
SELECT 'SKU-' || lpad(g::text, 5, '0'),
  (ARRAY['Pro','Mini','Ultra','Classic','Eco','Smart','Turbo','Nano'])[1 + pg_temp.h(g,1) % 8] || ' ' ||
  (ARRAY['Phone','Laptop','Headset','Kettle','Novel','Shirt','Puzzle','Tea','Spade','Speaker','Jacket','Camera'])[1 + pg_temp.h(g,2) % 12] || ' ' || g,
  1 + pg_temp.h(g,3) % 25,
  round((pg_temp.h(g,4) % 200000) / 100.0 + 0.99, 4),
  CASE WHEN g % 9 = 0 THEN NULL ELSE round((pg_temp.h(g,4) % 150000) / 100.0, 4) END,
  CASE WHEN g % 12 = 0 THEN NULL ELSE (pg_temp.h(g,5) % 20000) / 1000.0 END,
  CASE WHEN g % 4 = 0 THEN NULL ELSE ARRAY[pg_temp.h(g,6) % 90 + 1, pg_temp.h(g,7) % 90 + 1, pg_temp.h(g,8) % 90 + 1] END,
  CASE WHEN g % 20 = 0 THEN NULL
       ELSE jsonb_build_object('color', (ARRAY['red','blue','black','white','green'])[1 + pg_temp.h(g,9) % 5],
              'warranty_months', 12 * (1 + pg_temp.h(g,10) % 3), 'eco', g % 3 = 0,
              'specs', jsonb_build_object('rating', (pg_temp.h(g,11) % 50) / 10.0, 'tags', jsonb_build_array('a', 'b' || g % 5))) END,
  CASE WHEN g % 25 = 0 THEN repeat('A long product description that wraps over many lines. ' || E'\n', 300) ELSE 'Description of product ' || g END,
  CASE WHEN g % 30 = 0 THEN decode(repeat('89504e47', 200), 'hex') END,
  g % 7 <> 0,
  date '2018-01-01' + pg_temp.h(g,12) % 3000,
  CASE WHEN g % 40 = 0 THEN timestamptz '2025-06-01 12:00:00+05:30' END
FROM generate_series(1, 500) g;

-- ---------------------------------------------------------------- orders, items, payments
CREATE TABLE orders (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id      bigint NOT NULL REFERENCES customers (id) ON DELETE RESTRICT,
  status           order_status NOT NULL DEFAULT 'new',
  placed_at        timestamptz NOT NULL,
  shipped_at       timestamptz,
  total            numeric(14,2) NOT NULL DEFAULT 0,
  currency         char(3) NOT NULL DEFAULT 'USD',
  shipping_address jsonb,
  notes            text
);
COMMENT ON TABLE orders IS 'About 8,000 orders; total is the sum of order_items.';
CREATE INDEX orders_customer_idx ON orders (customer_id);
CREATE INDEX orders_placed_idx ON orders (placed_at);
CREATE INDEX orders_open_idx ON orders (status, placed_at) WHERE status IN ('new', 'paid');

INSERT INTO orders (customer_id, status, placed_at, shipped_at, currency, shipping_address, notes)
SELECT 1 + pg_temp.h(g,1) % 3000,
  (ARRAY['new','paid','shipped','delivered','delivered','delivered','cancelled','refunded'])[1 + pg_temp.h(g,2) % 8]::order_status,
  timestamptz '2025-01-01 00:00:00+00' + (pg_temp.h(g,3) % 700) * interval '1 day' + (pg_temp.h(g,4) % 86400) * interval '1 second',
  NULL,
  (ARRAY['USD','USD','EUR','GBP','INR','JPY'])[1 + pg_temp.h(g,5) % 6],
  CASE WHEN g % 10 = 0 THEN NULL ELSE jsonb_build_object('city', (ARRAY['Pune','Berlin','Osaka','Austin','Lyon'])[1 + pg_temp.h(g,6) % 5], 'zip', lpad((pg_temp.h(g,7) % 99999)::text, 5, '0'), 'gift', g % 9 = 0) END,
  CASE WHEN g % 6 = 0 THEN NULL WHEN g % 20 = 0 THEN '' WHEN g % 33 = 0 THEN 'Leave with the neighbour 🏠' END
FROM generate_series(1, 8000) g;
UPDATE orders SET shipped_at = placed_at + interval '2 days 3 hours' WHERE status IN ('shipped', 'delivered', 'refunded');

CREATE TABLE order_items (
  order_id    bigint NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
  line_no     smallint NOT NULL,
  product_id  integer NOT NULL REFERENCES products (id),
  quantity    integer NOT NULL CHECK (quantity > 0),
  unit_price  numeric(12,4) NOT NULL,
  discount    numeric(5,4) NOT NULL DEFAULT 0,
  line_total  numeric(14,2) GENERATED ALWAYS AS (round(quantity * unit_price * (1 - discount), 2)) STORED,
  PRIMARY KEY (order_id, line_no)
);
COMMENT ON TABLE order_items IS 'Composite primary key (order_id, line_no). About 20,000 rows.';
CREATE INDEX order_items_product_idx ON order_items (product_id);
INSERT INTO order_items (order_id, line_no, product_id, quantity, unit_price, discount)
SELECT o.id, n, p.id, 1 + pg_temp.h(o.id * 10 + n, 2) % 5, p.price,
       CASE WHEN pg_temp.h(o.id * 10 + n, 3) % 4 = 0 THEN 0.1 ELSE 0 END
FROM orders o
CROSS JOIN LATERAL generate_series(1, 1 + pg_temp.h(o.id, 20) % 5) n
JOIN products p ON p.id = 1 + pg_temp.h(o.id * 10 + n, 1) % 500;
UPDATE orders o SET total = s.t FROM (SELECT order_id, sum(line_total) t FROM order_items GROUP BY order_id) s WHERE s.order_id = o.id;

CREATE TABLE payments (
  id            uuid PRIMARY KEY,
  order_id      bigint NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
  method        payment_method NOT NULL,
  amount        numeric(14,2) NOT NULL,
  paid_at       timestamptz,
  provider_ref  text,
  raw_response  json
);
CREATE INDEX payments_order_idx ON payments (order_id);
INSERT INTO payments (id, order_id, method, amount, paid_at, provider_ref, raw_response)
SELECT md5('pay' || o.id)::uuid, o.id,
  (ARRAY['card','card','card','paypal','bank_transfer','voucher','crypto'])[1 + pg_temp.h(o.id,30) % 7]::payment_method,
  o.total, CASE WHEN o.status = 'new' THEN NULL ELSE o.placed_at + interval '5 minutes' END,
  CASE WHEN o.id % 8 = 0 THEN NULL ELSE 'ref_' || substr(md5(o.id::text), 1, 12) END,
  CASE WHEN o.id % 3 = 0 THEN json_build_object('ok', o.status <> 'cancelled', 'code', 200 + (o.id % 3), 'trace', json_build_array(1, 2.50, 'x', null)) END
FROM orders o WHERE o.status <> 'cancelled';

-- ---------------------------------------------------------------- audit log, trigger functions, triggers
CREATE TABLE audit_log (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  table_name  text NOT NULL,
  row_id      bigint NOT NULL,
  old_value   text,
  new_value   text,
  changed_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
COMMENT ON TABLE audit_log IS 'Filled by the trigger orders_audit_trg: change an order status and a row appears here.';

CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.updated_at := now(); RETURN NEW; END $$;
CREATE TRIGGER customers_touch BEFORE UPDATE ON customers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE FUNCTION audit_order_status() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status IS DISTINCT FROM OLD.status THEN
    INSERT INTO audit_log (table_name, row_id, old_value, new_value) VALUES ('orders', NEW.id, OLD.status::text, NEW.status::text);
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER orders_audit_trg AFTER UPDATE OF status ON orders FOR EACH ROW EXECUTE FUNCTION audit_order_status();

-- ---------------------------------------------------------------- view, materialized view, functions, procedure, sequence
CREATE VIEW order_summary AS
SELECT o.id AS order_id, c.id AS customer_id, c.full_name, c.country, o.status, o.placed_at, o.currency, o.total,
       count(i.line_no) AS lines, coalesce(sum(i.quantity), 0) AS units
FROM orders o JOIN customers c ON c.id = o.customer_id LEFT JOIN order_items i ON i.order_id = o.id
GROUP BY o.id, c.id;
COMMENT ON VIEW order_summary IS 'One row per order with customer name and line counts.';

CREATE MATERIALIZED VIEW mv_daily_revenue AS
SELECT date_trunc('day', placed_at AT TIME ZONE 'UTC')::date AS day, currency, count(*) AS orders, sum(total) AS revenue
FROM orders WHERE status NOT IN ('cancelled', 'refunded') GROUP BY 1, 2;
CREATE UNIQUE INDEX mv_daily_revenue_idx ON mv_daily_revenue (day, currency);

CREATE FUNCTION customer_total(p_customer bigint) RETURNS numeric LANGUAGE sql STABLE AS
$$ SELECT coalesce(sum(total), 0) FROM orders WHERE customer_id = p_customer AND status NOT IN ('cancelled', 'refunded') $$;
COMMENT ON FUNCTION customer_total(bigint) IS 'Sum of the customer''s orders without cancelled and refunded ones.';

CREATE FUNCTION top_customers(p_limit integer DEFAULT 10) RETURNS TABLE (customer_id bigint, full_name text, total numeric) LANGUAGE sql STABLE AS
$$ SELECT c.id, c.full_name, customer_total(c.id) AS t FROM customers c ORDER BY t DESC, c.id LIMIT p_limit $$;

CREATE PROCEDURE cancel_stale_orders(p_days integer) LANGUAGE plpgsql AS $$
BEGIN
  UPDATE orders SET status = 'cancelled' WHERE status = 'new' AND placed_at < now() - make_interval(days => p_days);
  RAISE NOTICE 'cancelled % stale orders', (SELECT count(*) FROM orders WHERE status = 'cancelled');
END $$;

CREATE FUNCTION slow_count(p_seconds double precision DEFAULT 10) RETURNS bigint LANGUAGE plpgsql AS $$
BEGIN PERFORM pg_sleep(p_seconds); RETURN (SELECT count(*) FROM orders); END $$;
COMMENT ON FUNCTION slow_count(double precision) IS 'Sleeps, then counts orders. Use it to test Cancel: SELECT shop.slow_count(30);';

CREATE SEQUENCE invoice_seq START 100000 INCREMENT 1;

-- ---------------------------------------------------------------- type zoo, nulls and text edge cases, time zones
CREATE TABLE type_zoo (
  id           integer PRIMARY KEY,
  note         text,
  i16          smallint, i32 integer, i64 bigint,
  n_exact      numeric(38,18), n_any numeric,
  f32          real, f64 double precision,
  money_amt    money,
  b            boolean,
  chr          char(5), vchr varchar(10), txt text,
  bytes        bytea,
  d            date, t time, ttz timetz, ts timestamp, tstz timestamptz, iv interval,
  uid          uuid, j json, jb jsonb, xmldoc xml,
  ip           inet, net cidr, mac macaddr,
  bits         bit(8), vbits varbit(16),
  i_arr        integer[], t_arr text[], nested_arr integer[][],
  rng_i        int4range, rng_ts tstzrange,
  pt           point, tsv tsvector
);
COMMENT ON TABLE type_zoo IS 'One row per interesting value for every common PostgreSQL type. Row 1 is the zero row, 2 and 3 the extremes, 4 all NULL.';
INSERT INTO type_zoo VALUES
 (1, 'ordinary values', 1, 1, 1, 1.5, 1.5, 1.5, 1.5, 12.34, true, 'ab', 'abc', 'text', '\x00ff10', '2026-12-02', '13:45:10.123456', '13:45:10+05:30',
  '2026-12-02 13:45:10.123456', '2026-12-02 13:45:10.123456+05:30', '1 year 2 mons 3 days 04:05:06', 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11',
  '{"a": [1, 2, {"b": null}]}', '{"a": [1, 2, {"b": null}]}', '<root><item id="1">x</item></root>',
  '192.168.1.10/24', '10.0.0.0/8', '08:00:2b:01:02:03', B'10100101', B'101', ARRAY[1,2,3], ARRAY['a','b c','d"e',NULL,''], ARRAY[[1,2],[3,4]],
  '[1,10)', '[2026-01-01 00:00+00,2026-12-31 00:00+00)', '(1.5,2.5)', to_tsvector('english', 'the quick brown fox')),
 (2, 'maximums', 32767, 2147483647, 9223372036854775807, 12345678901234567890.123456789012345678, 123456789012345678901234567890.1234567890123456789,
  3.4028235e38, 1.7976931348623157e308, 92233720368547758.07, false, 'zzzzz', 'zzzzzzzzzz', repeat('long ', 2000), '\xffffffffffffffff',
  '9999-12-31', '23:59:59.999999', '23:59:59.999999-12:00', '9999-12-31 23:59:59.999999', 'infinity', '178000000 years', 'ffffffff-ffff-ffff-ffff-ffffffffffff',
  '{}', '[]', '<a/>', '255.255.255.255', '255.255.255.255/32', 'ff:ff:ff:ff:ff:ff', B'11111111', B'1111111111111111',
  '{}', '{}', NULL, 'empty', '(-infinity,infinity)', '(0,0)', ''),
 (3, 'minimums', -32768, -2147483648, -9223372036854775808, -12345678901234567890.123456789012345678, -0.000000000000000000000000000001,
  1.17549435e-38, 5e-324, -92233720368547758.08, NULL, '', '', '', '\x', '0001-01-01', '00:00:00', '00:00:00+14:00', '0001-01-01 00:00:00', '-infinity',
  '-178000000 years', '00000000-0000-0000-0000-000000000000', 'null', '"just a string"', '<?xml version="1.0"?><x/>', '::1', '::/0', '00:00:00:00:00:00',
  B'00000000', B'', '{NULL}', '{"NULL"}', NULL, '[,]', '(,)', '(-1e10,1e10)', 'a')
;
INSERT INTO type_zoo (id, note) VALUES (4, 'all NULL');
INSERT INTO type_zoo (id, note, f32, f64) VALUES
 (5, 'floating special values', 'NaN', 'NaN'), (6, 'infinities', 'Infinity', '-Infinity'), (7, 'float rounding', 0.1, 0.1 + 0.2);

CREATE TABLE text_zoo (
  id    integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  label text NOT NULL,
  val   text
);
COMMENT ON TABLE text_zoo IS 'Strings that break naive UIs: NULL vs empty, quotes, newlines, unicode, emoji, right-to-left, control characters, huge values.';
INSERT INTO text_zoo (label, val) VALUES
 ('NULL', NULL), ('empty string', ''), ('one space', ' '), ('the word NULL', 'NULL'), ('the word null in lower case', 'null'), ('zero', '0'), ('false', 'false'),
 ('leading and trailing spaces', '   padded   '), ('newline', E'line one\nline two'), ('CRLF', E'a\r\nb'), ('tab', E'a\tb'), ('single quote', 'it''s'),
 ('double quote', 'say "hi"'), ('backslash', E'C:\\Users\\demo\\file.txt'), ('percent and underscore', '100%_sure'), ('SQL injection lookalike', $$'; DROP TABLE x; --$$),
 ('HTML', '<script>alert(1)</script> &amp; <b>bold</b>'), ('JSON in text', '{"a": 1, "b": [true, null]}'), ('CSV trap', 'a,"b",c' || E'\n' || '1,2,3'),
 ('emoji', '😀🎉🚀👨‍👩‍👧‍👦🏳️‍🌈'), ('emoji with skin tone', '👋🏽'), ('flags', '🇮🇳🇯🇵🇩🇪'), ('Hindi', 'नमस्ते दुनिया'), ('Japanese', 'こんにちは世界'), ('Chinese', '你好，世界'),
 ('Arabic (right to left)', 'مرحبا بالعالم'), ('Hebrew (right to left)', 'שלום עולם'), ('mixed direction', 'Order #42 من أحمد to שרה'), ('combining accents', 'e' || U&'\0301' || ' vs ' || U&'\00E9'),
 ('zero-width space', 'a' || U&'\200B' || 'b'), ('right-to-left override', 'abc' || U&'\202E' || 'def'), ('non-breaking space', 'a' || U&'\00A0' || 'b'), ('wide characters', 'ＡＢＣ１２３'),
 ('ESC and bell control characters', 'a' || chr(27) || '[31mred' || chr(7)), ('very long line, no spaces', repeat('abcdefghij', 5000)), ('100 KB of lines', (SELECT string_agg('line ' || g, E'\n') FROM generate_series(1, 15000) g)),
 ('1 MB text', repeat('0123456789abcdef', 65536));

CREATE TABLE tz_samples (
  id        integer PRIMARY KEY,
  label     text NOT NULL,
  tstz      timestamptz,
  ts        timestamp,
  tz_name   text
);
COMMENT ON TABLE tz_samples IS 'The same instant written in different offsets, DST edges and extremes. Compare how the grid shows tstz vs ts when the session time zone changes (SET TIME ZONE ...).';
INSERT INTO tz_samples VALUES
 (1, 'UTC midnight', '2026-03-29 00:00:00+00', '2026-03-29 00:00:00', 'UTC'),
 (2, 'India +05:30', '2026-03-29 05:30:00+05:30', '2026-03-29 05:30:00', 'Asia/Kolkata'),
 (3, 'Nepal +05:45', '2026-03-29 05:45:00+05:45', '2026-03-29 05:45:00', 'Asia/Kathmandu'),
 (4, 'New York -04:00 (DST)', '2026-03-28 20:00:00-04:00', '2026-03-28 20:00:00', 'America/New_York'),
 (5, 'last second before spring forward in Berlin', '2026-03-29 01:59:59+01', '2026-03-29 01:59:59', 'Europe/Berlin'),
 (6, 'first second after spring forward in Berlin', '2026-03-29 03:00:00+02', '2026-03-29 03:00:00', 'Europe/Berlin'),
 (7, 'ambiguous hour (fall back) first pass', '2026-10-25 02:30:00+02', '2026-10-25 02:30:00', 'Europe/Berlin'),
 (8, 'ambiguous hour (fall back) second pass', '2026-10-25 02:30:00+01', '2026-10-25 02:30:00', 'Europe/Berlin'),
 (9, 'microseconds', '2026-12-02 10:11:12.123456+00', '2026-12-02 10:11:12.123456', 'UTC'),
 (10, 'unix epoch', '1970-01-01 00:00:00+00', '1970-01-01 00:00:00', 'UTC'),
 (11, 'before 1900', '1850-06-15 12:00:00+00', '1850-06-15 12:00:00', 'UTC'),
 (12, 'year 9999', '9999-12-31 23:59:59+00', '9999-12-31 23:59:59', 'UTC'),
 (13, 'NULL', NULL, NULL, NULL);

-- ---------------------------------------------------------------- big_events: 1,000,000 rows for streaming and paging
CREATE TABLE big_events (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  occurred_at  timestamptz NOT NULL,
  user_id      integer NOT NULL,
  event_type   text NOT NULL,
  amount       numeric(12,2),
  payload      jsonb,
  ip           inet,
  note         text
);
COMMENT ON TABLE big_events IS '1,000,000 rows. Use it to test streaming, paging, scrolling, export and Cancel. No index except the primary key and event_type.';
INSERT INTO big_events (occurred_at, user_id, event_type, amount, payload, ip, note)
SELECT timestamptz '2025-01-01 00:00:00+00' + g * interval '30 seconds',
  1 + pg_temp.h(g,1) % 50000,
  (ARRAY['page_view','click','login','logout','purchase','refund','error','signup'])[1 + pg_temp.h(g,2) % 8],
  CASE WHEN g % 3 = 0 THEN NULL ELSE (pg_temp.h(g,3) % 1000000) / 100.0 END,
  jsonb_build_object('session', substr(md5(g::text), 1, 8), 'n', g % 100, 'ok', g % 9 <> 0),
  ('10.' || (pg_temp.h(g,4) % 256) || '.' || (pg_temp.h(g,5) % 256) || '.' || (pg_temp.h(g,6) % 254 + 1))::inet,
  CASE WHEN g % 10 = 0 THEN 'event number ' || g || ' 🙂' WHEN g % 10 = 1 THEN '' END
FROM generate_series(1, 1000000) g;
CREATE INDEX big_events_type_idx ON big_events (event_type);

-- ---------------------------------------------------------------- a second schema, so the tree has more than one
CREATE SCHEMA archive;
CREATE TABLE archive.orders_2019 (LIKE shop.orders INCLUDING DEFAULTS);
COMMENT ON SCHEMA archive IS 'Empty copy of orders to test several schemas in the tree.';
COMMENT ON SCHEMA shop IS 'The demo shop. Start with customers, orders, order_items and the order_summary view.';

-- ---------------------------------------------------------------- accounts: demo owns everything, demo_ro can only read
GRANT USAGE ON SCHEMA shop, archive TO demo_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA shop, archive TO demo_ro;
GRANT SELECT ON ALL SEQUENCES IN SCHEMA shop TO demo_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA shop GRANT SELECT ON TABLES TO demo_ro;
ALTER DATABASE demo SET search_path = shop, public;
ANALYZE customers, products, orders, order_items, payments, big_events, categories;
CREATE TABLE public._demo_meta (k text PRIMARY KEY, v text NOT NULL);
INSERT INTO public._demo_meta VALUES ('version', '1'), ('seeded_at', now()::text);
GRANT SELECT ON public._demo_meta TO demo_ro;
