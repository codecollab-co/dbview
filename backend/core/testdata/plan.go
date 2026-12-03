package testdata

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/driver"
)

// dim is a finite set of choices (enum members, true and false, parent rows). idx says which one a row takes.
type dim struct {
	size uint64
	idx  func(row int64) uint64
}

// fkGroup is a foreign key: its columns take their values from one random parent row.
type fkGroup struct {
	names     []string // the foreign key's columns, in the order of each tuple
	cols      []*colPlan
	tuples    [][]string
	d         dim
	nullRatio float64
	stream    uint64
}

// colPlan is what one written column gets.
type colPlan struct {
	info      domain.ColumnInfo
	ct        coltype
	idx       int // position among the written columns; stream 2*idx draws values, 2*idx+1 the NULL decision
	pos       int // position inside the foreign-key group
	rule      ColumnRule
	gen       string
	note      string
	unique    bool
	key       bool // part of the primary key or a unique constraint
	nullRatio float64
	vals      []string // finite domain: enum members, false and true
	d         *dim
	grp       *fkGroup
	lo, hi    int64 // check bounds; set only when a check gave one
	hasLo     bool
	hasHi     bool
	value     func(row int64) string
}

func (c *colPlan) finite() bool { return c.d != nil }

// plan is a whole run worked out: which columns are written and how each is filled.
type plan struct {
	spec     Spec
	d        domain.Dialect
	c        domain.Connection
	seed     uint64
	detail   domain.TableDetail
	cols     []*colPlan
	skipped  []Skipped
	warnings []string
	groups   []*fkGroup
	sufW     int
	sufPerm  perm
	// starts are the first values of unique number columns: read from the table when the run starts, and kept in
	// the checkpoint so a resumed run continues the same numbers. fixed holds those kept values.
	starts map[string]int64
	fixed  map[string]int64
}

// read runs a SELECT DBView built, through the Guard, and returns its rows.
func (p *plan) read(ctx context.Context, sess driver.Session, sql string) ([]domain.Row, error) {
	dec, err := guard.Check(guard.Caller{Type: guard.CallerUI}, p.c.Mode, p.d, sql)
	if err != nil {
		return nil, err
	}
	if dec.Verdict != guard.Allow {
		return nil, errs.New(errs.Internal, "DBView built a statement the Guard does not treat as a read.").WithDetail(dec.Reason)
	}
	cur, err := sess.Query(ctx, driver.Statement{SQL: dec.Statements[0].SQL})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []domain.Row
	for done := false; !done; {
		var chunk []domain.Row
		if chunk, done, err = cur.Next(1000); err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > maxParentKeys {
			break
		}
	}
	return out, nil
}

func quoteIdent(d domain.Dialect, name string) string {
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func qualify(d domain.Dialect, schema, name string) string {
	if schema == "" {
		return quoteIdent(d, name)
	}
	return quoteIdent(d, schema) + "." + quoteIdent(d, name)
}

func supportedDialect(d domain.Dialect) error {
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
		return nil
	}
	return errs.Newf(errs.NotSupported, "Generating test data is not available for %s databases yet.", d).
		WithHint("Use PostgreSQL, MySQL, MariaDB or SQLite, or import a file.")
}

// tableOf reads a table; a view is refused.
func tableOf(ctx context.Context, sess driver.Session, schema, name string) (domain.TableDetail, error) {
	if views, err := sess.Meta().Objects(ctx, schema, domain.KindView); err == nil {
		for _, v := range views {
			if v.Name == name {
				return domain.TableDetail{}, errs.Newf(errs.NotSupported, "%q is a view; test data goes into tables.", name).WithDetail("field: table")
			}
		}
	}
	ref := domain.ObjectRef{Schema: schema, Name: name, Kind: domain.KindTable}
	detail, err := sess.Meta().Table(ctx, ref)
	if errs.CodeOf(err) == errs.NotFound {
		ref.Kind = domain.KindView
		if _, err2 := sess.Meta().Table(ctx, ref); err2 == nil {
			return detail, errs.Newf(errs.NotSupported, "%q is a view; test data goes into tables.", name).WithDetail("field: table")
		}
	}
	return detail, err
}

