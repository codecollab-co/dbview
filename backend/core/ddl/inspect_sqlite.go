package ddl

import (
	"context"
	"regexp"
	"strings"
)

var reAutoincrement = regexp.MustCompile(`(?i)\bautoincrement\b`)

func inspectSQLite(ctx context.Context, r Reader, schema, name string) (Table, bool, error) {
	d := r.Dialect
	s, n := quoteString(d, schema), quoteString(d, name)
	master := quoteIdent(d, schema) + ".sqlite_master"
	def, err := r.Query(ctx, `SELECT sql FROM `+master+` WHERE type = 'table' AND name = `+n)
	if err != nil || len(def) == 0 {
		return Table{}, false, err
	}
	createSQL := def[0].S(0)
	t := Table{Name: name, Columns: []Column{}}

	info, err := r.Query(ctx, `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(`+n+`, `+s+`) ORDER BY cid`)
	if err != nil {
		return Table{}, false, err
	}
	type pkCol struct {
		pos  int
		name string
	}
	var pks []pkCol
	for _, c := range info {
		native := c.S(1)
		if native == "" { // a column declared without a type has BLOB affinity; say so, as a table definition needs a type
			native = "BLOB"
		}
		t.Columns = append(t.Columns, Column{Name: c.S(0), Native: native, NotNull: c.Int(2) != 0, Default: c.S(3)})
		if p := c.Int(4); p > 0 {
			pks = append(pks, pkCol{p, c.S(0)})
		}
	}
	if len(pks) > 0 {
		for i := range pks { // pk is the 1-based position inside the key
			for j := i + 1; j < len(pks); j++ {
				if pks[j].pos < pks[i].pos {
					pks[i], pks[j] = pks[j], pks[i]
				}
			}
		}
		pk := &PrimaryKey{}
		for _, p := range pks {
			pk.Columns = append(pk.Columns, p.name)
		}
		t.PrimaryKey = pk
		if len(pks) == 1 && reAutoincrement.MatchString(createSQL) {
			for i := range t.Columns {
				if t.Columns[i].Name == pks[0].name {
					t.Columns[i].Identity = true
				}
			}
		}
	}

	idx, err := r.Query(ctx, `SELECT name, "unique", origin, partial FROM pragma_index_list(`+n+`, `+s+`) ORDER BY seq`)
	if err != nil {
		return Table{}, false, err
	}
	for _, x := range idx {
		if x.S(2) == "pk" {
			continue
		}
		cols, err := r.Query(ctx, `SELECT name FROM pragma_index_info(`+quoteString(d, x.S(0))+`, `+s+`) ORDER BY seqno`)
		if err != nil {
			return Table{}, false, err
		}
		var names []string
		opaque := x.Int(3) != 0
		for _, c := range cols {
			if c.Null(0) {
				opaque = true
			}
			names = append(names, c.S(0))
		}
		if x.S(2) == "u" && !opaque {
			t.Uniques = append(t.Uniques, Unique{Columns: names})
			continue
		}
		ix := Index{Name: x.S(0), Unique: x.Int(1) != 0, Columns: names}
		if opaque {
			raw, err := r.One(ctx, `SELECT sql FROM `+master+` WHERE type = 'index' AND name = `+quoteString(d, x.S(0)))
			if err != nil {
				return Table{}, false, err
			}
			ix.Raw = raw
		}
		t.Indexes = append(t.Indexes, ix)
	}

	fks, err := r.Query(ctx, `SELECT id, "table", "from", "to", on_update, on_delete FROM pragma_foreign_key_list(`+n+`, `+s+`) ORDER BY id, seq`)
	if err != nil {
		return Table{}, false, err
	}
	lastID := ""
	for _, f := range fks {
		if f.S(0) == lastID {
			fk := &t.ForeignKeys[len(t.ForeignKeys)-1]
			fk.Columns, fk.RefColumns = append(fk.Columns, f.S(2)), append(fk.RefColumns, f.S(3))
			continue
		}
		lastID = f.S(0)
		fk := ForeignKey{RefTable: f.S(1), Columns: []string{f.S(2)}, OnUpdate: f.S(4), OnDelete: f.S(5)}
		if f.Null(3) { // references the primary key of the other table
			pk, err := r.Query(ctx, `SELECT name FROM pragma_table_info(`+quoteString(d, f.S(1))+`, `+s+`) WHERE pk > 0 ORDER BY pk`)
			if err != nil {
				return Table{}, false, err
			}
			for _, c := range pk {
				fk.RefColumns = append(fk.RefColumns, c.S(0))
			}
		} else {
			fk.RefColumns = []string{f.S(3)}
		}
		t.ForeignKeys = append(t.ForeignKeys, fk)
	}
	t.Checks = sqliteChecks(createSQL)
	return t, true, nil
}

