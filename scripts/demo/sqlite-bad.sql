-- DBView demo database for SQLite: .dbview-demo/bad.db. Deliberately awkward structure, bad data and slow queries.
-- Run by scripts/demo/seed.sh inside .dbview-demo with a new empty file.
PRAGMA foreign_keys = OFF;
CREATE TABLE _readme (object TEXT PRIMARY KEY, what TEXT NOT NULL);

CREATE TABLE no_pk (name TEXT, qty INTEGER, created DATE);
INSERT INTO no_pk VALUES ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('apple', 1, '2026-01-01'), ('pear', 2, '2026-01-02'), (NULL, NULL, NULL), (NULL, NULL, NULL);
INSERT INTO _readme VALUES ('no_pk', 'No primary key and exact duplicate rows. Only the hidden rowid tells them apart.');

CREATE TABLE parents (id INTEGER PRIMARY KEY, name TEXT);
CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parents (id), note TEXT);
INSERT INTO parents VALUES (1, 'real parent'), (2, 'another parent');
INSERT INTO children VALUES (1, 1, 'fine'), (2, 2, 'fine'), (3, 99, 'orphan: parent 99 does not exist'), (4, 100, 'orphan'), (5, NULL, 'no parent at all');
INSERT INTO _readme VALUES ('children', 'Rows 3 and 4 are orphans; PRAGMA foreign_key_check lists them.');
CREATE TABLE points_nowhere (id INTEGER PRIMARY KEY, ghost_id INTEGER REFERENCES table_that_does_not_exist (id));
INSERT INTO _readme VALUES ('points_nowhere', 'Foreign key to a table that does not exist.');

CREATE VIEW v_broken AS SELECT * FROM table_that_does_not_exist;
INSERT INTO _readme VALUES ('v_broken', 'A view over a missing table: SELECT fails with "no such table", and the tree must still load.');
CREATE VIEW v_divide_by_zero AS WITH RECURSIVE n(g) AS (SELECT 1 UNION ALL SELECT g + 1 FROM n WHERE g < 10) SELECT g, 100 / (g - 5) AS result FROM n;
INSERT INTO _readme VALUES ('v_divide_by_zero', 'SQLite returns NULL for division by zero: row 5 has result NULL, not an error.');

CREATE TABLE "Order" ("select" INTEGER PRIMARY KEY, "from" TEXT, "CamelCase" TEXT, "first name" TEXT, "weird""quote" TEXT, "ünïcödé" TEXT, "emoji🙂" TEXT);
INSERT INTO "Order" VALUES (1, 'a', 'b', 'c', 'd', 'e', 'f'), (2, NULL, NULL, NULL, NULL, NULL, NULL);
CREATE TABLE "table with spaces and UPPER" (id INTEGER PRIMARY KEY, "Value" TEXT);
INSERT INTO "table with spaces and UPPER" VALUES (1, 'x');

CREATE TABLE dates_as_text (id INTEGER PRIMARY KEY, d TEXT, n TEXT, flag TEXT);
INSERT INTO dates_as_text VALUES (1, '2026-12-02', '10', 'true'), (2, '02/12/2026', '10.5', 'Y'), (3, '12/02/2026', '1,000.50', 'yes'), (4, '2026-02-30', 'abc', '1'),
  (5, 'not a date', '', ''), (6, '', NULL, NULL), (7, ' 2026-12-02 ', ' 7 ', 'TRUE'), (8, '0000-00-00', '1e3', 'f');

CREATE TABLE mixed_types (id INTEGER PRIMARY KEY, as_int INTEGER, as_text TEXT, as_decimal DECIMAL(10,2), as_date DATE, as_fluffy FLUFFY);
INSERT INTO mixed_types VALUES (1, 1, 'a', 1.50, '2026-12-02', 'any type name works'), (2, '2', 2, '3.25', 20261202, 2.5), (3, 'three', x'33', 'abc', 'yesterday', NULL),
  (4, 9007199254740993, 9007199254740993, 9007199254740993, 9007199254740993, x'00');
INSERT INTO _readme VALUES ('mixed_types', 'Column types are hints only: text in an INTEGER column, a number in a date column, a type called FLUFFY.');
CREATE TABLE text_key (code TEXT PRIMARY KEY, v TEXT);
INSERT INTO text_key VALUES (NULL, 'null key 1'), (NULL, 'null key 2'), ('a', 'a');
INSERT INTO _readme VALUES ('text_key', 'A non-integer PRIMARY KEY may hold several NULLs in SQLite (a historic quirk).');

