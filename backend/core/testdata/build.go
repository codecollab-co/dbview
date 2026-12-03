package testdata

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
)

// compatible says whether generator gen can fill a column of family f.
func compatible(gen string, f family) bool {
	switch gen {
	case "auto", "skip", "const", "enum", "fk":
		return true
	case "sequence":
		return f == famInt || f == famDecimal || f == famFloat || f == famText
	case "int", "decimal", "float":
		return f == famInt || f == famDecimal || f == famFloat || f == famText
	case "bool":
		return f == famBool || f == famText
	case "date", "timestamp":
		return f == famDate || f == famTimestamp || f == famText
	case "time":
		return f == famTime || f == famText
	case "uuid":
		return f == famUUID || f == famText
	case "ip":
		return f == famIP || f == famText
	case "json":
		return f == famJSON || f == famText
	case "bytes":
		return f == famBytes
	}
	return f == famText // word, sentence, name, email, ...
}

func autoGen(c *colPlan, name string) string {
	switch c.ct.fam {
	case famInt:
		return "int"
	case famDecimal:
		return "decimal"
	case famFloat:
		return "float"
	case famBool:
		return "bool"
	case famDate:
		return "date"
	case famTimestamp:
		return "timestamp"
	case famTime:
		return "time"
	case famUUID:
		return "uuid"
	case famJSON:
		return "json"
	case famBytes:
		return "bytes"
	case famIP:
		return "ip"
	case famText:
		for _, r := range nameRules {
			if r.re.MatchString(name) {
				return r.gen
			}
		}
		if c.key && (c.ct.length == 0 || c.ct.length >= 32) && (name == "id" || strings.HasSuffix(name, "_id")) {
			return "uuid"
		}
		if c.ct.length == 0 || c.ct.length >= 40 {
			return "text"
		}
		return "word"
	}
	return ""
}

// choose settles the generator of a column that is not part of a foreign key. A non-empty skip reason means the
// column has no generator but has a default, so it is left out.
func (p *plan) choose(ctx context.Context, sess driver.Session, c *colPlan, checkEnum []string) (skip string, err error) {
	name := strings.ToLower(c.info.Name)
	gen := c.rule.Generator
	if gen == "" {
		gen = "auto"
	}
	if gen == "fk" {
		return "", invalid("columns", "Column %q is not part of a foreign key.", c.info.Name)
	}
	if !compatible(gen, c.ct.fam) {
		return "", invalid("columns", "Column %q (%s): the %s generator does not make values for this type.", c.info.Name, c.info.TypeName, gen)
	}
	var vals []string
	if gen == "auto" {
		if c.ct.fam == famUnknown && p.d == domain.DialectPostgres {
			if labels := p.enumLabels(ctx, sess, c.info.TypeName); len(labels) > 0 {
				c.ct = coltype{fam: famEnum, choices: labels}
			}
		}
		switch {
		case len(checkEnum) > 0:
			gen, vals = "enum", checkEnum
			c.note = "values from a CHECK constraint"
		case c.ct.fam == famEnum:
			gen, vals = "enum", c.ct.choices
		default:
			gen = autoGen(c, name)
		}
		if gen == "" {
			p.warnings = append(p.warnings, "Column "+c.info.Name+" has type "+c.info.TypeName+", which has no generator.")
			if c.info.Nullable {
				c.gen, c.note, c.nullRatio = "null", "no generator for this type: always NULL", 1
				c.value = func(int64) string { return "" }
				return "", nil
			}
			if c.info.Default != "" {
				return "type " + c.info.TypeName + " has no generator: the database default is used", nil
			}
			return "", invalid("columns", "Column %q has type %s, which has no generator. Give it a value with a rule (generator const), or make it nullable.", c.info.Name, c.info.TypeName)
		}
	}
	switch gen {
	case "enum":
		if len(vals) == 0 {
			vals = c.rule.Values
		}
		if len(c.rule.Values) > 0 {
			vals = c.rule.Values
		}
	case "bool":
		vals = []string{"false", "true"}
	}
	c.gen = gen
	if len(vals) > 0 {
		c.vals = vals
		seed, stream := p.seed, uint64(2*c.idx) //nolint:gosec // small index
		d := &dim{size: uint64(len(vals))}
		d.idx = func(row int64) uint64 { return at(seed, stream, row).intn(d.size) }
		c.d = d
		c.value = func(row int64) string { return c.vals[c.d.idx(row)] }
	}
	return "", nil
}

