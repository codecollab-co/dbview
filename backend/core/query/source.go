package query

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
)

// sourceItem is one entry of a select list: "*" (name empty), or a column with its output name.
type sourceItem struct {
	star      bool
	name, out string // source column and the name it has in the result
}

// tableSource is what a plain single-table SELECT reads.
type tableSource struct {
	schema, table string
	items         []sourceItem
}

// unquote returns the name inside a quoted identifier, or the word folded as the dialect folds it.
func unquote(t ftok, d domain.Dialect) (string, bool) {
	switch {
	case t.kind == ftWord:
		if d == domain.DialectPostgres {
			return strings.ToLower(t.text), true
		}
		return t.text, true
	case t.kind == ftVerbatim && len(t.text) >= 2 && (t.text[0] == '"' || t.text[0] == '`') && t.text[len(t.text)-1] == t.text[0]:
		q := string(t.text[0])
		return strings.ReplaceAll(t.text[1:len(t.text)-1], q+q, q), true
	}
	return "", false
}

var notAlias = map[string]bool{
	"WHERE": true, "ORDER": true, "LIMIT": true, "OFFSET": true, "FETCH": true, "GROUP": true, "HAVING": true, "UNION": true,
	"INTERSECT": true, "EXCEPT": true, "JOIN": true, "INNER": true, "LEFT": true, "RIGHT": true, "FULL": true, "CROSS": true,
	"NATURAL": true, "FOR": true, "WINDOW": true, "ON": true, "USING": true, "LATERAL": true, "TABLESAMPLE": true,
}

// parseSource reads sql as `SELECT items FROM [schema.]table [[AS] alias] [WHERE|ORDER BY|LIMIT|OFFSET|FETCH ...]`.
// Anything else (joins, grouping, DISTINCT, set operations, subqueries in FROM) is not a single-table SELECT and
// returns false: the columns of such a result have no one table.
func parseSource(sql string, d domain.Dialect) (tableSource, bool) {
	all, err := lexFormat(sql, d)
	if err != nil {
		return tableSource{}, false
	}
	toks := all[:0:0]
	for _, t := range all {
		if t.kind != ftComment && t.text != ";" {
			toks = append(toks, t)
		}
	}
	isWord := func(i int, w string) bool {
		return i < len(toks) && toks[i].kind == ftWord && strings.EqualFold(toks[i].text, w)
	}
	if !isWord(0, "SELECT") || isWord(1, "DISTINCT") || isWord(1, "ALL") || isWord(1, "TOP") {
		return tableSource{}, false
	}
	from, depth := -1, 0
	for i := 1; i < len(toks) && from < 0; i++ {
		switch {
		case toks[i].text == "(":
			depth++
		case toks[i].text == ")":
			depth--
		case depth == 0 && isWord(i, "FROM"):
			from = i
		}
	}
	if from < 0 {
		return tableSource{}, false
	}
	var src tableSource
	// select list
	var cur []ftok
	flush := func() {
		item, _ := parseItem(cur, d) // an expression keeps the zero item: it has no source column
		cur = nil
		src.items = append(src.items, item)
	}
	depth = 0
	for _, t := range toks[1:from] {
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		}
		if t.text == "," && depth == 0 {
			flush()
			continue
		}
		cur = append(cur, t)
	}
	flush()
	// table
	i := from + 1
	var parts []string
	for i < len(toks) {
		name, ok := unquote(toks[i], d)
		if !ok || (toks[i].kind == ftWord && notAlias[strings.ToUpper(toks[i].text)]) {
			return tableSource{}, false
		}
		parts = append(parts, name)
		i++
		if i < len(toks) && toks[i].text == "." {
			i++
			continue
		}
		break
	}
	if len(parts) == 0 || len(parts) > 3 {
		return tableSource{}, false
	}
	src.table = parts[len(parts)-1]
	if len(parts) > 1 {
		src.schema = parts[len(parts)-2]
	}
	if isWord(i, "AS") {
		i++
	}
	if i < len(toks) {
		if _, ok := unquote(toks[i], d); ok && (toks[i].kind != ftWord || !notAlias[strings.ToUpper(toks[i].text)]) {
			i++ // the alias
		}
	}
	if i < len(toks) {
		switch strings.ToUpper(toks[i].text) {
		case "WHERE", "ORDER", "LIMIT", "OFFSET", "FETCH":
		default:
			return tableSource{}, false
		}
		depth = 0
		for _, t := range toks[i:] {
			switch {
			case t.text == "(":
				depth++
			case t.text == ")":
				depth--
			case depth == 0 && t.kind == ftWord:
				switch strings.ToUpper(t.text) {
				case "GROUP", "HAVING", "UNION", "INTERSECT", "EXCEPT", "JOIN", "WINDOW":
					return tableSource{}, false
				}
			}
		}
	}
	return src, true
}

