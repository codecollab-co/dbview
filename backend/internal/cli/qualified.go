package cli

import (
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// splitTable reads a table argument that may be written schema.table. Dots inside "double" or `back` quotes
// belong to the name, and the quotes are dropped. An explicit --schema that names another schema is refused. A
// plain name is returned as it came.
func splitTable(name, schema string) (table, outSchema string, err error) {
	if !strings.ContainsAny(name, ".\"`") {
		return name, schema, nil
	}
	var parts []string
	var cur strings.Builder
	var quote rune
	rs := []rune(name)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0 && r == quote && i+1 < len(rs) && rs[i+1] == quote: // "" inside quotes is one quote
			cur.WriteRune(r)
			i++
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '`'):
			quote = r
		case quote == 0 && r == '.':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	parts = append(parts, cur.String())
	bad := func(msg string) (string, string, error) {
		return "", "", errs.Newf(errs.InvalidArgument, "%q is not a table name: %s", name, msg).WithDetail("field: table")
	}
	if quote != 0 {
		return bad("a quote is not closed.")
	}
	for _, p := range parts {
		if p == "" {
			return bad("a part is empty.")
		}
	}
	switch len(parts) {
	case 1:
		return parts[0], schema, nil
	case 2:
		if schema != "" && schema != parts[0] {
			return "", "", errs.Newf(errs.InvalidArgument, "The table %q names schema %q but --schema is %q.", name, parts[0], schema).WithDetail("field: schema")
		}
		return parts[1], parts[0], nil
	}
	return bad("use --database for the database and schema.table for the rest.")
}
