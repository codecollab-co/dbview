package ddl

import (
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
)

// colPair is a column that exists now and in the wanted table.
type colPair struct {
	cur, want Column
	renamed   bool
}

// colChange is a paired column that differs, and how.
type colChange struct {
	colPair
	typ, nullable, def, identity, comment bool
}

// tableDiff is everything that differs between the current and the wanted table.
type tableDiff struct {
	commentChanged bool
	engineChanged  bool
	charsetChanged bool

	pairs   []colPair
	renames []colPair
	drops   []Column
	adds    []Column
	changes []colChange

	pkDrop, pkAdd *PrimaryKey
	uqDrop, uqAdd []Unique
	ckDrop, ckAdd []Check
	fkDrop, fkAdd []ForeignKey
	ixDrop, ixAdd []Index
}

func (df tableDiff) empty() bool {
	return !df.commentChanged && !df.engineChanged && !df.charsetChanged && len(df.renames) == 0 && len(df.drops) == 0 && len(df.adds) == 0 &&
		len(df.changes) == 0 && df.pkDrop == nil && df.pkAdd == nil && len(df.uqDrop)+len(df.uqAdd)+len(df.ckDrop)+len(df.ckAdd)+
		len(df.fkDrop)+len(df.fkAdd)+len(df.ixDrop)+len(df.ixAdd) == 0
}

func actionKey(d domain.Dialect, s string) string {
	s = upperAction(s)
	if mysqlFamily(d) && s == "RESTRICT" {
		return "NO ACTION"
	}
	return s
}

// diffSet pairs the current items with the wanted ones. An item with an explicit name matches by name; one whose name
// was made up, and every item when names do not count, matches by structure. Same name with another definition is a
// replacement (drop, then add). Items DBView cannot model (opaque) are left alone.
func diffSet[T any](byName bool, cur, want []T, name func(T) string, auto func(T) bool, same func(a, b T) bool, opaque func(T) bool) (drop, add []T) {
	matched := make([]bool, len(cur))
	for _, w := range want {
		found := -1
		for i, c := range cur {
			if !matched[i] && !opaque(c) && byName && !auto(w) && name(c) == name(w) {
				found = i
				break
			}
		}
		if found < 0 {
			for i, c := range cur {
				if !matched[i] && !opaque(c) && (auto(w) || !byName) && same(c, w) {
					found = i
					break
				}
			}
		}
		if found < 0 {
			add = append(add, w)
			continue
		}
		matched[found] = true
		if !same(cur[found], w) {
			drop, add = append(drop, cur[found]), append(add, w)
		}
	}
	for i, c := range cur {
		if !matched[i] && !opaque(c) {
			drop = append(drop, c)
		}
	}
	return drop, add
}

func mapCols(rename map[string]string, cols []string) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		if n, ok := rename[c]; ok {
			out[i] = n
		} else {
			out[i] = c
		}
	}
	return out
}

