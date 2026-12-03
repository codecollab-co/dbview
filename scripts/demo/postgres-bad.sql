-- DBView demo database "demo_bad" (PostgreSQL): deliberately awkward structure, bad data and slow queries.
-- Run by scripts/demo/seed.sh as role demo inside an empty database; throwaway.
SET client_min_messages = warning;
CREATE SCHEMA bad;
CREATE SCHEMA bad2;
SET search_path = bad, pg_temp;
COMMENT ON SCHEMA bad IS 'Everything here is wrong on purpose: no keys, orphan rows, odd names, huge cells, slow functions.';

-- no primary key, exact duplicate rows (editing needs a key: the UI must say so)
CREATE TABLE no_pk (name text, qty integer, created date);
INSERT INTO no_pk VALUES ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('pear', 2, '2026-01-02'), (NULL, NULL, NULL), (NULL, NULL, NULL);

-- child rows whose parent does not exist (the foreign key is NOT VALID, so PostgreSQL accepted them)
CREATE TABLE parents (id integer PRIMARY KEY, name text);
CREATE TABLE children (id integer PRIMARY KEY, parent_id integer, note text);
INSERT INTO parents VALUES (1, 'real parent'), (2, 'another parent');
INSERT INTO children VALUES (1, 1, 'fine'), (2, 2, 'fine'), (3, 99, 'orphan: parent 99 does not exist'), (4, 100, 'orphan'), (5, NULL, 'no parent at all');
ALTER TABLE children ADD CONSTRAINT children_parent_fk FOREIGN KEY (parent_id) REFERENCES parents (id) NOT VALID;
CREATE TABLE amounts (id integer PRIMARY KEY, amount numeric);
INSERT INTO amounts VALUES (1, 10), (2, -5), (3, 0);
ALTER TABLE amounts ADD CONSTRAINT amounts_positive CHECK (amount > 0) NOT VALID;
COMMENT ON TABLE amounts IS 'Rows 2 and 3 break the NOT VALID check constraint: any UPDATE of them fails.';

-- names that need quoting
CREATE TABLE "Order" ("select" integer PRIMARY KEY, "from" text, "CamelCase" text, "first name" text, "weird""quote" text, "ünïcödé" text, "emoji🙂" text);
INSERT INTO "Order" VALUES (1, 'a', 'b', 'c', 'd', 'e', 'f'), (2, NULL, NULL, NULL, NULL, NULL, NULL);
CREATE TABLE "table with spaces and UPPER" (id integer PRIMARY KEY, "Value" text);
INSERT INTO "table with spaces and UPPER" VALUES (1, 'x');
CREATE TABLE this_table_name_is_exactly_sixty_three_characters_long_abcdefgh (this_column_name_is_also_exactly_sixty_three_characters_long_ab integer);
INSERT INTO this_table_name_is_exactly_sixty_three_characters_long_abcdefgh VALUES (1);
CREATE TABLE users (id integer PRIMARY KEY, name text);
CREATE TABLE bad2.users (id integer PRIMARY KEY, name text, other_column text);
INSERT INTO users VALUES (1, 'bad.users');
INSERT INTO bad2.users VALUES (1, 'bad2.users', 'same table name in two schemas');

-- dates and numbers stored as text
CREATE TABLE dates_as_text (id integer PRIMARY KEY, d text, n text, flag text);
INSERT INTO dates_as_text VALUES (1, '2026-12-02', '10', 'true'), (2, '02/12/2026', '10.5', 'Y'), (3, '12/02/2026', '1,000.50', 'yes'), (4, '2026-02-30', 'abc', '1'),
  (5, 'not a date', '', ''), (6, '', NULL, NULL), (7, ' 2026-12-02 ', ' 7 ', 'TRUE'), (8, '0000-00-00', '1e3', 'f');

-- text problems: trailing spaces, mojibake, look-alike characters
CREATE TABLE messy_text (id integer PRIMARY KEY, label text, val text);
INSERT INTO messy_text VALUES
 (1, 'trailing spaces', 'Smith   '), (2, 'leading spaces', '   Smith'), (3, 'same name without spaces', 'Smith'),
 (4, 'mojibake (UTF-8 read as Latin-1)', 'JosÃ© GarcÃ­a â€“ cafÃ©'), (5, 'replacement character', 'bad ' || U&'\FFFD' || ' byte'),
 (6, 'Cyrillic look-alike of "Paypal"', U&'\0420\0430\0443\0440\0430l'), (7, 'Latin "Paypal"', 'Paypal'),
 (8, 'case variants', 'ISTANBUL'), (9, 'case variants', 'istanbul'), (10, 'case variants', 'İstanbul');

-- one cell of 5 MB and a column of 40 KB lines
CREATE TABLE huge_cell (id integer PRIMARY KEY, label text, body text, blob bytea);
INSERT INTO huge_cell VALUES
 (1, '5 MB single line', repeat('0123456789', 524288), NULL),
 (2, '2 MB binary', NULL, decode(repeat('00ff7f80', 524288), 'hex')),
 (3, '40000 lines', (SELECT string_agg('row ' || g || ' ' || repeat('x', 20), E'\n') FROM generate_series(1, 40000) g), NULL);