// enumLabels reads the members of a PostgreSQL enum type by its name; it returns nil for any other type.
func (p *plan) enumLabels(ctx context.Context, sess driver.Session, typeName string) []string {
	n := strings.Trim(typeName[strings.LastIndex(typeName, ".")+1:], `"`)
	if n == "" || strings.ContainsAny(n, `'"\ `) {
		return nil
	}
	rows, err := p.read(ctx, sess, "SELECT e.enumlabel FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid WHERE t.typname = '"+n+"' ORDER BY e.enumsortorder")
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range rows {
		out = append(out, r[0].String())
	}
	return out
}

// carrier is true for a column that can be made unique one row at a time.
func (c *colPlan) carrier() bool {
	return c.grp == nil && c.d == nil && c.gen != "const" && c.gen != "null"
}

// mark makes a column unique over the run, or says why it cannot be.
func (p *plan) mark(c *colPlan) error {
	if c.unique {
		return nil
	}
	c.unique = true
	if c.nullRatio > 0 && c.key {
		c.nullRatio = 0
	}
	switch {
	case c.grp != nil:
		g := c.grp
		if int64(len(g.tuples)) < p.spec.Rows { //nolint:gosec // a length
			return invalid("rows", "Column %s must be unique, but %d parent rows can point at only %d child rows (%d asked for).",
				c.info.Name, len(g.tuples), len(g.tuples), p.spec.Rows)
		}
		pm, n := newPerm(uint64(len(g.tuples)), p.seed, g.stream), uint64(len(g.tuples)) //nolint:gosec // a length
		g.d.idx = func(row int64) uint64 { return pm.apply(uint64(row)) % n }            //nolint:gosec // row is never negative
	case c.d != nil:
		if int64(c.d.size) < p.spec.Rows { //nolint:gosec // a length
			return invalid("rows", "Column %s must be unique, but it can hold only %d distinct values (%d rows asked for).", c.info.Name, c.d.size, p.spec.Rows)
		}
		pm, n := newPerm(c.d.size, p.seed, uint64(2*c.idx)), c.d.size         //nolint:gosec // small index
		c.d.idx = func(row int64) uint64 { return pm.apply(uint64(row)) % n } //nolint:gosec // row is never negative
	case c.gen == "const" && p.spec.Rows > 1:
		return invalid("columns", "Column %s must be unique, but its generator is const.", c.info.Name)
	}
	return nil
}

// resolveUnique makes every primary key and unique constraint hold. A single column becomes unique itself. A
// composite key is made unique through one free column; when every column of it is a foreign key or a choice, the
// combinations are walked instead.
func (p *plan) resolveUnique(sets [][]string, written map[string]*colPlan) error {
	for _, set := range sets {
		var members []*colPlan
		for _, n := range set {
			if cp := written[n]; cp != nil {
				members = append(members, cp)
			}
		}
		if len(members) != len(set) {
			continue // the database fills one of the columns (or a rule leaves it out)
		}
		if len(members) == 1 {
			if err := p.mark(members[0]); err != nil {
				return err
			}
			continue
		}
		done := false
		for _, m := range members {
			done = done || m.unique
		}
		if done {
			continue
		}
		var carrier *colPlan
		for _, m := range members {
			if m.carrier() {
				carrier = m
			}
		}
		if carrier != nil {
			if err := p.mark(carrier); err != nil {
				return err
			}
			continue
		}
		if err := p.combine(members); err != nil {
			return err
		}
	}
	return nil
}

