-- DBView demo database "demo_bad" (Oracle Free): user DEMO_BAD in FREEPDB1. Deliberately awkward structure, bad data and slow queries.
-- Run by scripts/demo/seed.sh with sqlplus as SYSTEM; throwaway.
SET DEFINE OFF
SET SQLBLANKLINES ON
SET FEEDBACK OFF
SET ECHO OFF
WHENEVER SQLERROR EXIT FAILURE ROLLBACK

BEGIN
  FOR u IN (SELECT username FROM dba_users WHERE username = 'DEMO_BAD') LOOP
    FOR s IN (SELECT sid, serial# FROM v$session WHERE username = u.username) LOOP
      EXECUTE IMMEDIATE 'ALTER SYSTEM KILL SESSION ''' || s.sid || ',' || s.serial# || ''' IMMEDIATE';
    END LOOP;
    EXECUTE IMMEDIATE 'DROP USER ' || u.username || ' CASCADE';
  END LOOP;
END;
/
CREATE USER demo_bad IDENTIFIED BY "demo" QUOTA UNLIMITED ON users;
GRANT CREATE SESSION, CREATE TABLE, CREATE VIEW, CREATE SEQUENCE, CREATE PROCEDURE, CREATE TRIGGER, CREATE TYPE TO demo_bad;
CONNECT demo_bad/demo@//localhost/FREEPDB1

CREATE TABLE nums_tmp AS SELECT LEVEL AS n FROM dual CONNECT BY LEVEL <= 300000;
ALTER TABLE nums_tmp ADD PRIMARY KEY (n);

CREATE TABLE no_pk (name VARCHAR2(50), qty NUMBER, created DATE);
INSERT INTO no_pk VALUES ('apple', 1, DATE '2026-01-01');
INSERT INTO no_pk VALUES ('apple', 1, DATE '2026-01-01');
INSERT INTO no_pk VALUES ('apple', 1, DATE '2026-01-01');
INSERT INTO no_pk VALUES ('pear', 2, DATE '2026-01-02');
INSERT INTO no_pk VALUES (NULL, NULL, NULL);
INSERT INTO no_pk VALUES (NULL, NULL, NULL);
COMMENT ON TABLE no_pk IS 'No primary key and exact duplicate rows. Only ROWID tells them apart.';

CREATE TABLE parents (id NUMBER PRIMARY KEY, name VARCHAR2(50));
CREATE TABLE children (id NUMBER PRIMARY KEY, parent_id NUMBER, note VARCHAR2(100));
INSERT INTO parents VALUES (1, 'real parent');
INSERT INTO parents VALUES (2, 'another parent');
INSERT INTO children VALUES (1, 1, 'fine');
INSERT INTO children VALUES (2, 2, 'fine');
INSERT INTO children VALUES (3, 99, 'orphan: parent 99 does not exist');
INSERT INTO children VALUES (4, 100, 'orphan');
INSERT INTO children VALUES (5, NULL, 'no parent at all');
ALTER TABLE children ADD CONSTRAINT children_parent_fk FOREIGN KEY (parent_id) REFERENCES parents (id) ENABLE NOVALIDATE;
CREATE TABLE amounts (id NUMBER PRIMARY KEY, amount NUMBER(10,2));
INSERT INTO amounts VALUES (1, 10);
INSERT INTO amounts VALUES (2, -5);
INSERT INTO amounts VALUES (3, 0);
ALTER TABLE amounts ADD CONSTRAINT amounts_positive CHECK (amount > 0) ENABLE NOVALIDATE;
COMMENT ON TABLE amounts IS 'Rows 2 and 3 break the NOVALIDATE check constraint: any UPDATE of them fails.';

CREATE TABLE "Order" ("select" NUMBER PRIMARY KEY, "from" VARCHAR2(20), "CamelCase" VARCHAR2(20), "first name" VARCHAR2(20), "ünïcödé" VARCHAR2(20));
INSERT INTO "Order" VALUES (1, 'a', 'b', 'c', 'e');
INSERT INTO "Order" VALUES (2, NULL, NULL, NULL, NULL);
CREATE TABLE "table with spaces and lower" (id NUMBER PRIMARY KEY, "Value" VARCHAR2(20));
INSERT INTO "table with spaces and lower" VALUES (1, 'x');

CREATE TABLE dates_as_text (id NUMBER PRIMARY KEY, d VARCHAR2(30), n VARCHAR2(30), flag VARCHAR2(10));
INSERT INTO dates_as_text VALUES (1, '2026-12-02', '10', 'true');
INSERT INTO dates_as_text VALUES (2, '02/12/2026', '10.5', 'Y');
INSERT INTO dates_as_text VALUES (3, '12/02/2026', '1,000.50', 'yes');
INSERT INTO dates_as_text VALUES (4, '2026-02-30', 'abc', '1');
INSERT INTO dates_as_text VALUES (5, 'not a date', NULL, NULL);
INSERT INTO dates_as_text VALUES (6, ' 2026-12-02 ', ' 7 ', 'TRUE');
INSERT INTO dates_as_text VALUES (7, '0000-00-00', '1e3', 'f');

-- types the JDBC bridge has no plain mapping for
CREATE TABLE exotic_types (id NUMBER PRIMARY KEY, flag BOOLEAN, doc JSON, xml XMLTYPE, rid ROWID, iv INTERVAL DAY TO SECOND, bf BINARY_FLOAT, nested_raw RAW(2000), url URITYPE);
INSERT INTO exotic_types VALUES (1, TRUE, JSON('{"a": [1, 2, {"b": null}], "when": "2026-12-02"}'), XMLTYPE('<root><item id="1">x</item></root>'), NULL, INTERVAL '1 02:03:04' DAY TO SECOND, 1.5, HEXTORAW('CAFE'), NULL);
INSERT INTO exotic_types VALUES (2, FALSE, JSON('[]'), NULL, NULL, NULL, NULL, NULL, NULL);
INSERT INTO exotic_types VALUES (3, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
UPDATE exotic_types SET rid = ROWID WHERE id = 1;
COMMENT ON TABLE exotic_types IS 'BOOLEAN, native JSON, XMLTYPE, ROWID and more: the UI must show them as text and not fail the whole result.';

CREATE TABLE messy_text (id NUMBER PRIMARY KEY, label VARCHAR2(100), val VARCHAR2(100));
INSERT INTO messy_text VALUES (1, 'trailing spaces', 'Smith   ');
INSERT INTO messy_text VALUES (2, 'leading spaces', '   Smith');
INSERT INTO messy_text VALUES (3, 'same name without spaces', 'Smith');
INSERT INTO messy_text VALUES (4, 'mojibake (UTF-8 read as Latin-1)', 'JosÃ© GarcÃ­a â€“ cafÃ©');
INSERT INTO messy_text VALUES (5, 'replacement character', 'bad ' || UNISTR('\FFFD') || ' byte');
INSERT INTO messy_text VALUES (6, 'Cyrillic look-alike of "Paypal"', UNISTR('\0420\0430\0443\0440\0430') || 'l');
INSERT INTO messy_text VALUES (7, 'Latin "Paypal"', 'Paypal');
INSERT INTO messy_text VALUES (8, 'case variants', 'ISTANBUL');
INSERT INTO messy_text VALUES (9, 'case variants', 'istanbul');
INSERT INTO messy_text VALUES (10, 'empty string stored as NULL', '');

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
CREATE TABLE huge_cell (id NUMBER PRIMARY KEY, label VARCHAR2(50), body CLOB, blb BLOB);
INSERT INTO huge_cell VALUES (1, '5 MB single line', rep_clob('0123456789', 524288), NULL);
INSERT INTO huge_cell VALUES (2, '2 MB binary', NULL, rep_blob('00FF7F8000FF7F8000FF7F8000FF7F80', 131072));
DROP FUNCTION rep_clob;
DROP FUNCTION rep_blob;

DECLARE
  cols CLOB; vals CLOB;
BEGIN
  FOR i IN 1 .. 250 LOOP
    cols := cols || ', col_' || LPAD(i, 3, '0') || ' VARCHAR2(20)';
    vals := vals || ', ''v'' || n || ''_' || i || '''';
  END LOOP;
  EXECUTE IMMEDIATE 'CREATE TABLE wide_table (id NUMBER PRIMARY KEY' || cols || ')';
  EXECUTE IMMEDIATE 'INSERT INTO wide_table SELECT n' || vals || ' FROM nums_tmp WHERE n <= 50';
END;
/
CREATE TABLE empty_table (id NUMBER PRIMARY KEY, name VARCHAR2(50), created TIMESTAMP DEFAULT SYSTIMESTAMP);
COMMENT ON TABLE empty_table IS 'Zero rows: the empty state of the grid.';

-- invalid objects: they exist but do not compile
CREATE TABLE gone (id NUMBER);
CREATE VIEW v_broken AS SELECT id FROM gone;
DROP TABLE gone PURGE;
CREATE OR REPLACE PROCEDURE p_does_not_compile IS
BEGIN
  SELECT nothing INTO some_variable FROM table_that_does_not_exist;
END;
/
SHOW ERRORS PROCEDURE p_does_not_compile
CREATE OR REPLACE VIEW v_divide_by_zero AS SELECT n, 100 / (n - 5) AS result FROM nums_tmp WHERE n <= 10;
COMMENT ON TABLE v_divide_by_zero IS 'SELECT * fails at row 5 (division by zero).';

CREATE OR REPLACE FUNCTION always_fails RETURN NUMBER IS
BEGIN RAISE_APPLICATION_ERROR(-20001, 'this function always fails'); END;
/
CREATE OR REPLACE PROCEDURE noisy IS
BEGIN
  FOR i IN 1 .. 5 LOOP DBMS_OUTPUT.PUT_LINE('notice number ' || i); END LOOP;
END;
/
CREATE OR REPLACE FUNCTION slow(p_seconds NUMBER DEFAULT 10) RETURN NUMBER IS
BEGIN DBMS_SESSION.SLEEP(p_seconds); RETURN p_seconds; END;
/
COMMENT ON TABLE nums_tmp IS 'Helper numbers 1..300000 (kept: it is also a table with a single column and 300,000 rows).';

CREATE TABLE unindexed_events (id NUMBER, user_id NUMBER, kind VARCHAR2(5), payload VARCHAR2(70), at TIMESTAMP(0));
INSERT INTO unindexed_events SELECT n, MOD(n, 5000), DECODE(MOD(n, 4), 0, 'a', 1, 'b', 2, 'c', 'd'), LOWER(RAWTOHEX(STANDARD_HASH(TO_CHAR(n), 'MD5')) || RAWTOHEX(STANDARD_HASH(TO_CHAR(n * 7), 'MD5'))), TIMESTAMP '2026-01-01 00:00:00' + NUMTODSINTERVAL(n * 10, 'SECOND') FROM nums_tmp;
COMMENT ON TABLE unindexed_events IS 'No primary key, no index. Try: SELECT COUNT(*) FROM unindexed_events a JOIN unindexed_events b ON a.payload = b.payload;';

CREATE TABLE demo_meta (k VARCHAR2(40) PRIMARY KEY, v VARCHAR2(100) NOT NULL);
INSERT INTO demo_meta VALUES ('version', '1');
INSERT INTO demo_meta VALUES ('seeded_at', TO_CHAR(SYSTIMESTAMP, 'YYYY-MM-DD HH24:MI:SS'));
COMMIT;
BEGIN
  FOR t IN (SELECT table_name FROM user_tables) LOOP EXECUTE IMMEDIATE 'GRANT SELECT ON demo_bad."' || t.table_name || '" TO demo_ro'; END LOOP;
END;
/
EXIT