// diffTables compares two normalized tables.
func diffTables(d domain.Dialect, cur, want Table) tableDiff {
	var df tableDiff
	df.commentChanged = cur.Comment != want.Comment
	df.engineChanged = want.Engine != "" && !strings.EqualFold(cur.Engine, want.Engine)
	df.charsetChanged = want.Collation != "" && !strings.EqualFold(cur.Collation, want.Collation) ||
		want.Charset != "" && want.Collation == "" && !strings.EqualFold(cur.Charset, want.Charset)

	curBy := map[string]int{}
	for i, c := range cur.Columns {
		curBy[c.Name] = i
	}
	wantNames := map[string]bool{}
	for _, c := range want.Columns {
		wantNames[c.Name] = true
	}
	used := map[string]bool{}
	pairedBy := map[string]colPair{} // by wanted name
	rename := map[string]string{}
	for _, w := range want.Columns {
		if i, ok := curBy[w.Name]; ok {
			pairedBy[w.Name] = colPair{cur: cur.Columns[i], want: w}
			used[w.Name] = true
		}
	}
	for _, w := range want.Columns {
		if _, ok := pairedBy[w.Name]; ok {
			continue
		}
		if i, ok := curBy[w.From]; ok && w.From != "" && !wantNames[w.From] && !used[w.From] {
			p := colPair{cur: cur.Columns[i], want: w, renamed: true}
			pairedBy[w.Name], used[w.From] = p, true
			rename[w.From] = w.Name
			df.renames = append(df.renames, p)
		}
	}
	for _, w := range want.Columns {
		p, ok := pairedBy[w.Name]
		if !ok {
			df.adds = append(df.adds, w)
			continue
		}
		df.pairs = append(df.pairs, p)
		ch := colChange{colPair: p}
		ch.typ = canonType(d, p.cur.Native) != canonType(d, p.want.Native)
		ch.nullable = p.cur.NotNull != p.want.NotNull
		ch.def = canonDefault(d, p.cur.Default) != canonDefault(d, p.want.Default)
		ch.identity = p.cur.Identity != p.want.Identity
		ch.comment = p.cur.Comment != p.want.Comment
		if ch.typ || ch.nullable || ch.def || ch.identity || ch.comment {
			df.changes = append(df.changes, ch)
		}
	}
	for _, c := range cur.Columns {
		if !used[c.Name] {
			df.drops = append(df.drops, c)
		}
	}

	// Constraints of the current table speak of the old column names until the rename has run.
	var curPK *PrimaryKey
	if cur.PrimaryKey != nil {
		curPK = &PrimaryKey{Name: cur.PrimaryKey.Name, Columns: mapCols(rename, cur.PrimaryKey.Columns)}
	}
	switch {
	case curPK != nil && want.PrimaryKey == nil:
		df.pkDrop = curPK
	case curPK == nil && want.PrimaryKey != nil:
		df.pkAdd = want.PrimaryKey
	case curPK != nil && !eqStrings(curPK.Columns, want.PrimaryKey.Columns):
		df.pkDrop, df.pkAdd = curPK, want.PrimaryKey
	}

	sqlite := d == domain.DialectSQLite
	cu := make([]Unique, len(cur.Uniques))
	for i, u := range cur.Uniques {
		cu[i] = Unique{Name: u.Name, Columns: mapCols(rename, u.Columns)}
	}
	df.uqDrop, df.uqAdd = diffSet(!sqlite, cu, want.Uniques, func(u Unique) string { return u.Name }, func(u Unique) bool { return u.auto },
		func(a, b Unique) bool { return eqStrings(a.Columns, b.Columns) }, func(Unique) bool { return false })
	df.ckDrop, df.ckAdd = diffSet(!sqlite, cur.Checks, want.Checks, func(c Check) string { return c.Name }, func(c Check) bool { return c.auto },
		func(a, b Check) bool { return canonExpr(a.Expr) == canonExpr(b.Expr) }, func(Check) bool { return false })
	cf := make([]ForeignKey, len(cur.ForeignKeys))
	for i, f := range cur.ForeignKeys {
		f.Columns = mapCols(rename, f.Columns)
		if f.RefTable == cur.Name {
			f.RefColumns = mapCols(rename, f.RefColumns)
		}
		cf[i] = f
	}
	df.fkDrop, df.fkAdd = diffSet(!sqlite, cf, want.ForeignKeys, func(f ForeignKey) string { return f.Name }, func(f ForeignKey) bool { return f.auto },
		func(a, b ForeignKey) bool {
			return eqStrings(a.Columns, b.Columns) && a.RefTable == b.RefTable && a.RefSchema == b.RefSchema && eqStrings(a.RefColumns, b.RefColumns) &&
				actionKey(d, a.OnDelete) == actionKey(d, b.OnDelete) && actionKey(d, a.OnUpdate) == actionKey(d, b.OnUpdate)
		}, func(ForeignKey) bool { return false })
	ci := make([]Index, len(cur.Indexes))
	for i, x := range cur.Indexes {
		x.Columns = mapCols(rename, x.Columns)
		ci[i] = x
	}
	df.ixDrop, df.ixAdd = diffSet(true, ci, want.Indexes, func(x Index) string { return x.Name }, func(x Index) bool { return x.auto },
		func(a, b Index) bool {
			return eqStrings(a.Columns, b.Columns) && a.Unique == b.Unique && methodKey(a.Method) == methodKey(b.Method)
		}, func(x Index) bool { return x.Raw != "" })
	return df
}

func methodKey(m string) string {
	if m = strings.ToLower(m); m == "" {
		return "btree"
	}
	return m
}
