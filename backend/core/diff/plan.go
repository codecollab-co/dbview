package diff

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func (s *Service) plan(ctx context.Context, req PlanRequest) (Plan, ddl.BatchRequest, error) {
	if req.Direction == "" {
		req.Direction = ToTarget
	}
	if !req.Direction.Valid() {
		return Plan{}, ddl.BatchRequest{}, errs.Newf(errs.InvalidArgument, "Unknown direction %q.", req.Direction).WithDetail("field: direction").
			WithHint("Use " + string(ToTarget) + " or " + string(ToSource) + ".")
	}
	src, tgt, err := s.snapshots(ctx, req.Request)
	if err != nil {
		return Plan{}, ddl.BatchRequest{}, err
	}
	res, err := compare(src, tgt)
	if err != nil {
		return Plan{}, ddl.BatchRequest{}, err
	}
	apply, want, applyRef := tgt, src, req.Target
	if req.Direction == ToSource {
		apply, want, applyRef = src, tgt, req.Source
	}

	chosen, skipped, err := choose(res, req.Keys)
	if err != nil {
		return Plan{}, ddl.BatchRequest{}, err
	}
	b := builder{dir: req.Direction, apply: apply, want: want, items: chosen}
	if err := b.build(); err != nil {
		return Plan{}, ddl.BatchRequest{}, err
	}
	batch := ddl.BatchRequest{Connection: applyRef.Connection, Caller: req.Caller, Database: applyRef.Database, Schema: apply.Schema, Specs: b.specs, LateForeignKeys: b.late}
	p, err := s.ddl.PlanBatch(ctx, batch)
	if err != nil {
		return Plan{}, batch, err
	}
	p.Warnings = append(p.Warnings, b.warnings...)
	keys := make([]string, len(chosen))
	for i, it := range chosen {
		keys[i] = it.Key
	}
	p.Steps, p.Dependencies = nonNilSteps(p.Steps), nonNilDeps(p.Dependencies)
	return Plan{Plan: p, Direction: req.Direction, Applies: side(apply), Items: keys, Skipped: skipped}, batch, nil
}

func nonNilSteps(s []ddl.Step) []ddl.Step {
	if s == nil {
		return []ddl.Step{}
	}
	return s
}

func nonNilDeps(s []ddl.Dependency) []ddl.Dependency {
	if s == nil {
		return []ddl.Dependency{}
	}
	return s
}

// choose picks the items to plan: the keys given, or every item that has a plan. What cannot be planned is reported.
func choose(res Result, keys []string) (chosen []Item, skipped []Skipped, err error) {
	skipped = []Skipped{}
	by := byName(res.Items, func(i Item) string { return i.Key })
	pick := func(it Item) {
		if it.Plannable {
			chosen = append(chosen, it)
		} else {
			skipped = append(skipped, Skipped{Key: it.Key, Reason: it.Note})
		}
	}
	if len(keys) == 0 {
		for _, it := range res.Items {
			pick(it)
		}
		return chosen, skipped, nil
	}
	seen := map[string]bool{}
	for _, k := range keys {
		it, ok := by[k]
		if !ok {
			return nil, nil, errs.Newf(errs.NotFound, "The item %q is not a difference between the two schemas.", k).WithDetail("field: keys").
				WithHint("Compare again: the schemas may have changed since the list was made.")
		}
		if !seen[k] {
			seen[k] = true
			pick(it)
		}
	}
	return chosen, skipped, nil
}

type op int

const (
	opCreate op = iota
	opDrop
	opReplace
)

func opOf(dir Direction, status string) op {
	switch {
	case dir == ToTarget && status == Added, dir == ToSource && status == Removed:
		return opCreate
	case dir == ToTarget && status == Removed, dir == ToSource && status == Added:
		return opDrop
	}
	return opReplace
}

// builder turns the chosen items into specs, in an order the server accepts.
type builder struct {
	dir         Direction
	apply, want ddl.Snapshot
	items       []Item

	specs    []ddl.Spec
	late     []ddl.LateForeignKey
	warnings []string
}

func (b *builder) sqlite() bool { return b.apply.Dialect == domain.DialectSQLite }