// combine walks the combinations of finite columns (and foreign keys) so each row gets its own.
func (p *plan) combine(members []*colPlan) error {
	var dims []*dim
	seen := map[*dim]bool{}
	names := make([]string, len(members))
	for i, m := range members {
		names[i] = m.info.Name
		d := m.d
		if m.grp != nil {
			d = &m.grp.d
		}
		if d != nil && !seen[d] {
			seen[d] = true
			dims = append(dims, d)
		}
	}
	total := uint64(1)
	for _, d := range dims {
		if d.size != 0 && total > (1<<62)/d.size {
			total = 1 << 62
			break
		}
		total *= max(d.size, 1)
	}
	if len(dims) == 0 || int64(min(total, 1<<62)) < p.spec.Rows { //nolint:gosec // capped above
		return invalid("rows", "The columns %s must be unique together, but they allow only %d combinations (%d rows asked for).",
			strings.Join(names, ", "), total, p.spec.Rows)
	}
	pm := newPerm(total, p.seed, 1<<41+uint64(members[0].idx)) //nolint:gosec // small index
	stride := uint64(1)
	for _, d := range dims {
		size, st := max(d.size, 1), stride
		d.idx = func(row int64) uint64 { return pm.apply(uint64(row)) / st % size } //nolint:gosec // row is never negative
		stride *= size
	}
	for _, m := range members {
		m.unique = true
		if m.key {
			m.nullRatio = 0
		}
	}
	return nil
}

// build makes the value function of a column.
func (p *plan) build(ctx context.Context, sess driver.Session, c *colPlan) error {
	if c.value != nil {
		return nil
	}
	rule, seed, stream := c.rule, p.seed, uint64(2*c.idx) //nolint:gosec // small index
	rows := p.spec.Rows
	switch c.gen {
	case "const":
		v := rule.Value
		c.value = func(int64) string { return v }
	case "int", "sequence":
		return p.buildInt(ctx, sess, c)
	case "decimal":
		return p.buildDecimal(ctx, sess, c)
	case "float":
		lo, hi := 0.0, 1000.0
		var err error
		if rule.Min != "" {
			if lo, err = strconv.ParseFloat(rule.Min, 64); err != nil {
				return invalid("columns", "Column %q: min %q is not a number.", c.info.Name, rule.Min)
			}
		}
		if rule.Max != "" {
			if hi, err = strconv.ParseFloat(rule.Max, 64); err != nil {
				return invalid("columns", "Column %q: max %q is not a number.", c.info.Name, rule.Max)
			}
		}
		if hi < lo || math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
			return invalid("columns", "Column %q: max is below min.", c.info.Name)
		}
		c.value = func(row int64) string {
			if c.unique {
				return itoa(int64(lo) + row)
			}
			return strconv.FormatFloat(lo+at(seed, stream, row).float()*(hi-lo), 'f', 3, 64)
		}
	case "date", "timestamp", "time":
		return p.buildTime(c)
	case "uuid":
		return p.buildUUID(c)
	case "json":
		c.value = func(row int64) string {
			r := at(seed, stream, row)
			id := r.between(1, 1_000_000)
			if c.unique {
				id = row + 1
			}
			return `{"id":` + itoa(id) + `,"tag":"` + r.pick(words) + `"}`
		}
	case "bytes":
		n := c.ct.length
		if n == 0 || (n > 16 && !c.ct.fixed) {
			n = 16
		}
		if c.unique && n < 8 && int64(math.Pow(256, float64(n))) < rows {
			return invalid("rows", "Column %s must be unique, but %d bytes hold fewer than %d values.", c.info.Name, n, rows)
		}
		pm := newPerm(1<<56, seed, stream)
		c.value = func(row int64) string {
			r := at(seed, stream, row)
			raw := make([]byte, n)
			for i := range raw {
				raw[i] = byte(r.u64())
			}
			if c.unique {
				u := pm.apply(uint64(row)) //nolint:gosec // row is never negative
				for i := 0; i < min(n, 7); i++ {
					raw[i] = byte(u >> (8 * i))
				}
			}
			return bytesText(raw)
		}
	case "email":
		return p.buildText(c, nil)
	default:
		gen, ok := textGens[c.gen]
		if !ok {
			return invalid("columns", "Column %q: no generator called %q.", c.info.Name, c.gen)
		}
		return p.buildText(c, gen)
	}
	return nil
}

