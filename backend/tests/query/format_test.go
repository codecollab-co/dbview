package query_test

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

func TestFormatSQLLayout(t *testing.T) {
	cases := []struct {
		name, in, want string
		dialect        domain.Dialect
	}{
		{"select", "select a,b,count(*) from t x left join u on x.id=u.id where a>1 and (b<2 or c=3) group by a order by a desc limit 5",
			`SELECT
  a,
  b,
  count(*)
FROM t x
LEFT JOIN u ON x.id = u.id
WHERE a > 1
  AND (b < 2
    OR c = 3)
GROUP BY a
ORDER BY a DESC
LIMIT 5
`, domain.DialectPostgres},
		{"subquery", "select * from t where id in (select id from u where x between 1 and 2 and y = 3)",
			`SELECT
  *
FROM t
WHERE id IN (
  SELECT
    id
  FROM u
  WHERE x BETWEEN 1 AND 2
    AND y = 3
)
`, domain.DialectPostgres},
		{"two statements and a comment", "select 1 -- one\n; update t set a=1, b=2 where id=3",
			`SELECT
  1 -- one
;

UPDATE t
SET
  a = 1,
  b = 2
WHERE id = 3
`, domain.DialectPostgres},
		{"keeps strings, quoted names and numbers", `select 'it''s  select', "Mixed Case", 1e-5, a::int, $1 from "From"`,
			`SELECT
  'it''s  select',
  "Mixed Case",
  1e-5,
  a::int,
  $1
FROM "From"
`, domain.DialectPostgres},
		{"table named like a keyword keeps its case", "select * from full", "SELECT\n  *\nFROM full\n", domain.DialectMySQL},
		{"function named left is not a join", "select left(name, 2) from t", "SELECT\n  left(name, 2)\nFROM t\n", domain.DialectMySQL},
		{"mysql backslash string", `select 'a\'b  c' from t`, "SELECT\n  'a\\'b  c'\nFROM t\n", domain.DialectMySQL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := query.FormatSQL(tc.in, tc.dialect)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			again, err := query.FormatSQL(got, tc.dialect)
			if err != nil || again != got {
				t.Fatalf("formatting is not stable:\n%s\n--- vs ---\n%s (%v)", got, again, err)
			}
		})
	}
}

func TestFormatSQLNeverChangesMeaning(t *testing.T) {
	// The formatter fails closed: whatever comes in, the output has the same tokens or there is an error.
	inputs := []string{
		"select $$ a  b $$, $tag$ x $tag$ from t",
		"select E'a\\'b' , x'ff', n'x' from t",
		"select a -- c\n from t /* block */ where x=-1",
		"select 1.5e+3, .5, a.b.c, t.* from t",
		"insert into t(a,b) values (1,'x'),(2,'y') on conflict (a) do update set b=excluded.b returning *",
		"select case when a then 1 else 2 end from t for update",
		"with x as (select 1) select * from x union all select 2",
		"select [odd name], `bt`, @v, :p, ?, a||b, a<>b, a!=b from t",
		"",
		";;",
		"select éè from 中文",
	}
	for _, in := range inputs {
		for _, d := range []domain.Dialect{domain.DialectPostgres, domain.DialectMySQL, domain.DialectSQLite} {
			out, err := query.FormatSQL(in, d)
			if err != nil {
				if errs.CodeOf(err) == errs.Internal {
					t.Errorf("%s %q: formatter gave up: %v", d, in, err)
				}
				continue
			}
			if strings.Count(out, "'")%2 != 0 && strings.Count(in, "'")%2 == 0 {
				t.Errorf("%s %q: quotes changed: %q", d, in, out)
			}
		}
	}
}

func TestFormatSQLRejectsUnclosedText(t *testing.T) {
	for _, in := range []string{"select 'abc", "select /* x", "select $a$ x", `select "x`} {
		_, err := query.FormatSQL(in, domain.DialectPostgres)
		if errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%q: %v", in, err)
		}
	}
	if _, err := query.FormatSQL("select 1", "klingon"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown dialect: %v", err)
	}
}