CREATE TABLE messy_text (id INTEGER PRIMARY KEY, label TEXT, val TEXT);
INSERT INTO messy_text VALUES
 (1, 'trailing spaces', 'Smith   '), (2, 'leading spaces', '   Smith'), (3, 'same name without spaces', 'Smith'),
 (4, 'mojibake (UTF-8 read as Latin-1)', 'JosÃ© GarcÃ­a â€“ cafÃ©'), (5, 'replacement character', 'bad ' || char(65533) || ' byte'),
 (6, 'Cyrillic look-alike of "Paypal"', char(1056, 1072, 1091, 1088, 1072) || 'l'), (7, 'Latin "Paypal"', 'Paypal'),
 (8, 'case variants', 'ISTANBUL'), (9, 'case variants', 'istanbul'), (10, 'case variants', 'İstanbul'),
 (11, 'invalid UTF-8 bytes stored as text', CAST(x'C328A0A1E28228' AS TEXT)), (12, 'a blob in a text column', x'89504e47');

CREATE TABLE huge_cell (id INTEGER PRIMARY KEY, label TEXT, body TEXT, blb BLOB);
INSERT INTO huge_cell VALUES
 (1, '2.6 MB single line', replace(hex(zeroblob(262144)), '00', '0123456789'), NULL),
 (2, '2 MB binary', NULL, unhex(replace(hex(zeroblob(524288)), '00', '00ff7f80'))),
 (3, '20000 lines', (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 20000) SELECT group_concat('row ' || i || ' xxxxxxxxxxxxxxxxxxxx', char(10)) FROM n), NULL);

CREATE TABLE empty_table (id INTEGER PRIMARY KEY, name TEXT, created DATETIME DEFAULT CURRENT_TIMESTAMP);
INSERT INTO _readme VALUES ('empty_table', 'Zero rows: the empty state of the grid.');
CREATE TABLE only_pk (id INTEGER PRIMARY KEY);
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 20) INSERT INTO only_pk SELECT i FROM n;
CREATE TABLE duplicate_indexes (id INTEGER PRIMARY KEY, a INTEGER, b INTEGER);
CREATE INDEX di_a1 ON duplicate_indexes (a);
CREATE INDEX di_a2 ON duplicate_indexes (a);
CREATE INDEX di_ab ON duplicate_indexes (a, b);

