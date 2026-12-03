-- DBView demo database "demo_bad" (MySQL 8): deliberately awkward structure, bad data and slow queries.
-- Run by scripts/demo/seed.sh as root; throwaway.
SET NAMES utf8mb4;
SET sql_log_bin = 0;
SET time_zone = '+00:00';
SET SESSION group_concat_max_len = 10000000;
SET SESSION sql_mode = '';   -- permissive on purpose: zero dates, invalid dates and truncation are accepted
CREATE USER IF NOT EXISTS 'demo'@'%' IDENTIFIED BY 'demo';
CREATE USER IF NOT EXISTS 'demo_ro'@'%' IDENTIFIED BY 'demo_ro';
DROP DATABASE IF EXISTS demo_bad;
CREATE DATABASE demo_bad CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
USE demo_bad;

CREATE TABLE _digits (d INT PRIMARY KEY);
INSERT INTO _digits VALUES (0),(1),(2),(3),(4),(5),(6),(7),(8),(9);
CREATE TABLE _nums (n INT PRIMARY KEY);
INSERT INTO _nums SELECT 1 + a.d + 10*b.d + 100*c.d + 1000*d.d + 10000*e.d FROM _digits a, _digits b, _digits c, _digits d, _digits e;

-- no primary key, exact duplicate rows
CREATE TABLE no_pk (name VARCHAR(50), qty INT, created DATE);
INSERT INTO no_pk VALUES ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('pear', 2, '2026-01-02'), (NULL, NULL, NULL), (NULL, NULL, NULL);

-- orphan rows behind a real foreign key (foreign_key_checks was off while loading)
CREATE TABLE parents (id INT PRIMARY KEY, name VARCHAR(50));
CREATE TABLE children (id INT PRIMARY KEY, parent_id INT, note VARCHAR(100), CONSTRAINT children_parent_fk FOREIGN KEY (parent_id) REFERENCES parents (id));
INSERT INTO parents VALUES (1, 'real parent'), (2, 'another parent');
SET foreign_key_checks = 0;
INSERT INTO children VALUES (1, 1, 'fine'), (2, 2, 'fine'), (3, 99, 'orphan: parent 99 does not exist'), (4, 100, 'orphan'), (5, NULL, 'no parent at all');
SET foreign_key_checks = 1;

-- zero and impossible dates: the driver must not crash on them
CREATE TABLE zero_dates (id INT PRIMARY KEY, d DATE, dt DATETIME, ts TIMESTAMP NULL, note VARCHAR(100));
INSERT INTO zero_dates VALUES
 (1, '2026-12-02', '2026-12-02 10:00:00', '2026-12-02 10:00:00', 'normal'),
 (2, '0000-00-00', '0000-00-00 00:00:00', '0000-00-00 00:00:00', 'zero date'),
 (3, '2026-00-00', '2026-00-00 00:00:00', NULL, 'zero month and day'),
 (4, '2026-02-30', '2026-02-30 25:61:61', NULL, 'impossible date (stored as zero or cut)'),
 (5, NULL, NULL, NULL, 'NULL');

-- quoting
CREATE TABLE `Order` (`select` INT PRIMARY KEY, `from` VARCHAR(20), `CamelCase` VARCHAR(20), `first name` VARCHAR(20), `back``tick` VARCHAR(20), `ünïcödé` VARCHAR(20), `emoji🙂` VARCHAR(20));
INSERT INTO `Order` VALUES (1, 'a', 'b', 'c', 'd', 'e', 'f'), (2, NULL, NULL, NULL, NULL, NULL, NULL);
CREATE TABLE `table with spaces and UPPER` (id INT PRIMARY KEY, `Value` VARCHAR(20));
INSERT INTO `table with spaces and UPPER` VALUES (1, 'x');
CREATE TABLE this_table_name_is_exactly_sixty_four_characters_long_abcdefghij (this_column_name_is_also_exactly_sixty_four_characters_long_abcd INT);
INSERT INTO this_table_name_is_exactly_sixty_four_characters_long_abcdefghij VALUES (1);