// sqliteChecks finds the CHECK constraints in a CREATE TABLE text; SQLite keeps no other record of them.
func sqliteChecks(sql string) []Check {
	toks := lexSQLite(sql)
	depth, inBody := 0, false
	var out []Check
	for i := 0; i < len(toks); i++ {
		switch tk := toks[i]; {
		case tk.kind == '(':
			depth++
			inBody = true
		case tk.kind == ')':
			depth--
		case inBody && depth >= 1 && tk.kind == 'w' && strings.EqualFold(tk.text, "check") && i+1 < len(toks) && toks[i+1].kind == '(':
			end, level := i+1, 0
			for ; end < len(toks); end++ {
				if toks[end].kind == '(' {
					level++
				} else if toks[end].kind == ')' {
					if level--; level == 0 {
						break
					}
				}
			}
			if end >= len(toks) {
				return out
			}
			c := Check{Expr: strings.TrimSpace(sql[toks[i+1].end:toks[end].start])}
			if i >= 2 && strings.EqualFold(toks[i-2].text, "constraint") {
				c.Name = unquoteIdent(toks[i-1].text)
			}
			out = append(out, c)
			i = end
		}
	}
	return out
}

type sqliteTok struct {
	kind       byte // w word, q quoted identifier, s string, ( ), o other
	text       string
	start, end int
}

// lexSQLite splits SQL into words, quoted names, strings and parentheses. Comments are skipped.
func lexSQLite(s string) []sqliteTok {
	var out []sqliteTok
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '-' && strings.HasPrefix(s[i:], "--"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && strings.HasPrefix(s[i:], "/*"):
			if j := strings.Index(s[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(s)
			}
		case c == '\'' || c == '"' || c == '`' || c == '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			j := i + 1
			for j < len(s) {
				if s[j] == closer {
					if closer != ']' && j+1 < len(s) && s[j+1] == closer {
						j += 2
						continue
					}
					break
				}
				j++
			}
			kind := byte('q')
			if c == '\'' {
				kind = 's'
			}
			out = append(out, sqliteTok{kind, s[i:min(j+1, len(s))], i, min(j+1, len(s))})
			i = j + 1
		case c == '(' || c == ')':
			out = append(out, sqliteTok{c, string(c), i, i + 1})
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || c >= '0' && c <= '9':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= 0x80 || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			out = append(out, sqliteTok{'w', s[i:j], i, j})
			i = j
		default:
			out = append(out, sqliteTok{'o', string(c), i, i + 1})
			i++
		}
	}
	return out
}

func unquoteIdent(s string) string {
	if len(s) >= 2 {
		switch s[0] {
		case '"', '`':
			return strings.ReplaceAll(s[1:len(s)-1], string(s[0])+string(s[0]), string(s[0]))
		case '[':
			return s[1 : len(s)-1]
		}
	}
	return s
}

func dependentsSQLite(ctx context.Context, r Reader, schema, name string) ([]Dependency, error) {
	d := r.Dialect
	master := quoteIdent(d, schema) + ".sqlite_master"
	var out []Dependency
	objs, err := r.Query(ctx, `SELECT type, name, tbl_name FROM `+master+` WHERE type IN ('view', 'trigger')
		AND (tbl_name = `+quoteString(d, name)+` OR sql LIKE `+quoteString(d, "%"+likeEscape(name)+"%")+` ESCAPE '\') ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		out = append(out, Dependency{Kind: o.S(0), Name: o.S(1), Detail: "on " + o.S(2)})
	}
	fks, err := r.Query(ctx, `SELECT m.name FROM `+master+` m, pragma_foreign_key_list(m.name, `+quoteString(d, schema)+`) f
		WHERE m.type = 'table' AND f."table" = `+quoteString(d, name)+` AND m.name <> `+quoteString(d, name)+` GROUP BY m.name ORDER BY m.name`)
	if err != nil {
		return nil, err
	}
	for _, f := range fks {
		out = append(out, Dependency{Kind: "foreign_key", Name: f.S(0), Detail: "table " + f.S(0) + " references this table"})
	}
	return out, nil
}