-- 250 columns
DO $$ BEGIN
  EXECUTE 'CREATE TABLE wide_table (id integer PRIMARY KEY, ' || (SELECT string_agg(format('col_%s text', lpad(g::text, 3, '0')), ', ') FROM generate_series(1, 250) g) || ')';
  EXECUTE 'INSERT INTO wide_table SELECT g, ' || (SELECT string_agg(format('''v'' || g || ''_%s''', g), ', ') FROM generate_series(1, 250) g) || ' FROM generate_series(1, 50) g';
END $$;
CREATE TABLE empty_table (id integer PRIMARY KEY, name text, created timestamptz DEFAULT now());
COMMENT ON TABLE empty_table IS 'Zero rows: the empty state of the grid.';
CREATE TABLE only_pk (id integer PRIMARY KEY);
INSERT INTO only_pk SELECT generate_series(1, 20);

-- partitioning, inheritance, unlogged
CREATE TABLE partitioned_log (id bigint GENERATED ALWAYS AS IDENTITY, logged_at date NOT NULL, msg text, PRIMARY KEY (id, logged_at)) PARTITION BY RANGE (logged_at);
CREATE TABLE partitioned_log_2026_01 PARTITION OF partitioned_log FOR VALUES FROM ('2026-01-01') TO ('2026-02-01');
CREATE TABLE partitioned_log_2026_02 PARTITION OF partitioned_log FOR VALUES FROM ('2026-02-01') TO ('2026-03-01');
CREATE TABLE partitioned_log_default PARTITION OF partitioned_log DEFAULT;
INSERT INTO partitioned_log (logged_at, msg) SELECT date '2026-01-01' + g % 90, 'message ' || g FROM generate_series(1, 3000) g;
CREATE TABLE inh_parent (id integer PRIMARY KEY, kind text);
CREATE TABLE inh_child (extra text) INHERITS (inh_parent);
INSERT INTO inh_child VALUES (1, 'child', 'extra');
CREATE UNLOGGED TABLE unlogged_cache (k text PRIMARY KEY, v text);
INSERT INTO unlogged_cache VALUES ('a', '1');

-- views and functions that fail
CREATE VIEW v_divide_by_zero AS SELECT g AS n, 100 / (g - 5) AS result FROM generate_series(1, 10) g;
COMMENT ON VIEW v_divide_by_zero IS 'SELECT * fails at row 5 (division by zero) after returning four rows: tests an error in the middle of a stream.';
CREATE FUNCTION always_fails() RETURNS integer LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'this function always fails' USING ERRCODE = 'P0001', HINT = 'This is a demo error with a hint and detail.', DETAIL = 'Detail line.'; END $$;
CREATE FUNCTION noisy(p_count integer DEFAULT 5) RETURNS integer LANGUAGE plpgsql AS $$ BEGIN
  FOR i IN 1..p_count LOOP RAISE NOTICE 'notice number %', i; END LOOP; RAISE WARNING 'a warning at the end'; RETURN p_count; END $$;

-- slow things, for Cancel, timeouts and the "long running" indicator
CREATE FUNCTION slow(p_seconds double precision DEFAULT 10) RETURNS double precision LANGUAGE sql AS $$ SELECT pg_sleep(p_seconds); SELECT p_seconds $$;
COMMENT ON FUNCTION slow(double precision) IS 'bad.slow(30) sleeps 30 seconds. Cancel it from the toolbar; the connection must stay usable.';
CREATE VIEW v_slow_5s AS SELECT 1 AS one FROM (SELECT pg_sleep(5)) s;
CREATE FUNCTION slow_rows(p_rows integer, p_ms_per_row integer DEFAULT 100) RETURNS TABLE (n integer) LANGUAGE plpgsql AS $$
BEGIN FOR i IN 1..p_rows LOOP PERFORM pg_sleep(p_ms_per_row / 1000.0); n := i; RETURN NEXT; END LOOP; END $$;
COMMENT ON FUNCTION slow_rows(integer, integer) IS 'Returns a row every p_ms_per_row ms, but PostgreSQL sends them only at the end. For a stream that trickles use SELECT g, pg_sleep(0.1) FROM generate_series(1,100) g in the select list.';

-- 300,000 rows with no index: a LIKE '%x%' or a join over it is genuinely slow
CREATE TABLE unindexed_events (id bigint, user_id integer, kind text, payload text, at timestamptz);
INSERT INTO unindexed_events SELECT g, g % 5000, (ARRAY['a','b','c','d'])[1 + g % 4], md5(g::text) || md5((g * 7)::text), timestamptz '2026-01-01' + g * interval '10 seconds' FROM generate_series(1, 300000) g;
COMMENT ON TABLE unindexed_events IS 'No primary key, no index. Try: SELECT count(*) FROM bad.unindexed_events a JOIN bad.unindexed_events b ON a.payload = b.payload;';

GRANT USAGE ON SCHEMA bad, bad2 TO demo_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA bad, bad2 TO demo_ro;
ALTER DATABASE demo_bad SET search_path = bad, public;
ANALYZE unindexed_events;
CREATE TABLE public._demo_meta (k text PRIMARY KEY, v text NOT NULL);
INSERT INTO public._demo_meta VALUES ('version', '1'), ('seeded_at', now()::text);