// buildText makes text values; gen nil means e-mail. A unique column gets a fixed-width base-36 suffix.
func (p *plan) buildText(c *colPlan, gen textGen) error {
	seed, stream, length, w := p.seed, uint64(2*c.idx), c.ct.length, p.sufW //nolint:gosec // small index
	pm := p.sufPerm
	if c.unique {
		minLen := w
		if gen == nil {
			minLen = w + 14 // a@example.com plus the suffix
		}
		if length > 0 && length < minLen {
			return invalid("columns", "Column %q is %d characters long, too short for %d unique values (it needs at least %d).", c.info.Name, length, p.spec.Rows, minLen)
		}
	}
	c.value = func(row int64) string {
		r := at(seed, stream, row)
		if gen == nil {
			local, dom := emailGen(r)
			sfx := ""
			if c.unique {
				sfx = suffix(pm, row, w)
			}
			if length > 0 {
				room := length - len(sfx) - 1 - len(dom)
				if room < 1 {
					return fit(local+sfx+"@"+dom, length)
				}
				local = fit(local, room)
			}
			return local + sfx + "@" + dom
		}
		s := gen(r)
		if !c.unique {
			return fit(s, length)
		}
		sfx := suffix(pm, row, w)
		if length == 0 {
			return s + "-" + sfx
		}
		room := length - w - 1
		if room < 1 {
			return sfx
		}
		return fit(s, room) + "-" + sfx
	}
	return nil
}

func (p *plan) buildUUID(c *colPlan) error {
	seed, stream, length := p.seed, uint64(2*c.idx), c.ct.length //nolint:gosec // small index
	pm := newPerm(1<<62, seed, stream)
	if c.unique && length > 0 && length < 32 {
		return invalid("columns", "Column %q is %d characters long, too short for unique UUIDs (32 needed).", c.info.Name, length)
	}
	hi := at(seed, stream, -2).u64()
	c.value = func(row int64) string {
		var s string
		if c.unique {
			s = uuidText(hi, pm.apply(uint64(row))) //nolint:gosec // row is never negative
		} else {
			r := at(seed, stream, row)
			s = uuidText(r.u64(), r.u64())
		}
		if length > 0 && length < 36 {
			s = strings.ReplaceAll(s, "-", "")
		}
		return fit(s, length)
	}
	return nil
}

// intBounds returns the whole-number range of a column: the rule, else a check constraint, else the name, else 1 to 100000, always inside the type.
func (p *plan) intBounds(c *colPlan) (lo, hi int64, err error) {
	tmin, tmax := c.ct.min, c.ct.max
	if c.ct.fam != famInt {
		tmin, tmax = math.MinInt32, math.MaxInt32
	}
	lo, hi = 1, 100000
	name := strings.ToLower(c.info.Name)
	named := false
	for _, r := range intRules {
		if r.re.MatchString(name) {
			lo, hi, named = r.min, r.max, true
			break
		}
	}
	if (c.unique || c.gen == "sequence") && !named {
		hi = tmax // a key has no reason to stop at 100000
	}
	switch {
	case c.hasLo && !c.hasHi:
		lo, hi = c.lo, max(hi, c.lo+99999)
	case c.hasHi && !c.hasLo:
		lo, hi = min(lo, c.hi), c.hi
	case c.hasLo && c.hasHi:
		lo, hi = c.lo, c.hi
	}
	for _, o := range []struct {
		text string
		dst  *int64
		what string
	}{{c.rule.Min, &lo, "min"}, {c.rule.Max, &hi, "max"}} {
		if o.text == "" {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(o.text), 10, 64)
		if err != nil {
			return 0, 0, invalid("columns", "Column %q: %s %q is not a whole number.", c.info.Name, o.what, o.text)
		}
		*o.dst = n
	}
	if c.rule.Min != "" && c.rule.Max == "" && hi < lo {
		hi = lo + 99999
	}
	lo, hi = max(lo, tmin), min(hi, tmax)
	if lo > hi {
		return 0, 0, invalid("columns", "Column %q: the range %d to %d is empty for type %s.", c.info.Name, lo, hi, c.info.TypeName)
	}
	return lo, hi, nil
}

