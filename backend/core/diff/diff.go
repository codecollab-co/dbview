// Package diff compares two schemas of the same database family and turns the differences into a migration plan.
//
// The comparison of tables uses the rules of core/ddl (the same code that decides what an alter_table has to do), so a
// table reported as equal has an empty plan and the plan of a different one, once applied, leaves no difference.
// Views, routines, triggers and sequences are compared by their definition text. The plan is made by core/ddl too:
// every item becomes a ddl.Spec and the whole list is planned and applied as one batch, through the Guard.
package diff

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// Ref points at one schema on one connection. Database is another database of the same server (empty: the
// connection's own); Schema is empty for the default schema (in MySQL and MariaDB a schema is a database, so Schema
// names it).
type Ref struct {
	Connection string `json:"connection"`
	Database   string `json:"database,omitempty"`
	Schema     string `json:"schema,omitempty"`
}

// Item kinds.
const (
	KindTable     = "table"
	KindView      = "view"
	KindFunction  = "function"
	KindProcedure = "procedure"
	KindTrigger   = "trigger"
	KindSequence  = "sequence"
)

// Statuses, seen from the source towards the target: added means the source has it and the target does not.
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// Item is one object that is not the same on both sides.
type Item struct {
	// Key identifies the item to Plan: kind and name, for example table:orders or trigger:audit@orders.
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Table     string `json:"table,omitempty"` // a trigger's table
	Arguments string `json:"arguments,omitempty"`
	Status    string `json:"status"`
	// Changes lists what differs inside a table (empty for the other kinds).
	Changes []ddl.Change `json:"changes"`
	// Source and Target are the two definitions: the CREATE text of a view, routine, trigger or sequence ("" when that
	// side lacks it).
	Source string `json:"source,omitempty"`
	Target string `json:"target,omitempty"`
	// SourceTable and TargetTable are the two table definitions, for the side-by-side view.
	SourceTable *ddl.Table `json:"sourceTable,omitempty"`
	TargetTable *ddl.Table `json:"targetTable,omitempty"`
	// Plannable is false for what DBView compares but cannot write a change for; Note says why.
	Plannable bool   `json:"plannable"`
	Note      string `json:"note,omitempty"`

	forced op // set while a plan is built: what a view, routine or trigger needs on the apply side
}

// Side describes one side of a result.
type Side struct {
	Connection string         `json:"connection"`
	Dialect    domain.Dialect `json:"dialect"`
	Server     string         `json:"server"`
	Database   string         `json:"database,omitempty"`
	Schema     string         `json:"schema"`
	Tables     int            `json:"tables"`
}

// Counts sums a result up.
type Counts struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
	// Same is the number of objects that are equal on both sides.
	Same int `json:"same"`
}

// Result is what Compare returns.
type Result struct {
	Source    Side   `json:"source"`
	Target    Side   `json:"target"`
	Items     []Item `json:"items"`
	Counts    Counts `json:"counts"`
	Identical bool   `json:"identical"`
	// Notes are things to know about the comparison (what it leaves out).
	Notes []string `json:"notes"`
}

// Service compares schemas and plans the migration.
type Service struct {
	conns *conn.Service
	ddl   *ddl.Service
}

// New returns a Service. ddl is the schema-change service that plans and applies; pass the one with history attached.
func New(conns *conn.Service, d *ddl.Service) *Service { return &Service{conns: conns, ddl: d} }

// Request names the two sides.
type Request struct {
	Source Ref `json:"source"`
	Target Ref `json:"target"`
}

// sameDialect refuses a comparison across database families.
func (s *Service) sameDialect(ctx context.Context, a, b Ref) error {
	dialect := func(r Ref) (domain.Dialect, error) {
		c, err := s.conns.Resolve(ctx, r.Connection)
		if err != nil {
			return "", err
		}
		return s.conns.Dialect(c)
	}
	da, err := dialect(a)
	if err != nil {
		return err
	}
	db, err := dialect(b)
	if err != nil {
		return err
	}
	if da != db {
		return errs.Newf(errs.NotSupported, "Cannot compare a %s schema with a %s schema.", da, db).
			WithHint("Types, defaults and SQL differ between database families, so a plan would not be safe. Compare two schemas of the same kind.")
	}
	return nil
}

func (s *Service) snapshots(ctx context.Context, req Request) (src, tgt ddl.Snapshot, err error) {
	if err = s.sameDialect(ctx, req.Source, req.Target); err != nil {
		return
	}
	if src, err = s.ddl.Snapshot(ctx, req.Source.Connection, req.Source.Database, req.Source.Schema); err != nil {
		return
	}
	tgt, err = s.ddl.Snapshot(ctx, req.Target.Connection, req.Target.Database, req.Target.Schema)
	return
}

// Compare reads both schemas and lists what differs.
func (s *Service) Compare(ctx context.Context, req Request) (Result, error) {
	src, tgt, err := s.snapshots(ctx, req)
	if err != nil {
		return Result{}, err
	}
	return compare(src, tgt)
}