func (b *builder) build() error {
	var (
		createT, dropT, alterT      []string
		dropTrig, dropView, dropRtn []Item
		putRtn, putView, putTrig    []Item
	)
	for _, it := range b.items {
		o := opOf(b.dir, it.Status)
		switch it.Kind {
		case KindTable:
			switch o {
			case opCreate:
				createT = append(createT, it.Name)
			case opDrop:
				dropT = append(dropT, it.Name)
			default:
				alterT = append(alterT, it.Name)
			}
		case KindView:
			switch o {
			case opDrop:
				dropView = append(dropView, it)
			default:
				putView = append(putView, withOp(it, o))
			}
		case KindFunction, KindProcedure:
			if o == opDrop {
				dropRtn = append(dropRtn, it)
			} else {
				putRtn = append(putRtn, withOp(it, o))
			}
		case KindTrigger:
			if o == opDrop {
				dropTrig = append(dropTrig, it)
			} else {
				putTrig = append(putTrig, withOp(it, o))
			}
		}
	}
	// PostgreSQL can only add columns to a view it replaces, so a changed view is dropped first and created last.
	// MySQL, MariaDB and SQLite replace it in one step.
	if b.apply.Dialect == domain.DialectPostgres {
		for i, it := range putView {
			if it.forced == opReplace {
				dropView = append(dropView, it)
				putView[i].forced = opCreate
			}
		}
	}

	if err := b.checkReferences(createT, dropT, alterT); err != nil {
		return err
	}

	drops := func() {
		for _, it := range dropTrig {
			b.specs = append(b.specs, b.dropSpec(it, ddl.Trigger))
		}
		for _, it := range b.sortViews(dropView, true) {
			b.specs = append(b.specs, ddl.Spec{Action: ddl.DropView, Name: it.Name})
		}
		for _, it := range dropRtn {
			b.specs = append(b.specs, b.dropSpec(it, ddl.RoutineKind(it.Kind)))
		}
	}
	// A SQLite table rebuild drops and creates again every view and trigger that depends on the table, as they are now,
	// so objects the plan removes go after the tables. The other databases need them out of the way first.
	if !b.sqlite() {
		drops()
	}
	b.tables(createT, dropT, alterT)
	if b.sqlite() {
		drops()
	}

	for _, it := range putRtn {
		b.specs = append(b.specs, b.putSpec(it))
	}
	for _, it := range b.sortViews(putView, false) {
		b.specs = append(b.specs, b.putSpec(it))
	}
	for _, it := range putTrig {
		b.specs = append(b.specs, b.putSpec(it))
	}
	if len(dropRtn)+len(putRtn)+len(putTrig) > 0 && (b.apply.Dialect == domain.DialectMySQL || b.apply.Dialect == domain.DialectMariaDB) {
		b.warnings = append(b.warnings, "DEFINER clauses are left out: routines and triggers are created with the connected user as their definer.")
	}
	if b.apply.Dialect == domain.DialectPostgres && b.apply.Schema != b.want.Schema && len(putRtn)+len(putTrig)+len(putView) > 0 {
		b.warnings = append(b.warnings, "The two schemas have different names: the schema name is rewritten in the definitions, but names inside function bodies are copied as written.")
	}
	return nil
}

// withOp marks a put item with the operation it needs.
func withOp(it Item, o op) Item { it.forced = o; return it }