// maxOf reads the largest value of a column, for a unique number that continues after it. It returns ok false for an empty table.
func (p *plan) maxOf(ctx context.Context, sess driver.Session, c *colPlan) (int64, bool, error) {
	rows, err := p.read(ctx, sess, "SELECT MAX("+quoteIdent(p.d, c.info.Name)+") FROM "+qualify(p.d, p.spec.Schema, p.spec.Table))
	if err != nil || len(rows) == 0 || len(rows[0]) == 0 || rows[0][0].Kind == domain.CellNull {
		return 0, false, err
	}
	cell := rows[0][0]
	if cell.Kind == domain.CellInt {
		return cell.Int, true, nil
	}
	f, perr := strconv.ParseFloat(cell.String(), 64)
	if perr != nil {
		return 0, false, nil //nolint:nilerr // not a number (text key): nothing to continue after
	}
	return int64(math.Floor(f)), true, nil
}

func (p *plan) buildInt(ctx context.Context, sess driver.Session, c *colPlan) error {
	lo, hi, err := p.intBounds(c)
	if err != nil {
		return err
	}
	seed, stream := p.seed, uint64(2*c.idx) //nolint:gosec // small index
	if c.unique || c.gen == "sequence" {
		c.unique = true
		start, err := p.start(ctx, sess, c, lo, func(m int64) int64 { return m + 1 })
		if err != nil {
			return err
		}
		if start > hi || hi-start+1 < p.spec.Rows {
			return invalid("rows", "Column %s must be unique, but the range %d to %d leaves room for %d values (%d rows asked for).",
				c.info.Name, start, hi, max(hi-start+1, 0), p.spec.Rows)
		}
		c.value = func(row int64) string { return itoa(start + row) }
		return nil
	}
	c.value = func(row int64) string { return itoa(at(seed, stream, row).between(lo, hi)) }
	return nil
}

func (p *plan) buildDecimal(ctx context.Context, sess driver.Session, c *colPlan) error {
	scale := c.ct.scale
	if c.ct.fam != famDecimal {
		scale = 2
	}
	limit := int64(math.MaxInt64 / 4)
	if c.ct.prec > 0 && c.ct.prec-scale < 15 {
		limit = pow10(c.ct.prec) - 1 // the largest scaled number the type holds
	}
	name := strings.ToLower(c.info.Name)
	lo, hi := int64(0), int64(1000)*pow10(scale)
	if decimalName.MatchString(name) {
		lo, hi = pow10(scale), int64(10000)*pow10(scale)
	}
	if c.hasLo {
		lo = c.lo * pow10(scale)
		hi = max(hi, lo+int64(1000)*pow10(scale))
	}
	if c.hasHi {
		hi = c.hi * pow10(scale)
		lo = min(lo, hi)
	}
	for _, o := range []struct {
		text string
		dst  *int64
		what string
	}{{c.rule.Min, &lo, "min"}, {c.rule.Max, &hi, "max"}} {
		if o.text == "" {
			continue
		}
		n, err := parseScaled(o.text, scale)
		if err != nil {
			return invalid("columns", "Column %q: %s %v.", c.info.Name, o.what, err)
		}
		*o.dst = n
	}
	if c.rule.Min != "" && c.rule.Max == "" && hi < lo {
		hi = lo + int64(1000)*pow10(scale)
	}
	lo, hi = max(lo, -limit), min(hi, limit)
	if lo > hi {
		return invalid("columns", "Column %q: the range is empty for type %s.", c.info.Name, c.info.TypeName)
	}
	seed, stream := p.seed, uint64(2*c.idx) //nolint:gosec // small index
	if c.unique {
		start, err := p.start(ctx, sess, c, lo, func(m int64) int64 { return (m + 1) * pow10(scale) })
		if err != nil {
			return err
		}
		if start > hi || hi-start+1 < p.spec.Rows {
			return invalid("rows", "Column %s must be unique, but its range leaves room for fewer than %d values.", c.info.Name, p.spec.Rows)
		}
		c.value = func(row int64) string { return formatDecimal(start+row, scale) }
		return nil
	}
	c.value = func(row int64) string { return formatDecimal(at(seed, stream, row).between(lo, hi), scale) }
	return nil
}