func side(s ddl.Snapshot) Side {
	return Side{Connection: s.Connection, Dialect: s.Dialect, Server: s.Server.Product + " " + s.Server.Version, Database: s.Database, Schema: s.Schema, Tables: len(s.Tables)}
}

func compare(src, tgt ddl.Snapshot) (Result, error) {
	res := Result{Source: side(src), Target: side(tgt), Items: []Item{}, Notes: []string{}}
	d := src.Dialect
	add := func(it Item) {
		res.Items = append(res.Items, it)
		switch it.Status {
		case Added:
			res.Counts.Added++
		case Removed:
			res.Counts.Removed++
		default:
			res.Counts.Changed++
		}
	}

	st, tt := byName(src.Tables, func(t ddl.Table) string { return t.Name }), byName(tgt.Tables, func(t ddl.Table) string { return t.Name })
	for _, name := range union(st, tt) {
		s, inS := st[name]
		t, inT := tt[name]
		it := Item{Key: KindTable + ":" + name, Kind: KindTable, Name: name, Plannable: true, Changes: []ddl.Change{}}
		switch {
		case inS && !inT:
			it.Status, it.SourceTable = Added, &s
		case !inS && inT:
			it.Status, it.TargetTable = Removed, &t
		default:
			ch, err := ddl.CompareTables(d, tgt.Schema, t, src.Schema, s)
			if err != nil {
				return res, err
			}
			if len(ch) == 0 {
				res.Counts.Same++
				continue
			}
			it.Status, it.Changes, it.SourceTable, it.TargetTable = Changed, ch, &s, &t
		}
		add(it)
	}

	text := func(sn ddl.Snapshot, def ddl.Definition) string { return clean(sn, def.SQL) }
	// A view is compared by its SELECT: the CREATE text differs in quoting and in the name the server writes.
	same := func(a, b ddl.Definition, sa, sb ddl.Snapshot) bool {
		if a.Kind == KindView {
			return norm(sa, a.Select) == norm(sb, b.Select)
		}
		return norm(sa, a.SQL) == norm(sb, b.SQL)
	}
	defs := func(kind string, sd, td []ddl.Definition, key func(ddl.Definition) string) {
		sm, tm := byName(sd, key), byName(td, key)
		for _, k := range union(sm, tm) {
			s, inS := sm[k]
			t, inT := tm[k]
			it := Item{Key: kind + ":" + k, Kind: kind, Plannable: true, Changes: []ddl.Change{}}
			ref := s
			if !inS {
				ref = t
			}
			it.Name, it.Table, it.Arguments = ref.Name, ref.Table, ref.Arguments
			switch {
			case inS && !inT:
				it.Status, it.Source = Added, text(src, s)
			case !inS && inT:
				it.Status, it.Target = Removed, text(tgt, t)
			default:
				if same(s, t, src, tgt) {
					res.Counts.Same++
					continue
				}
				it.Status, it.Source, it.Target = Changed, text(src, s), text(tgt, t)
			}
			add(it)
		}
	}
	defs(KindView, src.Views, tgt.Views, func(x ddl.Definition) string { return x.Name })
	byKind := func(snap ddl.Snapshot, kind string) []ddl.Definition {
		var out []ddl.Definition
		for _, r := range snap.Routines {
			if r.Kind == kind {
				out = append(out, r)
			}
		}
		return out
	}
	for _, kind := range []string{KindFunction, KindProcedure} {
		defs(kind, byKind(src, kind), byKind(tgt, kind), func(x ddl.Definition) string { return x.Name + "(" + x.Arguments + ")" })
	}
	defs(KindTrigger, src.Triggers, tgt.Triggers, func(x ddl.Definition) string { return x.Name + "@" + x.Table })

	sm, tm := byName(src.Sequences, func(x ddl.Sequence) string { return x.Name }), byName(tgt.Sequences, func(x ddl.Sequence) string { return x.Name })
	for _, k := range union(sm, tm) {
		s, inS := sm[k]
		t, inT := tm[k]
		it := Item{Key: KindSequence + ":" + k, Kind: KindSequence, Name: k, Changes: []ddl.Change{}, Source: s.SQL, Target: t.SQL,
			Note: "DBView compares sequences but does not write changes for them yet; create or drop the sequence by hand."}
		switch {
		case inS && !inT:
			it.Status = Added
		case !inS && inT:
			it.Status = Removed
		default:
			if norm(src, s.SQL) == norm(tgt, t.SQL) {
				res.Counts.Same++
				continue
			}
			it.Status = Changed
		}
		add(it)
	}

	order := map[string]int{KindTable: 0, KindView: 1, KindFunction: 2, KindProcedure: 3, KindTrigger: 4, KindSequence: 5}
	sort.SliceStable(res.Items, func(i, j int) bool {
		a, b := res.Items[i], res.Items[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Key < b.Key
	})
	res.Identical = len(res.Items) == 0
	if d == domain.DialectSQLite {
		res.Notes = append(res.Notes, "SQLite keeps no comments and no routines, so none are compared.")
	}
	res.Notes = append(res.Notes, "Indexes that DBView cannot model (expression, partial or prefix indexes) are not compared.")
	return res, nil
}

func byName[T any](xs []T, key func(T) string) map[string]T {
	m := make(map[string]T, len(xs))
	for _, x := range xs {
		m[key(x)] = x
	}
	return m
}

func union[A, B any](a map[string]A, b map[string]B) []string {
	seen := make(map[string]bool, len(a)+len(b))
	var out []string
	for k := range a {
		seen[k] = true
		out = append(out, k)
	}
	for k := range b {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

var (
	reDefiner = regexp.MustCompile("(?i)\\s*DEFINER\\s*=\\s*(`[^`]*`|'[^']*'|\"[^\"]*\"|\\w+)(@(`[^`]*`|'[^']*'|\"[^\"]*\"|[\\w.%-]+))?")
	reSpace   = regexp.MustCompile(`\s+`)
)

// stripSchema removes qualifiers that name the schema the object lives in, so the same definition in two schemas
// reads the same.
func stripSchema(s, schema string) string {
	if schema == "" {
		return s
	}
	q := regexp.QuoteMeta(schema)
	return regexp.MustCompile("(^|[^\\w\"`.])(\""+q+"\"|`"+q+"`|"+q+")\\.").ReplaceAllString(s, "$1")
}

// clean is a definition as DBView shows and writes it: no DEFINER clause (the connected user becomes the definer).
func clean(sn ddl.Snapshot, sql string) string {
	if sn.Dialect == domain.DialectMySQL || sn.Dialect == domain.DialectMariaDB {
		sql = reDefiner.ReplaceAllString(sql, "")
	}
	return strings.TrimSpace(sql)
}

// norm is the form two definitions are compared in: without the schema qualifier, the definer and the spacing.
func norm(sn ddl.Snapshot, sql string) string {
	sql = stripSchema(clean(sn, sql), sn.Schema)
	sql = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
	return reSpace.ReplaceAllString(sql, " ")
}

// Direction says which side the plan changes.
type Direction string

// The two directions.
const (
	// ToTarget changes the target so that it matches the source.
	ToTarget Direction = "to_target"
	// ToSource changes the source so that it matches the target.
	ToSource Direction = "to_source"
)

// Valid reports whether d is a known direction.
func (d Direction) Valid() bool { return d == ToTarget || d == ToSource }

// PlanRequest asks for the plan of a migration. Keys select items from Compare's result; empty means every item that
// can be planned.
type PlanRequest struct {
	Request
	Direction Direction
	Keys      []string
	Caller    guard.Caller
}

// Skipped is a selected item the plan leaves out, and why.
type Skipped struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// Plan is the migration: the plan of core/ddl (exact statements, risk labels, approval, fingerprint) plus what it
// was made from.
type Plan struct {
	Plan      ddl.Plan  `json:"plan"`
	Direction Direction `json:"direction"`
	// Applies is the side the statements run on.
	Applies Side      `json:"applies"`
	Items   []string  `json:"items"`
	Skipped []Skipped `json:"skipped"`
}

// Plan works out the statements that bring one side to the other. Nothing runs.
func (s *Service) Plan(ctx context.Context, req PlanRequest) (Plan, error) {
	p, _, err := s.plan(ctx, req)
	return p, err
}

// ApplyRequest runs a reviewed plan.
type ApplyRequest struct {
	PlanRequest
	Approved    bool
	Fingerprint string
}

// Apply plans again, refuses a plan whose fingerprint is not the reviewed one, and runs it through core/ddl: the Guard,
// the connection's mode, one transaction where the database has transactional DDL.
func (s *Service) Apply(ctx context.Context, req ApplyRequest) (ddl.Applied, error) {
	if req.Fingerprint == "" {
		return ddl.Applied{}, errs.New(errs.InvalidArgument, "Plan first: Apply needs the fingerprint of the plan that was reviewed.").WithDetail("field: fingerprint")
	}
	p, batch, err := s.plan(ctx, req.PlanRequest)
	if err != nil {
		return ddl.Applied{}, err
	}
	if p.Plan.Fingerprint != req.Fingerprint {
		return ddl.Applied{Plan: p.Plan, Steps: []ddl.StepResult{}}, errs.New(errs.Conflict, "The plan is not the one that was reviewed: one of the schemas changed in between.").
			WithNextAction("replan").WithHint("Compare again and review the new statements.")
	}
	return s.ddl.ApplyBatch(ctx, ddl.ApplyBatchRequest{BatchRequest: batch, Approved: req.Approved, Fingerprint: req.Fingerprint})
}
