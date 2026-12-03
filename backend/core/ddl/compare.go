package ddl

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// This file is the part of the package the schema compare (core/diff) builds on: a read of a whole schema, the
// comparison of two tables with the same rules Plan uses to alter one (so a plan and a compare never disagree), and
// a plan made of several specs that is applied as one.

// Batch is the action of a plan that holds several changes.
const Batch Action = "batch"

// Snapshot is the structure of one schema, as the compare reads it.
type Snapshot struct {
	Connection string            `json:"connection"`
	Dialect    domain.Dialect    `json:"dialect"`
	Server     driver.ServerInfo `json:"server"`
	Database   string            `json:"database,omitempty"`
	Schema     string            `json:"schema"`
	// Tables are in the relative form (a reference into the table's own schema carries no schema), sorted by name.
	Tables    []Table      `json:"tables"`
	Views     []Definition `json:"views"`
	Routines  []Definition `json:"routines"`
	Triggers  []Definition `json:"triggers"`
	Sequences []Sequence   `json:"sequences"`
}

// Sequence is a sequence and the text that creates it (empty when the database cannot produce it).
type Sequence struct {
	Name string `json:"name"`
	SQL  string `json:"sql,omitempty"`
}

// Snapshot reads the tables, views, routines, triggers and sequences of one schema over one read-only session.
func (s *Service) Snapshot(ctx context.Context, connection, database, schema string) (Snapshot, error) {
	c, d, sess, err := s.open(ctx, connection, database, conn.ReadOnly())
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = sess.Close() }()
	info, err := sess.ServerInfo(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	r := Reader{Sess: sess, Dialect: d}
	e, err := s.newEnv(ctx, r, info, Spec{Action: AlterTable, Schema: schema})
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Connection: c.Name, Dialect: d, Server: info, Database: e.db, Schema: e.schema,
		Tables: []Table{}, Views: []Definition{}, Routines: []Definition{}, Triggers: []Definition{}, Sequences: []Sequence{}}

	meta := sess.Meta()
	refs, err := meta.Objects(ctx, e.schema, domain.KindTable)
	if err != nil {
		return snap, err
	}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return snap, err
		}
		t, ok, err := s.in.Table(ctx, r, e.schema, ref.Name)
		if err != nil {
			return snap, err
		}
		if ok {
			snap.Tables = append(snap.Tables, normalizeActual(d, e.schema, t))
		}
	}
	sort.Slice(snap.Tables, func(i, j int) bool { return snap.Tables[i].Name < snap.Tables[j].Name })

	read := func(kind string) ([]Definition, error) {
		if d == domain.DialectSQLite && kind != "view" && kind != "trigger" {
			return nil, nil
		}
		list, err := listObjects(ctx, r, e.schema, kind)
		if err != nil {
			return nil, err
		}
		out := make([]Definition, 0, len(list))
		for _, o := range list {
			def, err := getDefinition(ctx, r, e.schema, kind, o.Name, o.Arguments, o.Table)
			if err != nil {
				return nil, err
			}
			out = append(out, def)
		}
		return out, nil
	}
	if snap.Views, err = read("view"); err != nil {
		return snap, err
	}
	for _, kind := range []string{"function", "procedure"} {
		defs, err := read(kind)
		if err != nil {
			return snap, err
		}
		snap.Routines = append(snap.Routines, defs...)
	}
	if snap.Triggers, err = read("trigger"); err != nil {
		return snap, err
	}

	seqs, err := meta.Objects(ctx, e.schema, domain.KindSequence)
	if err != nil && errs.CodeOf(err) != errs.NotSupported {
		return snap, err
	}
	for _, ref := range seqs {
		if ownedSequence(snap.Tables, ref.Name) {
			continue // the sequence of a serial or identity column belongs to the table
		}
		sq := Sequence{Name: ref.Name}
		if text, err := meta.DDL(ctx, ref); err == nil {
			sq.SQL = strings.TrimSpace(text)
		} else if errs.CodeOf(err) != errs.NotSupported && errs.CodeOf(err) != errs.NotFound {
			return snap, err
		}
		snap.Sequences = append(snap.Sequences, sq)
	}
	return snap, nil
}