-- dates and numbers stored as text
CREATE TABLE dates_as_text (id INT PRIMARY KEY, d VARCHAR(30), n VARCHAR(30), flag VARCHAR(10));
INSERT INTO dates_as_text VALUES (1, '2026-12-02', '10', 'true'), (2, '02/12/2026', '10.5', 'Y'), (3, '12/02/2026', '1,000.50', 'yes'), (4, '2026-02-30', 'abc', '1'),
  (5, 'not a date', '', ''), (6, '', NULL, NULL), (7, ' 2026-12-02 ', ' 7 ', 'TRUE'), (8, '0000-00-00', '1e3', 'f');

-- text problems: a latin1 table, mojibake, trailing spaces (PAD SPACE collations compare them equal), look-alikes
CREATE TABLE latin1_table (id INT PRIMARY KEY, val VARCHAR(100)) CHARACTER SET latin1 COLLATE latin1_swedish_ci COMMENT 'latin1: emoji and CJK cannot be stored here.';
INSERT INTO latin1_table VALUES (1, 'café'), (2, 'plain'), (3, 'emoji ? (lost on insert)');
CREATE TABLE messy_text (id INT PRIMARY KEY, label VARCHAR(100), val VARCHAR(100));
INSERT INTO messy_text VALUES
 (1, 'trailing spaces', 'Smith   '), (2, 'leading spaces', '   Smith'), (3, 'same name without spaces', 'Smith'),
 (4, 'mojibake (UTF-8 read as Latin-1)', 'JosÃ© GarcÃ­a â€“ cafÃ©'), (5, 'replacement character', CONCAT('bad ', CONVERT(UNHEX('EFBFBD') USING utf8mb4), ' byte')),
 (6, 'Cyrillic look-alike of "Paypal"', CONCAT(CONVERT(UNHEX('D0A0D0B0D183D180D0B0') USING utf8mb4), 'l')), (7, 'Latin "Paypal"', 'Paypal'),
 (8, 'case variants', 'ISTANBUL'), (9, 'case variants', 'istanbul'), (10, 'case variants', 'İstanbul');

-- huge cells
CREATE TABLE huge_cell (id INT PRIMARY KEY, label VARCHAR(50), body LONGTEXT, blb LONGBLOB);
INSERT INTO huge_cell VALUES
 (1, '5 MB single line', REPEAT('0123456789', 524288), NULL),
 (2, '2 MB binary', NULL, UNHEX(REPEAT('00ff7f80', 524288))),
 (3, '20000 lines', (SELECT GROUP_CONCAT(CONCAT('row ', n, ' ', REPEAT('x', 20)) ORDER BY n SEPARATOR '\n') FROM _nums WHERE n <= 20000), NULL);