func (p *plan) buildTime(c *colPlan) error {
	lo, hi := defaultFrom, defaultTo
	var err error
	if c.rule.Min != "" {
		if lo, err = parseTime(c.rule.Min); err != nil {
			return invalid("columns", "Column %q: min %v.", c.info.Name, err)
		}
	}
	if c.rule.Max != "" {
		if hi, err = parseTime(c.rule.Max); err != nil {
			return invalid("columns", "Column %q: max %v.", c.info.Name, err)
		}
	}
	if hi.Before(lo) {
		return invalid("columns", "Column %q: max is before min.", c.info.Name)
	}
	layout, unit := "2006-01-02 15:04:05", int64(1)
	switch c.ct.fam {
	case famDate:
		layout, unit = "2006-01-02", 86400
	case famTime:
		layout = "15:04:05"
		lo, hi = time.Unix(0, 0).UTC(), time.Unix(86399, 0).UTC()
	}
	if c.ct.fam == famText { // a text column holds the shape the generator names
		switch c.gen {
		case "date":
			layout, unit = "2006-01-02", 86400
		case "time":
			layout, lo, hi = "15:04:05", time.Unix(0, 0).UTC(), time.Unix(86399, 0).UTC()
		}
	}
	first := lo.Unix() / unit
	n := hi.Unix()/unit - first + 1
	seed, stream := p.seed, uint64(2*c.idx) //nolint:gosec // small index
	pm := newPerm(uint64(n), seed, stream)  //nolint:gosec // n is at least 1
	if c.unique && n < p.spec.Rows {
		return invalid("rows", "Column %s must be unique, but the date range holds %d values (%d rows asked for).", c.info.Name, n, p.spec.Rows)
	}
	c.value = func(row int64) string {
		var k int64
		if c.unique {
			k = int64(pm.apply(uint64(row))) //nolint:gosec // below n, row is never negative
		} else {
			k = at(seed, stream, row).between(0, n-1)
		}
		return time.Unix((first+k)*unit, 0).UTC().Format(layout)
	}
	return nil
}

// start is where a unique number column begins: the lowest allowed value, or after the largest one the table
// holds. A resumed run takes the value its first run kept, because by then the table holds that run's own rows.
func (p *plan) start(ctx context.Context, sess driver.Session, c *colPlan, lo int64, after func(max int64) int64) (int64, error) {
	if v, ok := p.fixed[c.info.Name]; ok {
		p.starts[c.info.Name] = v
		return v, nil
	}
	start := lo
	if c.rule.Min == "" {
		m, ok, err := p.maxOf(ctx, sess, c)
		if err != nil {
			return 0, err
		}
		if ok {
			start = max(start, after(m))
		}
	}
	p.starts[c.info.Name] = start
	return start, nil
}