// checkReferences refuses a plan whose foreign keys would point at a table that does not exist when the statement runs.
func (b *builder) checkReferences(createT, dropT, alterT []string) error {
	creating, dropping, altering := set(createT), set(dropT), set(alterT)
	exists := func(name string) bool {
		if creating[name] {
			return true
		}
		if dropping[name] {
			return false
		}
		return slices.ContainsFunc(b.apply.Tables, func(t ddl.Table) bool { return t.Name == name })
	}
	side := "target"
	if b.dir == ToSource {
		side = "source"
	}
	for _, name := range append(slices.Clone(createT), alterT...) {
		t := b.wantTable(name)
		for _, f := range t.ForeignKeys {
			if f.RefSchema == "" && !exists(f.RefTable) {
				return errs.Newf(errs.InvalidArgument, "The table %s points at %s, which would not exist on the %s.", name, f.RefTable, side).
					WithHint("Select " + f.RefTable + " too, or leave " + name + " out.")
			}
		}
	}
	for _, t := range b.apply.Tables {
		if dropping[t.Name] || altering[t.Name] {
			continue
		}
		for _, f := range t.ForeignKeys {
			if f.RefSchema == "" && dropping[f.RefTable] && f.RefTable != t.Name {
				return errs.Newf(errs.InvalidArgument, "Cannot drop %s: the table %s still points at it.", f.RefTable, t.Name).
					WithHint("Select " + t.Name + " too so its foreign key is removed first, or keep " + f.RefTable + ".")
			}
		}
	}
	return nil
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func (b *builder) wantTable(name string) ddl.Table {
	for _, t := range b.want.Tables {
		if t.Name == name {
			return t
		}
	}
	return ddl.Table{}
}

func (b *builder) applyTable(name string) ddl.Table {
	for _, t := range b.apply.Tables {
		if t.Name == name {
			return t
		}
	}
	return ddl.Table{}
}

// order sorts names so that each one comes after the names it depends on. Names in a cycle come out in name order and
// cut says which dependencies were ignored for them.
func order(names []string, deps map[string][]string) (sorted []string, cut map[string][]string) {
	remaining := set(names)
	cut = map[string][]string{}
	pending := slices.Clone(names)
	sort.Strings(pending)
	ready := func(n string) bool {
		for _, d := range deps[n] {
			if d != n && remaining[d] {
				return false
			}
		}
		return true
	}
	for len(pending) > 0 {
		pick := -1
		for i, n := range pending {
			if ready(n) {
				pick = i
				break
			}
		}
		if pick < 0 {
			pick = 0
			for _, d := range deps[pending[0]] {
				if d != pending[0] && remaining[d] {
					cut[pending[0]] = append(cut[pending[0]], d)
				}
			}
		}
		n := pending[pick]
		pending = slices.Delete(pending, pick, pick+1)
		delete(remaining, n)
		sorted = append(sorted, n)
	}
	return sorted, cut
}

func fkDeps(t ddl.Table, within map[string]bool) []string {
	var out []string
	for _, f := range t.ForeignKeys {
		if f.RefSchema == "" && within[f.RefTable] && f.RefTable != t.Name && !slices.Contains(out, f.RefTable) {
			out = append(out, f.RefTable)
		}
	}
	return out
}

// serialFor makes the source table's serial columns fit the target. A serial default names a sequence that the target does
// not have, so a column that is new there becomes an identity column; a column that exists on both sides keeps the
// target's form, so the plan does not turn one into the other.
func (b *builder) serialFor(want ddl.Table, cur *ddl.Table) ddl.Table {
	if b.apply.Dialect != domain.DialectPostgres {
		return want
	}
	want.Columns = slices.Clone(want.Columns)
	for i, c := range want.Columns {
		if !ddl.IsSerial(c) && !c.Identity {
			continue
		}
		have := -1
		if cur != nil {
			have = slices.IndexFunc(cur.Columns, func(x ddl.Column) bool { return x.Name == c.Name })
		}
		switch {
		case have < 0 && ddl.IsSerial(c):
			want.Columns[i].Identity, want.Columns[i].Default = true, ""
		case have >= 0 && (ddl.IsSerial(cur.Columns[have]) || cur.Columns[have].Identity):
			want.Columns[i].Identity, want.Columns[i].Default = cur.Columns[have].Identity, cur.Columns[have].Default
		}
	}
	return want
}

// tables adds the specs for tables: create (parents first), the alters that must come before a drop, the drops
// (children first) and the other alters.
func (b *builder) tables(createT, dropT, alterT []string) {
	creating := set(createT)
	deps := map[string][]string{}
	for _, n := range createT {
		deps[n] = fkDeps(b.wantTable(n), creating)
	}
	sorted, cut := order(createT, deps)
	for _, n := range sorted {
		t := b.wantTable(n)
		if c := cut[n]; len(c) > 0 && !b.sqlite() {
			// Two new tables point at each other: create this one without those keys and add them last.
			t.ForeignKeys = slices.Clone(t.ForeignKeys)
			t.ForeignKeys = slices.DeleteFunc(t.ForeignKeys, func(f ddl.ForeignKey) bool {
				if f.RefSchema == "" && slices.Contains(c, f.RefTable) {
					b.late = append(b.late, ddl.LateForeignKey{Table: n, Key: f})
					return true
				}
				return false
			})
		}
		t = b.serialFor(t, nil)
		b.specs = append(b.specs, ddl.Spec{Action: ddl.CreateTable, Table: &t})
	}

	dropping := set(dropT)
	var early, late []string // alters of kept tables that still point at a table being dropped, and the rest
	for _, n := range alterT {
		cur := b.applyTable(n)
		if len(fkDeps(cur, dropping)) > 0 {
			early = append(early, n)
		} else {
			late = append(late, n)
		}
	}
	sort.Strings(early)
	sort.Strings(late)
	alter := func(n string) {
		t := b.wantTable(n)
		cur := b.applyTable(n)
		t = b.serialFor(t, &cur)
		b.specs = append(b.specs, ddl.Spec{Action: ddl.AlterTable, Table: &t})
	}

	dropDeps := map[string][]string{}
	for _, n := range dropT {
		dropDeps[n] = fkDeps(b.applyTable(n), dropping)
	}
	dsorted, dcut := order(dropT, dropDeps)
	// A cycle between dropped tables: remove the keys that close it first.
	for _, n := range dsorted {
		c := dcut[n]
		if len(c) == 0 || b.sqlite() {
			continue
		}
		t := b.applyTable(n)
		t.ForeignKeys = slices.DeleteFunc(slices.Clone(t.ForeignKeys), func(f ddl.ForeignKey) bool { return f.RefSchema == "" && slices.Contains(c, f.RefTable) })
		b.specs = append(b.specs, ddl.Spec{Action: ddl.AlterTable, Table: &t})
	}
	for _, n := range early {
		alter(n)
	}
	for i := len(dsorted) - 1; i >= 0; i-- {
		b.specs = append(b.specs, ddl.Spec{Action: ddl.DropTable, Name: dsorted[i]})
	}
	for _, n := range late {
		alter(n)
	}
}

// sortViews orders views so that a view comes after the views its text mentions (reversed for drops).
func (b *builder) sortViews(items []Item, drop bool) []Item {
	names := make([]string, len(items))
	text := map[string]string{}
	by := map[string]Item{}
	snap := b.want
	if drop {
		snap = b.apply
	}
	for i, it := range items {
		names[i], by[it.Name] = it.Name, it
		for _, v := range snap.Views {
			if v.Name == it.Name {
				text[it.Name] = v.Select
			}
		}
	}
	deps := map[string][]string{}
	for _, n := range names {
		for _, m := range names {
			if m != n && regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(m)+`\b`).MatchString(text[n]) {
				deps[n] = append(deps[n], m)
			}
		}
	}
	sorted, _ := order(names, deps)
	out := make([]Item, len(sorted))
	for i, n := range sorted {
		if drop {
			out[len(sorted)-1-i] = by[n]
		} else {
			out[i] = by[n]
		}
	}
	return out
}