// buildPlan works out a run. Everything it asks the database is a SELECT.
func buildPlan(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, spec Spec, fixed map[string]int64) (*plan, error) {
	if err := spec.check(); err != nil {
		return nil, err
	}
	detail, err := tableOf(ctx, sess, spec.Schema, spec.Table)
	if err != nil {
		return nil, err
	}
	p := &plan{spec: spec, d: d, c: c, seed: uint64(spec.Seed), detail: detail, starts: map[string]int64{}, fixed: fixed} //nolint:gosec // a negative seed is a different seed
	p.sufW = suffixWidth(spec.Rows)
	p.sufPerm = newPerm(pow36(p.sufW), p.seed, 1<<40)

	byName := map[string]domain.ColumnInfo{}
	for _, ci := range detail.Columns {
		byName[ci.Name] = ci
	}
	rules := map[string]ColumnRule{}
	for _, r := range spec.Columns {
		if _, ok := byName[r.Column]; !ok {
			names := make([]string, len(detail.Columns))
			for i, ci := range detail.Columns {
				names[i] = ci.Name
			}
			return nil, invalid("columns", "The table has no column %q. Columns: %s.", r.Column, strings.Join(names, ", "))
		}
		rules[r.Column] = r
	}

	sets := keySets(detail)
	keyCols := map[string]bool{}
	for _, s := range sets {
		for _, n := range s {
			keyCols[n] = true
		}
	}
	enums, ranges, warns := parseChecks(detail)
	p.warnings = append(p.warnings, warns...)

	// Foreign keys first: their columns are chosen as a group.
	inGroup := map[string]*fkGroup{}
	for gi, fk := range detail.ForeignKeys {
		g, err := p.loadGroup(ctx, sess, fk, gi, byName, rules, inGroup)
		if err != nil {
			return nil, err
		}
		if g != nil {
			p.groups = append(p.groups, g)
		}
	}

	nullDefault := spec.nullRatio()
	written := map[string]*colPlan{}
	for _, ci := range detail.Columns {
		rule := rules[ci.Name]
		gen := rule.Generator
		if gen == "" {
			gen = "auto"
		}
		generated := ci.Generated != nil || ci.Identity == "always"
		if gen == "skip" || (gen == "auto" && (generated || ci.AutoIncrement || ci.Identity != "")) {
			reason := "left to the database"
			switch {
			case gen == "skip":
				reason = "skipped by rule"
			case ci.Generated != nil:
				reason = "generated column"
			case ci.Identity != "":
				reason = "identity column: the database numbers it"
			case ci.AutoIncrement:
				reason = "auto-increment: the database numbers it"
			}
			p.skipped = append(p.skipped, Skipped{ci.Name, reason})
			if gen == "skip" && !ci.Nullable && ci.Default == "" && !ci.AutoIncrement && !generated {
				p.warnings = append(p.warnings, "Column "+ci.Name+" is NOT NULL without a default and is skipped: the insert will fail.")
			}
			continue
		}
		if generated {
			return nil, invalid("columns", "Column %q is generated by the database and cannot be given values.", ci.Name)
		}
		cp := &colPlan{info: ci, ct: parseType(d, ci.TypeName), idx: len(p.cols), rule: rule, key: keyCols[ci.Name], grp: inGroup[ci.Name]}
		if cp.grp != nil {
			cp.pos = slices.Index(cp.grp.names, ci.Name)
		}
		p.cols = append(p.cols, cp)
		written[ci.Name] = cp
		cp.nullRatio = 0
		if ci.Nullable && !cp.key {
			cp.nullRatio = nullDefault
		}
		if rule.NullRatio != nil {
			cp.nullRatio = *rule.NullRatio
		}
		if !ci.Nullable {
			cp.nullRatio = 0
		}
		if r, ok := ranges[ci.Name]; ok {
			cp.lo, cp.hi, cp.hasLo, cp.hasHi = r.lo, r.hi, r.hasLo, r.hasHi
		}
		if cp.grp == nil {
			reason, err := p.choose(ctx, sess, cp, enums[ci.Name])
			if err != nil {
				return nil, err
			}
			if reason != "" { // no generator, and the database has a default: leave the column out
				p.cols = p.cols[:len(p.cols)-1]
				delete(written, ci.Name)
				p.skipped = append(p.skipped, Skipped{ci.Name, reason})
			}
		}
	}
	// Fill each group's column list in written order and settle its null ratio.
	for _, g := range p.groups {
		g.cols = g.cols[:0]
		for _, cp := range p.cols {
			if cp.grp == g {
				g.cols = append(g.cols, cp)
			}
		}
		g.nullRatio = nullDefault
		for _, cp := range g.cols {
			if !cp.info.Nullable || cp.key {
				g.nullRatio = 0
			}
		}
	}
	for _, g := range p.groups {
		if len(g.tuples) == 0 && len(g.cols) > 0 { // checked in loadGroup for NOT NULL; here every column is nullable
			g.nullRatio = 1
		}
	}

	if err := p.resolveUnique(sets, written); err != nil {
		return nil, err
	}
	for _, cp := range p.cols {
		if cp.grp != nil {
			continue
		}
		if err := p.build(ctx, sess, cp); err != nil {
			return nil, err
		}
	}
	if len(p.cols) == 0 {
		return nil, invalid("table", "There is no column to write: every column is left to the database.")
	}
	return p, nil
}