// parseItem reads `*`, `q.*`, `[q.]name` or `[q.]name [AS] out`. Anything else is an expression: its name is
// unknown, so it never gets a source column (name empty, out empty).
func parseItem(toks []ftok, d domain.Dialect) (sourceItem, bool) {
	if len(toks) >= 1 && toks[len(toks)-1].text == "*" && (len(toks) == 1 || len(toks) == 3 && toks[1].text == ".") {
		return sourceItem{star: true}, true
	}
	i := 0
	if len(toks) >= 3 && toks[1].text == "." {
		i = 2 // drop the qualifier: with one table in FROM it can only be that table or its alias
	}
	if i >= len(toks) {
		return sourceItem{}, false
	}
	name, ok := unquote(toks[i], d)
	if !ok {
		return sourceItem{}, false
	}
	rest := toks[i+1:]
	if len(rest) > 0 && rest[0].kind == ftWord && strings.EqualFold(rest[0].text, "AS") {
		rest = rest[1:]
		if len(rest) != 1 {
			return sourceItem{}, false
		}
	}
	switch len(rest) {
	case 0:
		return sourceItem{name: name, out: name}, true
	case 1:
		if out, ok := unquote(rest[0], d); ok {
			return sourceItem{name: name, out: out}, true
		}
	}
	return sourceItem{}, false
}

// SourceFiller fills Schema, Table and SourceName of result columns.
type SourceFiller func([]domain.Column) []domain.Column

// Sources prepares the source columns of sql's result. It parses first (no I/O) and, only for a plain
// single-table SELECT, reads that table's column list through meta, so call it while the session is free,
// before the statement runs. It returns nil when the result has no single source table, or the table is unknown.
//
// shortcut: only a single-table SELECT is understood; a join or expression result gets no source. Upgrade to the
// server's own field metadata (PostgreSQL TableOID, MySQL org_table) when editing a join result is needed.
func Sources(ctx context.Context, meta driver.MetadataReader, d domain.Dialect, sql string) SourceFiller {
	src, ok := parseSource(sql, d)
	if !ok || meta == nil {
		return nil
	}
	detail, err := meta.Table(ctx, domain.ObjectRef{Schema: src.schema, Name: src.table, Kind: domain.KindTable})
	if err != nil {
		return nil // unknown table, a view without detail or no rights: the result simply has no source
	}
	schema := detail.Ref.Schema
	if schema == "" {
		schema = src.schema
	}
	table := detail.Ref.Name
	if table == "" {
		table = src.table
	}
	has := func(name string) (string, bool) {
		for _, c := range detail.Columns {
			if c.Name == name || d != domain.DialectPostgres && strings.EqualFold(c.Name, name) {
				return c.Name, true
			}
		}
		return "", false
	}
	star, expr := false, false
	byOut := map[string]string{}
	for _, it := range src.items {
		switch {
		case it.star:
			star = true
		case it.name != "":
			if real, ok := has(it.name); ok {
				byOut[it.out] = real
			}
		default:
			expr = true
		}
	}
	// With an expression next to "*" a result name may belong to either, so "*" maps nothing then.
	star = star && !expr
	return func(cols []domain.Column) []domain.Column {
		out := make([]domain.Column, len(cols))
		copy(out, cols)
		seen := map[string]int{}
		for _, c := range cols {
			seen[c.Name]++
		}
		for i, c := range out {
			if seen[c.Name] > 1 {
				continue // two columns with one name: which is which is unknown
			}
			real, ok := byOut[c.Name]
			if !ok && star {
				real, ok = has(c.Name)
			}
			if ok {
				out[i].Schema, out[i].Table, out[i].SourceName = schema, table, real
			}
		}
		return out
	}
}