// dropSpec drops a routine or trigger on the apply side.
func (b *builder) dropSpec(it Item, kind ddl.RoutineKind) ddl.Spec {
	return ddl.Spec{Action: ddl.DropRoutine, Routine: kind, Name: it.Name, Arguments: it.Arguments, OnTable: it.Table}
}

// definition finds the wanted definition of an item among the other side's objects.
func (b *builder) definition(it Item) ddl.Definition {
	var list []ddl.Definition
	switch it.Kind {
	case KindView:
		list = b.want.Views
	case KindTrigger:
		list = b.want.Triggers
	default:
		list = b.want.Routines
	}
	for _, d := range list {
		if d.Name == it.Name && d.Arguments == it.Arguments && (it.Kind != KindTrigger || d.Table == it.Table) && (it.Kind == KindView || it.Kind == KindTrigger || d.Kind == it.Kind) {
			return d
		}
	}
	return ddl.Definition{}
}

// localize makes a definition fit the schema it will be created in.
func (b *builder) localize(text string) string {
	text = clean(b.want, text)
	switch b.apply.Dialect {
	case domain.DialectMySQL, domain.DialectMariaDB:
		return stripSchema(text, b.want.Schema)
	case domain.DialectPostgres:
		if b.want.Schema != b.apply.Schema {
			q := regexp.QuoteMeta(b.want.Schema)
			re := regexp.MustCompile("(^|[^\\w\"`.])(\"" + q + "\"|" + q + ")\\.")
			return re.ReplaceAllString(text, "${1}\""+strings.ReplaceAll(b.apply.Schema, `"`, `""`)+"\".")
		}
	}
	return text
}

// putSpec creates or replaces a view, routine or trigger from the other side's definition.
func (b *builder) putSpec(it Item) ddl.Spec {
	def := b.definition(it)
	create := it.forced == opCreate
	switch it.Kind {
	case KindView:
		a := ddl.ReplaceView
		if create {
			a = ddl.CreateView
		}
		return ddl.Spec{Action: a, Name: it.Name, Definition: b.localize(def.Select)}
	case KindTrigger:
		a := ddl.ReplaceRoutine
		if create {
			a = ddl.CreateRoutine
		}
		return ddl.Spec{Action: a, Routine: ddl.Trigger, Name: it.Name, OnTable: def.Table, Definition: b.localize(def.SQL)}
	}
	a := ddl.ReplaceRoutine
	if create {
		a = ddl.CreateRoutine
	}
	return ddl.Spec{Action: a, Routine: ddl.RoutineKind(it.Kind), Name: it.Name, Arguments: def.Arguments, Definition: b.localize(def.SQL)}
}