// keySets lists the column sets that must be unique: the primary key, unique constraints and unique indexes.
func keySets(t domain.TableDetail) [][]string {
	var sets [][]string
	add := func(cols []string) {
		if len(cols) == 0 {
			return
		}
		for _, s := range sets {
			if slices.Equal(s, cols) {
				return
			}
		}
		sets = append(sets, cols)
	}
	add(t.PrimaryKey)
	for _, u := range t.Uniques {
		add(u.Columns)
	}
	names := map[string]bool{}
	for _, c := range t.Columns {
		names[c.Name] = true
	}
	for _, ix := range t.Indexes {
		if !ix.Unique {
			continue
		}
		plain := true
		for _, n := range ix.Columns {
			plain = plain && names[n] // an expression index lists the expression, which is not a column
		}
		if plain {
			add(ix.Columns)
		}
	}
	return sets
}

// loadGroup reads the parent keys of a foreign key. It returns nil when a rule overrides one of the columns.
func (p *plan) loadGroup(ctx context.Context, sess driver.Session, fk domain.ForeignKey, gi int, byName map[string]domain.ColumnInfo, rules map[string]ColumnRule, inGroup map[string]*fkGroup) (*fkGroup, error) {
	allNullable := true
	for _, n := range fk.Columns {
		ci, ok := byName[n]
		if !ok {
			return nil, nil
		}
		if inGroup[n] != nil {
			return nil, nil // a column in two foreign keys follows the first
		}
		switch rules[n].Generator {
		case "", "auto", "fk":
		default:
			return nil, nil
		}
		if ci.Generated != nil || ci.Identity == "always" {
			return nil, nil
		}
		allNullable = allNullable && ci.Nullable
	}
	if len(fk.Columns) == 0 || len(fk.Columns) != len(fk.RefColumns) {
		return nil, nil
	}
	schema := fk.RefSchema
	if schema == "" {
		schema = p.spec.Schema
	}
	refs := make([]string, len(fk.RefColumns))
	for i, n := range fk.RefColumns {
		refs[i] = quoteIdent(p.d, n)
	}
	list := strings.Join(refs, ", ")
	rows, err := p.read(ctx, sess, "SELECT "+list+" FROM "+qualify(p.d, schema, fk.RefTable)+" ORDER BY "+list+" LIMIT "+strconv.Itoa(maxParentKeys))
	if err != nil {
		return nil, err
	}
	g := &fkGroup{names: fk.Columns, stream: 1<<20 + uint64(gi)*2} //nolint:gosec // gi is a small index
	for _, r := range rows {
		t := make([]string, len(r))
		skip := false
		for i, cell := range r {
			if cell.Kind == domain.CellNull {
				skip = true
			}
			t[i] = cell.String()
		}
		if !skip {
			g.tuples = append(g.tuples, t)
		}
	}
	if len(g.tuples) == 0 {
		if !allNullable {
			return nil, invalid("table", "Column %s has a foreign key to %s, which has no rows to point at. Fill %s first.",
				strings.Join(fk.Columns, ", "), fk.RefTable, fk.RefTable)
		}
		p.warnings = append(p.warnings, "Foreign key "+strings.Join(fk.Columns, ", ")+" points at "+fk.RefTable+", which is empty: the column stays NULL.")
	}
	if len(rows) >= maxParentKeys {
		p.warnings = append(p.warnings, "Foreign key "+strings.Join(fk.Columns, ", ")+": only the first "+strconv.Itoa(maxParentKeys)+" keys of "+fk.RefTable+" are used.")
	}
	g.d = dim{size: uint64(max(len(g.tuples), 1))} //nolint:gosec // a length
	seed, stream := p.seed, g.stream
	g.d.idx = func(row int64) uint64 { return at(seed, stream, row).intn(g.d.size) }
	for _, n := range fk.Columns {
		inGroup[n] = g
	}
	g.cols = make([]*colPlan, 0, len(fk.Columns))
	return g, nil
}

// fields returns the values of one row, one per written column.
func (p *plan) fields(row int64) []transfer.Field {
	out := make([]transfer.Field, len(p.cols))
	for k, c := range p.cols {
		if g := c.grp; g != nil {
			if g.nullRatio > 0 && at(p.seed, g.stream+1, row).float() < g.nullRatio {
				out[k] = transfer.Field{Null: true}
				continue
			}
			out[k] = transfer.Field{Text: g.tuples[g.d.idx(row)][c.pos]}
			continue
		}
		if c.nullRatio > 0 && at(p.seed, uint64(2*c.idx+1), row).float() < c.nullRatio { //nolint:gosec // small index
			out[k] = transfer.Field{Null: true}
			continue
		}
		out[k] = transfer.Field{Text: c.value(row)}
	}
	return out
}