-- 250 columns
CREATE TABLE wide_table (id INTEGER PRIMARY KEY,
  col_001 TEXT,
  col_002 TEXT,
  col_003 TEXT,
  col_004 TEXT,
  col_005 TEXT,
  col_006 TEXT,
  col_007 TEXT,
  col_008 TEXT,
  col_009 TEXT,
  col_010 TEXT,
  col_011 TEXT,
  col_012 TEXT,
  col_013 TEXT,
  col_014 TEXT,
  col_015 TEXT,
  col_016 TEXT,
  col_017 TEXT,
  col_018 TEXT,
  col_019 TEXT,
  col_020 TEXT,
  col_021 TEXT,
  col_022 TEXT,
  col_023 TEXT,
  col_024 TEXT,
  col_025 TEXT,
  col_026 TEXT,
  col_027 TEXT,
  col_028 TEXT,
  col_029 TEXT,
  col_030 TEXT,
  col_031 TEXT,
  col_032 TEXT,
  col_033 TEXT,
  col_034 TEXT,
  col_035 TEXT,
  col_036 TEXT,
  col_037 TEXT,
  col_038 TEXT,
  col_039 TEXT,
  col_040 TEXT,
  col_041 TEXT,
  col_042 TEXT,
  col_043 TEXT,
  col_044 TEXT,
  col_045 TEXT,
  col_046 TEXT,
  col_047 TEXT,
  col_048 TEXT,
  col_049 TEXT,
  col_050 TEXT,
  col_051 TEXT,
  col_052 TEXT,
  col_053 TEXT,
  col_054 TEXT,
  col_055 TEXT,
  col_056 TEXT,
  col_057 TEXT,
  col_058 TEXT,
  col_059 TEXT,
  col_060 TEXT,
  col_061 TEXT,
  col_062 TEXT,
  col_063 TEXT,
  col_064 TEXT,
  col_065 TEXT,
  col_066 TEXT,
  col_067 TEXT,
  col_068 TEXT,
  col_069 TEXT,
  col_070 TEXT,
  col_071 TEXT,
  col_072 TEXT,
  col_073 TEXT,
  col_074 TEXT,
  col_075 TEXT,
  col_076 TEXT,
  col_077 TEXT,
  col_078 TEXT,
  col_079 TEXT,
  col_080 TEXT,
  col_081 TEXT,
  col_082 TEXT,
  col_083 TEXT,
  col_084 TEXT,
  col_085 TEXT,
  col_086 TEXT,
  col_087 TEXT,
  col_088 TEXT,
  col_089 TEXT,
  col_090 TEXT,
  col_091 TEXT,
  col_092 TEXT,
  col_093 TEXT,
  col_094 TEXT,
  col_095 TEXT,
  col_096 TEXT,
  col_097 TEXT,
  col_098 TEXT,
  col_099 TEXT,
  col_100 TEXT,
  col_101 TEXT,
  col_102 TEXT,
  col_103 TEXT,
  col_104 TEXT,
  col_105 TEXT,
  col_106 TEXT,
  col_107 TEXT,
  col_108 TEXT,
  col_109 TEXT,
  col_110 TEXT,
  col_111 TEXT,
  col_112 TEXT,
  col_113 TEXT,
  col_114 TEXT,
  col_115 TEXT,
  col_116 TEXT,
  col_117 TEXT,
  col_118 TEXT,
  col_119 TEXT,
  col_120 TEXT,
  col_121 TEXT,
  col_122 TEXT,
  col_123 TEXT,
  col_124 TEXT,
  col_125 TEXT,
  col_126 TEXT,
  col_127 TEXT,
  col_128 TEXT,
  col_129 TEXT,
  col_130 TEXT,
  col_131 TEXT,
  col_132 TEXT,
  col_133 TEXT,
  col_134 TEXT,
  col_135 TEXT,
  col_136 TEXT,
  col_137 TEXT,
  col_138 TEXT,
  col_139 TEXT,
  col_140 TEXT,
  col_141 TEXT,
  col_142 TEXT,
  col_143 TEXT,
  col_144 TEXT,
  col_145 TEXT,
  col_146 TEXT,
  col_147 TEXT,
  col_148 TEXT,
  col_149 TEXT,
  col_150 TEXT,
  col_151 TEXT,
  col_152 TEXT,
  col_153 TEXT,
  col_154 TEXT,
  col_155 TEXT,
  col_156 TEXT,
  col_157 TEXT,
  col_158 TEXT,
  col_159 TEXT,
  col_160 TEXT,
  col_161 TEXT,
  col_162 TEXT,
  col_163 TEXT,
  col_164 TEXT,
  col_165 TEXT,
  col_166 TEXT,
  col_167 TEXT,
  col_168 TEXT,
  col_169 TEXT,
  col_170 TEXT,
  col_171 TEXT,
  col_172 TEXT,
  col_173 TEXT,
  col_174 TEXT,
  col_175 TEXT,
  col_176 TEXT,
  col_177 TEXT,
  col_178 TEXT,
  col_179 TEXT,
  col_180 TEXT,
  col_181 TEXT,
  col_182 TEXT,
  col_183 TEXT,
  col_184 TEXT,
  col_185 TEXT,
  col_186 TEXT,
  col_187 TEXT,
  col_188 TEXT,
  col_189 TEXT,
  col_190 TEXT,
  col_191 TEXT,
  col_192 TEXT,
  col_193 TEXT,
  col_194 TEXT,
  col_195 TEXT,
  col_196 TEXT,
  col_197 TEXT,
  col_198 TEXT,
  col_199 TEXT,
  col_200 TEXT,
  col_201 TEXT,
  col_202 TEXT,
  col_203 TEXT,
  col_204 TEXT,
  col_205 TEXT,
  col_206 TEXT,
  col_207 TEXT,
  col_208 TEXT,
  col_209 TEXT,
  col_210 TEXT,
  col_211 TEXT,
  col_212 TEXT,
  col_213 TEXT,
  col_214 TEXT,
  col_215 TEXT,
  col_216 TEXT,
  col_217 TEXT,
  col_218 TEXT,
  col_219 TEXT,
  col_220 TEXT,
  col_221 TEXT,
  col_222 TEXT,
  col_223 TEXT,
  col_224 TEXT,
  col_225 TEXT,
  col_226 TEXT,
  col_227 TEXT,
  col_228 TEXT,
  col_229 TEXT,
  col_230 TEXT,
  col_231 TEXT,
  col_232 TEXT,
  col_233 TEXT,
  col_234 TEXT,
  col_235 TEXT,
  col_236 TEXT,
  col_237 TEXT,
  col_238 TEXT,
  col_239 TEXT,
  col_240 TEXT,
  col_241 TEXT,
  col_242 TEXT,
  col_243 TEXT,
  col_244 TEXT,
  col_245 TEXT,
  col_246 TEXT,
  col_247 TEXT,
  col_248 TEXT,
  col_249 TEXT,
  col_250 TEXT
);
INSERT INTO wide_table SELECT i, 'v' || i || '_1', 'v' || i || '_2', 'v' || i || '_3', 'v' || i || '_4', 'v' || i || '_5', 'v' || i || '_6', 'v' || i || '_7', 'v' || i || '_8', 'v' || i || '_9', 'v' || i || '_10', 'v' || i || '_11', 'v' || i || '_12', 'v' || i || '_13', 'v' || i || '_14', 'v' || i || '_15', 'v' || i || '_16', 'v' || i || '_17', 'v' || i || '_18', 'v' || i || '_19', 'v' || i || '_20', 'v' || i || '_21', 'v' || i || '_22', 'v' || i || '_23', 'v' || i || '_24', 'v' || i || '_25', 'v' || i || '_26', 'v' || i || '_27', 'v' || i || '_28', 'v' || i || '_29', 'v' || i || '_30', 'v' || i || '_31', 'v' || i || '_32', 'v' || i || '_33', 'v' || i || '_34', 'v' || i || '_35', 'v' || i || '_36', 'v' || i || '_37', 'v' || i || '_38', 'v' || i || '_39', 'v' || i || '_40', 'v' || i || '_41', 'v' || i || '_42', 'v' || i || '_43', 'v' || i || '_44', 'v' || i || '_45', 'v' || i || '_46', 'v' || i || '_47', 'v' || i || '_48', 'v' || i || '_49', 'v' || i || '_50', 'v' || i || '_51', 'v' || i || '_52', 'v' || i || '_53', 'v' || i || '_54', 'v' || i || '_55', 'v' || i || '_56', 'v' || i || '_57', 'v' || i || '_58', 'v' || i || '_59', 'v' || i || '_60', 'v' || i || '_61', 'v' || i || '_62', 'v' || i || '_63', 'v' || i || '_64', 'v' || i || '_65', 'v' || i || '_66', 'v' || i || '_67', 'v' || i || '_68', 'v' || i || '_69', 'v' || i || '_70', 'v' || i || '_71', 'v' || i || '_72', 'v' || i || '_73', 'v' || i || '_74', 'v' || i || '_75', 'v' || i || '_76', 'v' || i || '_77', 'v' || i || '_78', 'v' || i || '_79', 'v' || i || '_80', 'v' || i || '_81', 'v' || i || '_82', 'v' || i || '_83', 'v' || i || '_84', 'v' || i || '_85', 'v' || i || '_86', 'v' || i || '_87', 'v' || i || '_88', 'v' || i || '_89', 'v' || i || '_90', 'v' || i || '_91', 'v' || i || '_92', 'v' || i || '_93', 'v' || i || '_94', 'v' || i || '_95', 'v' || i || '_96', 'v' || i || '_97', 'v' || i || '_98', 'v' || i || '_99', 'v' || i || '_100', 'v' || i || '_101', 'v' || i || '_102', 'v' || i || '_103', 'v' || i || '_104', 'v' || i || '_105', 'v' || i || '_106', 'v' || i || '_107', 'v' || i || '_108', 'v' || i || '_109', 'v' || i || '_110', 'v' || i || '_111', 'v' || i || '_112', 'v' || i || '_113', 'v' || i || '_114', 'v' || i || '_115', 'v' || i || '_116', 'v' || i || '_117', 'v' || i || '_118', 'v' || i || '_119', 'v' || i || '_120', 'v' || i || '_121', 'v' || i || '_122', 'v' || i || '_123', 'v' || i || '_124', 'v' || i || '_125', 'v' || i || '_126', 'v' || i || '_127', 'v' || i || '_128', 'v' || i || '_129', 'v' || i || '_130', 'v' || i || '_131', 'v' || i || '_132', 'v' || i || '_133', 'v' || i || '_134', 'v' || i || '_135', 'v' || i || '_136', 'v' || i || '_137', 'v' || i || '_138', 'v' || i || '_139', 'v' || i || '_140', 'v' || i || '_141', 'v' || i || '_142', 'v' || i || '_143', 'v' || i || '_144', 'v' || i || '_145', 'v' || i || '_146', 'v' || i || '_147', 'v' || i || '_148', 'v' || i || '_149', 'v' || i || '_150', 'v' || i || '_151', 'v' || i || '_152', 'v' || i || '_153', 'v' || i || '_154', 'v' || i || '_155', 'v' || i || '_156', 'v' || i || '_157', 'v' || i || '_158', 'v' || i || '_159', 'v' || i || '_160', 'v' || i || '_161', 'v' || i || '_162', 'v' || i || '_163', 'v' || i || '_164', 'v' || i || '_165', 'v' || i || '_166', 'v' || i || '_167', 'v' || i || '_168', 'v' || i || '_169', 'v' || i || '_170', 'v' || i || '_171', 'v' || i || '_172', 'v' || i || '_173', 'v' || i || '_174', 'v' || i || '_175', 'v' || i || '_176', 'v' || i || '_177', 'v' || i || '_178', 'v' || i || '_179', 'v' || i || '_180', 'v' || i || '_181', 'v' || i || '_182', 'v' || i || '_183', 'v' || i || '_184', 'v' || i || '_185', 'v' || i || '_186', 'v' || i || '_187', 'v' || i || '_188', 'v' || i || '_189', 'v' || i || '_190', 'v' || i || '_191', 'v' || i || '_192', 'v' || i || '_193', 'v' || i || '_194', 'v' || i || '_195', 'v' || i || '_196', 'v' || i || '_197', 'v' || i || '_198', 'v' || i || '_199', 'v' || i || '_200', 'v' || i || '_201', 'v' || i || '_202', 'v' || i || '_203', 'v' || i || '_204', 'v' || i || '_205', 'v' || i || '_206', 'v' || i || '_207', 'v' || i || '_208', 'v' || i || '_209', 'v' || i || '_210', 'v' || i || '_211', 'v' || i || '_212', 'v' || i || '_213', 'v' || i || '_214', 'v' || i || '_215', 'v' || i || '_216', 'v' || i || '_217', 'v' || i || '_218', 'v' || i || '_219', 'v' || i || '_220', 'v' || i || '_221', 'v' || i || '_222', 'v' || i || '_223', 'v' || i || '_224', 'v' || i || '_225', 'v' || i || '_226', 'v' || i || '_227', 'v' || i || '_228', 'v' || i || '_229', 'v' || i || '_230', 'v' || i || '_231', 'v' || i || '_232', 'v' || i || '_233', 'v' || i || '_234', 'v' || i || '_235', 'v' || i || '_236', 'v' || i || '_237', 'v' || i || '_238', 'v' || i || '_239', 'v' || i || '_240', 'v' || i || '_241', 'v' || i || '_242', 'v' || i || '_243', 'v' || i || '_244', 'v' || i || '_245', 'v' || i || '_246', 'v' || i || '_247', 'v' || i || '_248', 'v' || i || '_249', 'v' || i || '_250' FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 50) SELECT i FROM n);