-- 200 columns (InnoDB rejects 250 wide ones)
SET @cols = (SELECT GROUP_CONCAT(CONCAT('col_', LPAD(n, 3, '0'), ' VARCHAR(8)') SEPARATOR ', ') FROM _nums WHERE n <= 200);
SET @sql = CONCAT('CREATE TABLE wide_table (id INT PRIMARY KEY, ', @cols, ')');
PREPARE s FROM @sql; EXECUTE s; DEALLOCATE PREPARE s;
SET @vals = (SELECT GROUP_CONCAT(CONCAT('CONCAT(''v'', n, ''_', n, ''')') SEPARATOR ', ') FROM _nums WHERE n <= 200);
SET @sql = CONCAT('INSERT INTO wide_table SELECT n, ', @vals, ' FROM _nums WHERE n <= 50');
PREPARE s FROM @sql; EXECUTE s; DEALLOCATE PREPARE s;
CREATE TABLE empty_table (id INT PRIMARY KEY, name VARCHAR(50), created TIMESTAMP DEFAULT CURRENT_TIMESTAMP) COMMENT 'Zero rows: the empty state of the grid.';
CREATE TABLE only_pk (id INT PRIMARY KEY);
INSERT INTO only_pk SELECT n FROM _nums WHERE n <= 20;

-- storage and structure oddities
CREATE TABLE myisam_table (id INT PRIMARY KEY, v VARCHAR(20)) ENGINE = MyISAM COMMENT 'MyISAM: no transactions, no foreign keys.';
INSERT INTO myisam_table VALUES (1, 'a'), (2, 'b');
CREATE TABLE partitioned_log (id BIGINT NOT NULL AUTO_INCREMENT, logged_at DATE NOT NULL, msg VARCHAR(50), PRIMARY KEY (id, logged_at))
  PARTITION BY RANGE COLUMNS (logged_at) (PARTITION p2026_01 VALUES LESS THAN ('2026-02-01'), PARTITION p2026_02 VALUES LESS THAN ('2026-03-01'), PARTITION pmax VALUES LESS THAN (MAXVALUE));
INSERT INTO partitioned_log (logged_at, msg) SELECT DATE_ADD('2026-01-01', INTERVAL n % 90 DAY), CONCAT('message ', n) FROM _nums WHERE n <= 3000;
CREATE TABLE hidden_and_virtual (id INT PRIMARY KEY, a INT, b INT, a_plus_b INT AS (a + b) VIRTUAL, secret INT INVISIBLE DEFAULT 42);
INSERT INTO hidden_and_virtual (id, a, b) VALUES (1, 1, 2), (2, 10, 20);
CREATE TABLE big_autoinc (id BIGINT AUTO_INCREMENT PRIMARY KEY, v VARCHAR(10)) AUTO_INCREMENT = 9007199254740990;
INSERT INTO big_autoinc (v) VALUES ('a'), ('b'), ('c'), ('d');
CREATE TABLE duplicate_indexes (id INT PRIMARY KEY, a INT, b INT, KEY a1 (a), KEY a2 (a), KEY ab (a, b));

-- routines that fail, warn or sleep
DELIMITER //
CREATE FUNCTION always_fails() RETURNS INT NO SQL
BEGIN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'this function always fails'; RETURN 1; END//
CREATE PROCEDURE noisy()
BEGIN
  SELECT 'first result set' AS msg;
  SELECT CAST('abc' AS SIGNED) AS warns_here;
  SELECT 'third result set' AS msg, 3 AS n;
END//
CREATE FUNCTION slow_value(p_seconds INT) RETURNS INT NO SQL
BEGIN DO SLEEP(p_seconds); RETURN p_seconds; END//
CREATE PROCEDURE slow_rows(IN p_rows INT)
BEGIN
  DECLARE i INT DEFAULT 1;
  WHILE i <= p_rows DO SELECT i AS n, SLEEP(0.2) AS slept; SET i = i + 1; END WHILE;
END//
DELIMITER ;
CREATE VIEW v_slow_5s AS SELECT 1 AS one WHERE SLEEP(5) = 0;

-- 300,000 rows with no index
CREATE TABLE unindexed_events (id BIGINT, user_id INT, kind VARCHAR(5), payload VARCHAR(70), at DATETIME);
INSERT INTO unindexed_events SELECT a.n + 100000 * b.d, (a.n + 100000 * b.d) % 5000, ELT(1 + n % 4, 'a','b','c','d'), CONCAT(MD5(a.n + 100000 * b.d), MD5((a.n + 100000 * b.d) * 7)), TIMESTAMPADD(SECOND, a.n * 10, '2026-01-01')
  FROM _nums a JOIN _digits b ON b.d < 3;
ALTER TABLE unindexed_events COMMENT = 'No primary key, no index. Try: SELECT COUNT(*) FROM unindexed_events a JOIN unindexed_events b ON a.payload = b.payload;';

DROP TABLE _nums;
DROP TABLE _digits;
CREATE TABLE _demo_meta (k VARCHAR(40) PRIMARY KEY, v VARCHAR(100) NOT NULL);
INSERT INTO _demo_meta VALUES ('version', '1'), ('seeded_at', NOW());
GRANT ALL PRIVILEGES ON demo_bad.* TO 'demo'@'%';
GRANT SELECT, SHOW VIEW ON demo_bad.* TO 'demo_ro'@'%';