func (p *plan) columns() []domain.ColumnInfo {
	out := make([]domain.ColumnInfo, len(p.cols))
	for i, c := range p.cols {
		out[i] = c.info
	}
	return out
}

// preview builds the answer of Preview: the plan and the first rows.
func (p *plan) preview() Preview {
	pv := Preview{Seed: p.spec.Seed, Rows: p.spec.Rows, Skipped: p.skipped, Warnings: p.warnings, Columns: []PreviewColumn{}, Sample: [][]*string{}}
	if pv.Skipped == nil {
		pv.Skipped = []Skipped{}
	}
	if pv.Warnings == nil {
		pv.Warnings = []string{}
	}
	for _, c := range p.cols {
		gen := c.gen
		if c.grp != nil {
			gen = "fk"
		}
		pv.Columns = append(pv.Columns, PreviewColumn{Name: c.info.Name, Type: c.info.TypeName, Generator: gen, Nullable: c.info.Nullable, Unique: c.unique, Note: c.note})
	}
	for i := range min(p.spec.Rows, PreviewRows) {
		row := p.fields(i)
		cells := make([]*string, len(row))
		for j, f := range row {
			if !f.Null {
				cells[j] = &row[j].Text
			}
		}
		pv.Sample = append(pv.Sample, cells)
	}
	return pv
}

// ---- checks

type bounds struct {
	lo, hi       int64
	hasLo, hasHi bool
}

var (
	listRe    = regexp.MustCompile(`(?is)(?:\bin\s*\(|=\s*any\s*\(\s*\(?\s*array\s*\[)(.*?)(?:\]|\))`)
	litRe     = regexp.MustCompile(`'((?:[^']|'')*)'`)
	numRe     = regexp.MustCompile(`^-?\d+$`)
	betwRe    = `(?is)\b%s\b\W*(?:::\w+)?\W*between\s+\(?(-?\d+)\)?\s+and\s+\(?(-?\d+)\)?`
	cmpRe     = `(?is)\b%s\b[\s)]*(?:::\w+(?:\s+\w+)*)?[\s)]*(>=|<=|>|<)\s*\(*\s*(-?\d+)`
	numListRe = regexp.MustCompile(`-?\d+`)
)

// parseChecks reads what it can from CHECK constraints: a list of allowed values (col IN (...)) and whole-number
// bounds. Anything else is named in the warnings, because the generator does not know about it.
func parseChecks(t domain.TableDetail) (enums map[string][]string, ranges map[string]bounds, warns []string) {
	enums, ranges = map[string][]string{}, map[string]bounds{}
	for _, ck := range t.Checks {
		expr, understood := strings.ReplaceAll(ck.Expression, `\'`, `'`), false // MySQL writes quotes as \'
		for _, col := range t.Columns {
			q := regexp.QuoteMeta(col.Name)
			ref := regexp.MustCompile(`(?is)["` + "`" + `]?\b` + q + `\b["` + "`" + `]?[\s)]*(?:::\w+(?:\s+\w+)*)?[\s)]*(?:=\s*any|in\b)`)
			if loc := ref.FindStringIndex(expr); loc != nil {
				if m := listRe.FindStringSubmatch(expr[loc[0]:]); m != nil {
					var vals []string
					for _, l := range litRe.FindAllStringSubmatch(m[1], -1) {
						vals = append(vals, strings.ReplaceAll(l[1], "''", "'"))
					}
					if len(vals) == 0 {
						vals = numListRe.FindAllString(m[1], -1)
					}
					if len(vals) > 0 {
						enums[col.Name], understood = vals, true
					}
				}
			}
			b := ranges[col.Name]
			if m := regexp.MustCompile(strings.Replace(betwRe, "%s", q, 1)).FindStringSubmatch(expr); m != nil {
				b.lo, _ = strconv.ParseInt(m[1], 10, 64)
				b.hi, _ = strconv.ParseInt(m[2], 10, 64)
				b.hasLo, b.hasHi, understood = true, true, true
			}
			for _, m := range regexp.MustCompile(strings.Replace(cmpRe, "%s", q, 1)).FindAllStringSubmatch(expr, -1) {
				n, _ := strconv.ParseInt(m[2], 10, 64)
				switch m[1] {
				case ">=":
					b.lo, b.hasLo = n, true
				case ">":
					b.lo, b.hasLo = n+1, true
				case "<=":
					b.hi, b.hasHi = n, true
				case "<":
					b.hi, b.hasHi = n-1, true
				}
				understood = true
			}
			if b.hasLo || b.hasHi {
				ranges[col.Name] = b
			}
		}
		if !understood {
			name := ck.Name
			if name == "" {
				name = ck.Expression
			}
			warns = append(warns, "Check constraint "+name+" is not understood by the generator; rows that break it will fail.")
		}
	}
	return enums, ranges, warns
}