-- 300,000 rows with no index
CREATE TABLE unindexed_events (id INTEGER, user_id INTEGER, kind TEXT, payload TEXT, at DATETIME);
WITH RECURSIVE n(g) AS (SELECT 1 UNION ALL SELECT g + 1 FROM n WHERE g < 300000)
INSERT INTO unindexed_events SELECT g, g % 5000, json_extract('["a","b","c","d"]', '$[' || (g % 4) || ']'), hex(randomblob(16)) || hex(randomblob(16)), datetime('2026-01-01', '+' || (g * 10) || ' seconds') FROM n;
INSERT INTO _readme VALUES ('unindexed_events', 'No primary key (only rowid) and no index. Try: SELECT count(*) FROM unindexed_events a JOIN unindexed_events b ON a.payload = b.payload;');
CREATE VIEW v_slow_count AS
WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 60000000) SELECT count(*) AS counted FROM c;
INSERT INTO _readme VALUES ('v_slow_count', 'Counts to 60 million with a recursive query (several seconds): use it to test Cancel. SQLite has no sleep function.');

-- a trigger that always fails
CREATE TABLE guarded (id INTEGER PRIMARY KEY, v TEXT);
CREATE TRIGGER guarded_no_delete BEFORE DELETE ON guarded BEGIN SELECT RAISE(ABORT, 'rows in guarded can never be deleted (demo trigger)'); END;
INSERT INTO guarded VALUES (1, 'try to delete me');
INSERT INTO _readme VALUES ('guarded', 'A trigger aborts every DELETE with a custom message.');

CREATE TABLE _demo_meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
INSERT INTO _demo_meta VALUES ('version', '1'), ('seeded_at', datetime('now'));
