package dashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// ref is one {{name}} or {{name.from}} placeholder found in a chart's SQL.
type ref struct {
	name string
	part string // "", "from" or "to"
	at   [2]int
}

// scanRefs finds the placeholders outside quotes and comments. A {{x}} inside a string literal or a comment is plain text.
// shortcut: PostgreSQL dollar-quoted strings ($$...$$) are not recognised, a placeholder inside one is still bound.
func scanRefs(sql string) ([]ref, error) {
	var out []ref
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(sql, i, c)
		case c == '-' && strings.HasPrefix(sql[i:], "--"):
			i = skipTo(sql, i, "\n")
		case c == '/' && strings.HasPrefix(sql[i:], "/*"):
			i = skipTo(sql, i+2, "*/")
		case c == '{' && strings.HasPrefix(sql[i:], "{{"):
			end := strings.Index(sql[i:], "}}")
			if end < 0 {
				return nil, invalid("sql", "A {{ is not closed with }}.")
			}
			r, err := parseRef(strings.TrimSpace(sql[i+2 : i+end]))
			if err != nil {
				return nil, err
			}
			r.at = [2]int{i, i + end + 2}
			out = append(out, r)
			i += end + 2
		default:
			i++
		}
	}
	return out, nil
}

func skipQuoted(s string, i int, q byte) int {
	for i++; i < len(s); i++ {
		if s[i] == q {
			if i+1 < len(s) && s[i+1] == q { // doubled quote
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

func skipTo(s string, i int, end string) int {
	if j := strings.Index(s[i:], end); j >= 0 {
		return i + j + len(end)
	}
	return len(s)
}

func parseRef(inner string) (ref, error) {
	name, part, dotted := strings.Cut(inner, ".")
	if !identRe.MatchString(name) || (dotted && part != "from" && part != "to") {
		return ref{}, invalid("sql", fmt.Sprintf("{{%s}} is not a variable name. Use letters, digits and _, and .from or .to for a date range.", inner))
	}
	return ref{name: name, part: part}, nil
}

func validateParams(sql string, defs []ParamDef) error {
	if len(defs) > 20 {
		return invalid("params", "A chart has at most 20 variables.")
	}
	byName := map[string]ParamDef{}
	for _, d := range defs {
		if !identRe.MatchString(d.Name) {
			return invalid("params", fmt.Sprintf("%q is not a variable name.", d.Name))
		}
		if _, dup := byName[d.Name]; dup {
			return invalid("params", fmt.Sprintf("The variable %q is declared twice.", d.Name))
		}
		switch d.Type {
		case ParamText, ParamNumber, ParamDate, ParamBool, ParamDateRange:
		default:
			return invalid("params", fmt.Sprintf("The variable %q has an unknown type %q.", d.Name, d.Type))
		}
		if len(d.Label) > 80 {
			return invalid("params", "A variable label is too long.")
		}
		if d.Default != nil {
			if _, err := convert(d, d.Default); err != nil {
				return err
			}
		}
		byName[d.Name] = d
	}
	refs, err := scanRefs(sql)
	if err != nil {
		return err
	}
	for _, r := range refs {
		d, ok := byName[r.name]
		switch {
		case !ok:
			return invalid("params", fmt.Sprintf("The SQL uses {{%s}} but no variable of that name is declared.", r.name)).WithHint("Add the variable, or remove the placeholder.")
		case d.Type == ParamDateRange && r.part == "":
			return invalid("params", fmt.Sprintf("Use {{%s.from}} and {{%s.to}} for a date range.", r.name, r.name))
		case d.Type != ParamDateRange && r.part != "":
			return invalid("params", fmt.Sprintf("{{%s.%s}}: only a date range has .from and .to.", r.name, r.part))
		}
	}
	return nil
}

// pair is a resolved variable value: one cell, or two for a date range.
type pair struct{ from, to domain.Cell }

// convert checks a JSON value against the type of a variable and returns its cells (one, or from and to).
func convert(d ParamDef, v any) (pair, error) {
	bad := func(want string) (pair, error) {
		return pair{}, errs.Newf(errs.InvalidArgument, "The variable %q must be %s.", d.Name, want).WithDetail("field: params." + d.Name)
	}
	switch d.Type {
	case ParamText:
		s, ok := v.(string)
		if !ok || len(s) > 4096 {
			return bad("text of at most 4096 bytes")
		}
		return pair{from: domain.Text(s)}, nil
	case ParamNumber:
		switch n := v.(type) {
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return bad("a finite number")
			}
			if n == math.Trunc(n) && math.Abs(n) < 1<<53 {
				return pair{from: domain.Int(int64(n))}, nil
			}
			return pair{from: domain.Float(n)}, nil
		case json.Number:
			f, err := n.Float64()
			if err != nil {
				return bad("a number")
			}
			return convert(d, f)
		case int:
			return pair{from: domain.Int(int64(n))}, nil
		case int64:
			return pair{from: domain.Int(n)}, nil
		case string: // the CLI passes text
			f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			if err != nil {
				return bad("a number")
			}
			return convert(d, f)
		}
		return bad("a number")
	case ParamBool:
		switch b := v.(type) {
		case bool:
			return pair{from: domain.Bool(b)}, nil
		case string:
			if p, err := strconv.ParseBool(b); err == nil {
				return pair{from: domain.Bool(p)}, nil
			}
		}
		return bad("true or false")
	case ParamDate:
		s, err := dateText(v)
		if err != nil {
			return bad("a date written YYYY-MM-DD")
		}
		return pair{from: domain.Text(s)}, nil
	case ParamDateRange:
		m, ok := v.(map[string]any)
		if !ok {
			return bad(`an object {"from": "YYYY-MM-DD", "to": "YYYY-MM-DD"}`)
		}
		from, err1 := dateText(m["from"])
		to, err2 := dateText(m["to"])
		if err1 != nil || err2 != nil {
			return bad(`a date range with "from" and "to" written YYYY-MM-DD`)
		}
		if from > to {
			return pair{}, errs.Newf(errs.InvalidArgument, "The date range %q starts after it ends.", d.Name).WithDetail("field: params." + d.Name)
		}
		return pair{from: domain.Text(from), to: domain.Text(to)}, nil
	}
	return bad("a known type")
}

func dateText(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", errs.New(errs.InvalidArgument, "not a date")
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return "", errs.New(errs.InvalidArgument, "not a date")
	}
	return t.Format("2006-01-02"), nil
}

// Resolved holds the value of every declared variable for one run.
type Resolved map[string]pair

// Resolve takes the values of a run (missing ones fall back to the defaults) and checks them against the definitions.
// A value for a name no definition has is ignored: a dashboard passes one set of values to all of its charts.
func Resolve(defs []ParamDef, values map[string]any) (Resolved, error) {
	out := Resolved{}
	for _, d := range defs {
		v, given := values[d.Name]
		if !given || v == nil {
			v = d.Default
		}
		if v == nil {
			return nil, errs.Newf(errs.InvalidArgument, "The variable %q needs a value.", d.Name).WithDetail("field: params." + d.Name)
		}
		p, err := convert(d, v)
		if err != nil {
			return nil, err
		}
		out[d.Name] = p
	}
	return out, nil
}

// key is a stable text for the values, used to find the cached result of a run.
func (r Resolved) key() string {
	names := make([]string, 0, len(r))
	for n := range r {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s=%v|%v;", n, r[n].from, r[n].to)
	}
	return b.String()
}

// bind replaces every placeholder with the dialect's own marker ($1.. on PostgreSQL, ? elsewhere) and returns the
// values in order. Nothing from a value ever reaches the SQL text.
func bind(sql string, dialect domain.Dialect, vals Resolved) (string, []domain.Cell, error) {
	refs, err := scanRefs(sql)
	if err != nil {
		return "", nil, err
	}
	if len(refs) == 0 {
		return sql, nil, nil
	}
	var (
		b    strings.Builder
		args []domain.Cell
		last int
	)
	for _, r := range refs {
		p, ok := vals[r.name]
		if !ok {
			return "", nil, errs.Newf(errs.InvalidArgument, "The variable %q has no definition.", r.name)
		}
		cell := p.from
		if r.part == "to" {
			cell = p.to
		}
		args = append(args, cell)
		b.WriteString(sql[last:r.at[0]])
		if dialect == domain.DialectPostgres {
			fmt.Fprintf(&b, "$%d", len(args))
		} else {
			b.WriteByte('?')
		}
		last = r.at[1]
	}
	b.WriteString(sql[last:])
	return b.String(), args, nil
}