// ownedSequence reports whether a table column fills itself from the sequence.
func ownedSequence(tables []Table, name string) bool {
	for _, t := range tables {
		for _, c := range t.Columns {
			if strings.Contains(c.Default, name) || c.Identity && name == t.Name+"_"+c.Name+"_seq" {
				return true
			}
		}
	}
	return false
}

// Change is one difference inside a table, seen from the table `cur` towards the table `want`: added means want has
// it and cur does not.
type Change struct {
	// Part is column, primary_key, unique, check, foreign_key, index, comment, engine or charset.
	Part string `json:"part"`
	Name string `json:"name,omitempty"`
	// Op is added, removed or changed.
	Op string `json:"op"`
	// Cur and Want describe the part on each side ("" when that side has none).
	Cur    string `json:"cur,omitempty"`
	Want   string `json:"want,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// CompareTables lists what differs between two tables with the rules Plan uses for alter_table, so a table that
// CompareTables reports as equal gets an empty plan and the other way round. Both tables are in the relative form
// Snapshot returns.
func CompareTables(d domain.Dialect, curSchema string, cur Table, wantSchema string, want Table) ([]Change, error) {
	w, _, err := normalize(d, wantSchema, want)
	if err != nil {
		return nil, err
	}
	c := normalizeActual(d, curSchema, cur)
	if d == domain.DialectPostgres { // a serial column and an identity column do the same job: they are not a difference
		w, c = FoldSerial(w), FoldSerial(c)
	}
	return describe(d, c, w, diffTables(d, c, w)), nil
}

func colText(c Column) string {
	s := c.Native
	if c.NotNull {
		s += " NOT NULL"
	}
	if c.Default != "" {
		s += " DEFAULT " + c.Default
	}
	if c.Identity {
		s += " AUTO"
	}
	return s
}

func listText(xs []string) string { return "(" + strings.Join(xs, ", ") + ")" }

func fkText(f ForeignKey) string {
	s := listText(f.Columns) + " -> " + f.RefTable + listText(f.RefColumns)
	if f.RefSchema != "" {
		s = listText(f.Columns) + " -> " + f.RefSchema + "." + f.RefTable + listText(f.RefColumns)
	}
	for _, a := range []struct{ on, v string }{{"DELETE", f.OnDelete}, {"UPDATE", f.OnUpdate}} {
		if v := upperAction(a.v); v != "NO ACTION" {
			s += " ON " + a.on + " " + v
		}
	}
	return s
}

func indexText(x Index) string {
	s := listText(x.Columns)
	if x.Unique {
		s = "UNIQUE " + s
	}
	if m := methodKey(x.Method); m != "btree" {
		s += " USING " + m
	}
	return s
}

// pairChanges turns the drop and add lists of one kind of part into changes: the same name on both sides is a change.
func pairChanges[T any](part string, drop, add []T, name func(T) string, text func(T) string) []Change {
	var out []Change
	dropped := map[string]T{}
	for _, x := range drop {
		dropped[name(x)] = x
	}
	for _, x := range add {
		if old, ok := dropped[name(x)]; ok && name(x) != "" {
			out = append(out, Change{Part: part, Name: name(x), Op: "changed", Cur: text(old), Want: text(x)})
			delete(dropped, name(x))
			continue
		}
		out = append(out, Change{Part: part, Name: name(x), Op: "added", Want: text(x)})
	}
	for _, x := range drop {
		if _, ok := dropped[name(x)]; ok || name(x) == "" {
			out = append(out, Change{Part: part, Name: name(x), Op: "removed", Cur: text(x)})
		}
	}
	return out
}

func describe(d domain.Dialect, cur, want Table, df tableDiff) []Change {
	var out []Change
	if df.commentChanged {
		out = append(out, Change{Part: "comment", Op: "changed", Cur: cur.Comment, Want: want.Comment})
	}
	if df.engineChanged {
		out = append(out, Change{Part: "engine", Op: "changed", Cur: cur.Engine, Want: want.Engine})
	}
	if df.charsetChanged {
		out = append(out, Change{Part: "charset", Op: "changed", Cur: cur.Charset + " " + cur.Collation, Want: want.Charset + " " + want.Collation})
	}
	for _, c := range df.adds {
		out = append(out, Change{Part: "column", Name: c.Name, Op: "added", Want: colText(c)})
	}
	for _, c := range df.drops {
		out = append(out, Change{Part: "column", Name: c.Name, Op: "removed", Cur: colText(c)})
	}
	for _, ch := range df.changes {
		var what []string
		for _, f := range []struct {
			on   bool
			name string
		}{{ch.typ, "type"}, {ch.nullable, "nullability"}, {ch.def, "default"}, {ch.identity, "auto-increment"}, {ch.comment, "comment"}} {
			if f.on {
				what = append(what, f.name)
			}
		}
		out = append(out, Change{Part: "column", Name: ch.want.Name, Op: "changed", Cur: colText(ch.cur), Want: colText(ch.want), Detail: strings.Join(what, ", ")})
	}
	pk := func(p *PrimaryKey) string { return listText(p.Columns) }
	switch {
	case df.pkDrop != nil && df.pkAdd != nil:
		out = append(out, Change{Part: "primary_key", Op: "changed", Cur: pk(df.pkDrop), Want: pk(df.pkAdd)})
	case df.pkAdd != nil:
		out = append(out, Change{Part: "primary_key", Op: "added", Want: pk(df.pkAdd)})
	case df.pkDrop != nil:
		out = append(out, Change{Part: "primary_key", Op: "removed", Cur: pk(df.pkDrop)})
	}
	out = append(out, pairChanges("unique", df.uqDrop, df.uqAdd, func(u Unique) string { return u.Name }, func(u Unique) string { return listText(u.Columns) })...)
	out = append(out, pairChanges("check", df.ckDrop, df.ckAdd, func(c Check) string { return c.Name }, func(c Check) string { return c.Expr })...)
	out = append(out, pairChanges("foreign_key", df.fkDrop, df.fkAdd, func(f ForeignKey) string { return f.Name }, fkText)...)
	out = append(out, pairChanges("index", df.ixDrop, df.ixAdd, func(x Index) string { return x.Name }, indexText)...)
	_ = d
	return out
}

// LateForeignKey is a foreign key added with ALTER TABLE after every other step, so two new tables that point at each
// other can be created in either order.
type LateForeignKey struct {
	Table string     `json:"table"`
	Key   ForeignKey `json:"key"`
}

// BatchRequest asks for one plan made of several specs. Every spec is planned against the schema as it is now, in the
// order given, and their steps run in that order inside one transaction where the database has transactional DDL.
type BatchRequest struct {
	Connection string // name or id
	Caller     guard.Caller
	Database   string
	Schema     string
	Specs      []Spec
	// LateForeignKeys run after the specs.
	LateForeignKeys []LateForeignKey
}

// PlanBatch plans several changes as one. Nothing runs.
func (s *Service) PlanBatch(ctx context.Context, req BatchRequest) (Plan, error) {
	p, _, err := s.planBatch(ctx, req)
	return p, err
}

func (s *Service) planBatch(ctx context.Context, req BatchRequest) (Plan, domain.Connection, error) {
	c, d, sess, err := s.open(ctx, req.Connection, req.Database, conn.ReadOnly())
	if err != nil {
		return Plan{}, c, err
	}
	defer func() { _ = sess.Close() }()
	info, err := sess.ServerInfo(ctx)
	if err != nil {
		return Plan{}, c, err
	}
	r := Reader{Sess: sess, Dialect: d}
	base, err := s.newEnv(ctx, r, info, Spec{Action: AlterTable, Schema: req.Schema})
	if err != nil {
		return Plan{}, c, err
	}
	var all built
	gone := map[string]bool{}
	own := 0 // specs that carry their own transaction (a SQLite table rebuild)
	for _, sp := range req.Specs {
		if sp.Schema == "" {
			sp.Schema = req.Schema
		}
		if err := validateSpec(sp); err != nil {
			return Plan{}, c, err
		}
		e, err := s.newEnv(ctx, r, info, sp)
		if err != nil {
			return Plan{}, c, err
		}
		e.gone = gone
		b, err := e.build(ctx, sp.Action)
		if err != nil {
			return Plan{}, c, err
		}
		if sp.Action == DropView {
			gone[sp.Name] = true
		}
		all.steps = append(all.steps, b.steps...)
		all.warnings = append(all.warnings, b.warnings...)
		for _, dep := range b.deps {
			if !slices.Contains(all.deps, dep) {
				all.deps = append(all.deps, dep)
			}
		}
		all.noTx = all.noTx || b.noTx
		if b.tx {
			own++
		}
	}
	for _, lf := range req.LateForeignKeys {
		f := lf.Key
		f.OnDelete, f.OnUpdate = upperAction(f.OnDelete), upperAction(f.OnUpdate)
		all.steps = append(all.steps, Step{
			SQL:     "ALTER TABLE " + qualified(d, base.schema, lf.Table) + " ADD " + fkSQL(d, base.schema, f),
			Purpose: "Add the foreign key " + f.Name + " to " + lf.Table + " (after the tables it points at exist).",
			Risks:   []Risk{risk(LevelInfo, RiskDependency, "Existing rows must already match the referenced table.")}})
	}
	all.tx = own > 0
	p, err := s.finish(Plan{Action: Batch, Connection: c.Name, Database: base.db, Schema: base.schema, Dialect: d, Server: info}, all, c, req.Caller)
	if err != nil {
		return Plan{}, c, err
	}
	if own > 1 || own == 1 && len(req.Specs)+len(req.LateForeignKeys) > 1 {
		// Each rebuild has its own BEGIN and COMMIT, so the batch as a whole is not one transaction.
		p.Transactional = false
		p.Warnings = append(p.Warnings, "SQLite rebuilds a table in its own transaction: if a later step fails, the earlier tables stay changed.")
		p.Fingerprint = fingerprint(p)
	}
	return p, c, nil
}

// ApplyBatchRequest runs a batch plan the person reviewed.
type ApplyBatchRequest struct {
	BatchRequest
	Approved    bool
	Fingerprint string
}

// ApplyBatch plans the batch again, refuses a plan that is not the reviewed one, and runs it like Apply does.
func (s *Service) ApplyBatch(ctx context.Context, req ApplyBatchRequest) (Applied, error) {
	if req.Fingerprint == "" {
		return Applied{}, errs.New(errs.InvalidArgument, "Plan first: Apply needs the fingerprint of the plan that was reviewed.").WithDetail("field: fingerprint").
			WithHint("Build the plan, read the statements, then apply with the fingerprint it returned.")
	}
	p, c, err := s.planBatch(ctx, req.BatchRequest)
	if err != nil {
		return Applied{}, err
	}
	out := Applied{Plan: p, Steps: []StepResult{}}
	if p.Fingerprint != req.Fingerprint {
		return out, errs.New(errs.Conflict, "The plan is not the one that was reviewed: the schema changed in between.").
			WithNextAction("replan").WithHint("Build the plan again and review the new statements.")
	}
	return s.run(ctx, c, req.Caller, req.Database, p, req.Approved, out)
}

// String names a change for logs and tests.
func (c Change) String() string { return fmt.Sprintf("%s %s %s", c.Op, c.Part, c.Name) }

// IsSerial reports a PostgreSQL column whose default takes its value from a sequence (what `serial` creates).
func IsSerial(c Column) bool {
	return !c.Identity && strings.HasPrefix(strings.ToLower(c.Default), "nextval(")
}

// FoldSerial returns the table with every serial column written as an identity column.
func FoldSerial(t Table) Table {
	t.Columns = slices.Clone(t.Columns)
	for i, c := range t.Columns {
		if IsSerial(c) {
			t.Columns[i].Identity, t.Columns[i].Default = true, ""
		}
	}
	return t
}
