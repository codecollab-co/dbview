package ddl

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// Service plans and applies schema changes through saved connections.
type Service struct {
	conns *conn.Service
	in    Inspector
	hist  query.History // optional: nil means no history entries
	ids   domain.IDGenerator
	now   func() time.Time
}

// New returns a Service that reads structure with the catalog queries of this package.
func New(conns *conn.Service) *Service {
	return &Service{conns: conns, in: sqlInspector{}, ids: domain.UUIDv7{}, now: time.Now}
}

// WithHistory makes Apply write one history entry per statement it runs.
func (s *Service) WithHistory(h query.History) *Service { c := *s; c.hist = h; return &c }

// WithInspector replaces the structure reader (for example with one built on the metadata reader).
func (s *Service) WithInspector(i Inspector) *Service { c := *s; c.in = i; return &c }

// Request asks for a plan.
type Request struct {
	Connection string // name or id
	Caller     guard.Caller
	Spec       Spec
}

func (s *Service) open(ctx context.Context, ref, database string, opts ...conn.OpenOption) (domain.Connection, domain.Dialect, driver.Session, error) {
	c, err := s.conns.Resolve(ctx, ref)
	if err != nil {
		return c, "", nil, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return c, d, nil, err
	}
	if !supported(d) {
		return c, d, nil, notSupported(d)
	}
	sess, err := s.conns.Open(ctx, c, database, "", opts...)
	return c, d, sess, err
}

// Types returns the portable type picker for a connection's database.
func (s *Service) Types(ctx context.Context, connection string) ([]TypeOption, error) {
	c, err := s.conns.Resolve(ctx, connection)
	if err != nil {
		return nil, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return nil, err
	}
	return Types(d)
}

// resolveSchema returns the schema or database that holds the objects of a Spec.
func resolveSchema(ctx context.Context, r Reader, spec Spec) (string, error) {
	if spec.Schema != "" {
		return spec.Schema, nil
	}
	schema, err := r.defaultSchema(ctx)
	if err != nil {
		return "", err
	}
	if schema == "" {
		return "", errs.New(errs.InvalidArgument, "The connection has no default schema or database.").WithHint("Pass a schema (a database name in MySQL and MariaDB).")
	}
	return schema, nil
}

// Table reads the current definition of a table, in the form a designer can edit and send back to Plan.
func (s *Service) Table(ctx context.Context, connection, database, schema, name string) (Table, error) {
	if err := validIdent("table", name); err != nil {
		return Table{}, err
	}
	_, d, sess, err := s.open(ctx, connection, database, conn.ReadOnly())
	if err != nil {
		return Table{}, err
	}
	defer func() { _ = sess.Close() }()
	r := Reader{Sess: sess, Dialect: d}
	if schema, err = resolveSchema(ctx, r, Spec{Schema: schema}); err != nil {
		return Table{}, err
	}
	t, ok, err := s.in.Table(ctx, r, schema, name)
	if err != nil {
		return Table{}, err
	}
	if !ok {
		return Table{}, notFound("table", name)
	}
	return normalizeActual(d, schema, t), nil
}

// List lists views, functions, procedures or triggers of a schema.
func (s *Service) List(ctx context.Context, connection, database, schema, kind string) ([]ObjectInfo, error) {
	if !validKind(kind) {
		return nil, errs.Newf(errs.InvalidArgument, "Unknown object kind %q.", kind).WithHint("Use " + strings.Join(ObjectKinds, ", ") + ".")
	}
	_, d, sess, err := s.open(ctx, connection, database, conn.ReadOnly())
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close() }()
	r := Reader{Sess: sess, Dialect: d}
	if schema, err = resolveSchema(ctx, r, Spec{Schema: schema}); err != nil {
		return nil, err
	}
	return listObjects(ctx, r, schema, kind)
}

// Definition returns the CREATE text of a view, routine or trigger. arguments tells PostgreSQL overloads apart;
// onTable tells triggers of the same name apart.
func (s *Service) Definition(ctx context.Context, connection, database, schema, kind, name, arguments, onTable string) (Definition, error) {
	if !validKind(kind) {
		return Definition{}, errs.Newf(errs.InvalidArgument, "Unknown object kind %q.", kind).WithHint("Use " + strings.Join(ObjectKinds, ", ") + ".")
	}
	if err := validIdent(kind, name); err != nil {
		return Definition{}, err
	}
	_, d, sess, err := s.open(ctx, connection, database, conn.ReadOnly())
	if err != nil {
		return Definition{}, err
	}
	defer func() { _ = sess.Close() }()
	r := Reader{Sess: sess, Dialect: d}
	if schema, err = resolveSchema(ctx, r, Spec{Schema: schema}); err != nil {
		return Definition{}, err
	}
	return getDefinition(ctx, r, schema, kind, name, arguments, onTable)
}

func validateSpec(sp Spec) error {
	if !slices.Contains(Actions, sp.Action) {
		return errs.Newf(errs.InvalidArgument, "Unknown action %q.", sp.Action).WithDetail("field: action").
			WithHint("Use one of: " + joinActions() + ".")
	}
	bad := func(field string) error {
		return errs.Newf(errs.InvalidArgument, "%s does not take the field %q.", sp.Action, field).WithDetail("field: " + field)
	}
	switch sp.Action {
	case CreateTable, AlterTable:
		if sp.Name != "" {
			return bad("name")
		}
	default:
		if sp.Table != nil {
			return bad("table")
		}
	}
	if sp.NewName != "" && sp.Action != RenameTable && sp.Action != CopyTable {
		return bad("newName")
	}
	if sp.WithData && sp.Action != CopyTable {
		return bad("withData")
	}
	if sp.Definition != "" && sp.Action != CreateView && sp.Action != ReplaceView && sp.Action != CreateRoutine && sp.Action != ReplaceRoutine {
		return bad("definition")
	}
	if sp.Cascade && !slices.Contains([]Action{DropSchema, DropTable, TruncateTable, DropView}, sp.Action) {
		return bad("cascade")
	}
	if sp.Routine != "" && sp.Action != CreateRoutine && sp.Action != ReplaceRoutine && sp.Action != DropRoutine {
		return bad("routine")
	}
	if (sp.Charset != "" || sp.Collation != "") && sp.Action != CreateDatabase {
		return bad("charset")
	}
	return nil
}

func joinActions() string {
	names := make([]string, len(Actions))
	for i, a := range Actions {
		names[i] = string(a)
	}
	return strings.Join(names, ", ")
}

// Plan works out the statements for a Spec and the risks of running them. Nothing runs.
func (s *Service) Plan(ctx context.Context, req Request) (Plan, error) {
	p, _, err := s.plan(ctx, req)
	return p, err
}

func (s *Service) plan(ctx context.Context, req Request) (Plan, domain.Connection, error) {
	if err := validateSpec(req.Spec); err != nil {
		return Plan{}, domain.Connection{}, err
	}
	c, d, sess, err := s.open(ctx, req.Connection, req.Spec.Database, conn.ReadOnly())
	if err != nil {
		return Plan{}, c, err
	}
	defer func() { _ = sess.Close() }()
	info, err := sess.ServerInfo(ctx)
	if err != nil {
		return Plan{}, c, err
	}
	e, err := s.newEnv(ctx, Reader{Sess: sess, Dialect: d}, info, req.Spec)
	if err != nil {
		return Plan{}, c, err
	}
	b, err := e.build(ctx, req.Spec.Action)
	if err != nil {
		return Plan{}, c, err
	}

	p, err := s.finish(Plan{Action: req.Spec.Action, Connection: c.Name, Database: e.db, Schema: e.schema, Dialect: d, Server: info}, b, c, req.Caller)
	return p, c, err
}

// newEnv works out where a Spec's objects live: the database the session is on and the schema.
func (s *Service) newEnv(ctx context.Context, r Reader, info driver.ServerInfo, spec Spec) (env, error) {
	d := r.Dialect
	e := env{r: r, d: d, info: info, in: s.in, spec: spec}
	var err error
	if d == domain.DialectPostgres {
		if e.db, err = r.One(ctx, "SELECT current_database()"); err != nil {
			return e, err
		}
	} else if mysqlFamily(d) {
		if e.db, err = r.One(ctx, "SELECT DATABASE()"); err != nil {
			return e, err
		}
	}
	if e.schema, err = resolveSchema(ctx, r, spec); err != nil && !isDatabaseAction(spec.Action) {
		return e, err
	}
	if d == domain.DialectSQLite && spec.Action != CreateTable && spec.Schema == "" {
		e.schema = "main"
	}
	return e, nil
}

// build runs the builder of an action.
func (e env) build(ctx context.Context, a Action) (built, error) {
	switch a {
	case CreateDatabase:
		return e.createDatabase(ctx)
	case DropDatabase:
		return e.dropDatabase(ctx)
	case CreateSchema:
		return e.createSchema(ctx)
	case DropSchema:
		return e.dropSchema(ctx)
	case CreateTable:
		return e.createTable(ctx)
	case AlterTable:
		return e.alterTable(ctx)
	case DropTable:
		return e.dropTable(ctx)
	case TruncateTable:
		return e.truncateTable(ctx)
	case RenameTable:
		return e.renameTable(ctx)
	case CopyTable:
		return e.copyTable(ctx)
	case CreateView, ReplaceView:
		return e.createView(ctx, a == ReplaceView)
	case DropView:
		return e.dropView(ctx)
	}
	return e.routine(ctx, a)
}

// finish turns what the builders made into a Plan: the transaction wrapper, the Guard's verdict and the fingerprint.
func (s *Service) finish(p Plan, b built, c domain.Connection, caller guard.Caller) (Plan, error) {
	d := p.Dialect
	p.Warnings, p.Dependencies, p.Empty = b.warnings, b.deps, len(b.steps) == 0
	if isDatabaseAction(p.Action) {
		p.Schema = ""
	}
	p.Steps = b.steps
	p.Transactional = (d == domain.DialectPostgres || d == domain.DialectSQLite) && !b.noTx
	if p.Transactional && !b.tx && len(p.Steps) > 1 {
		p.Steps = slices.Concat([]Step{{SQL: "BEGIN", Purpose: "Start one transaction: if any step fails, nothing changes."}}, p.Steps,
			[]Step{{SQL: "COMMIT", Purpose: "Make the change permanent."}})
	}
	if d == domain.DialectSQLite && b.tx {
		p.Transactional = true
	}
	if !p.Transactional && len(p.Steps) > 1 {
		p.Warnings = append(p.Warnings, "This database commits each statement at once: if a step fails, the steps before it stay applied and are not rolled back.")
	}
	if err := s.classify(&p, c, caller); err != nil {
		return Plan{}, err
	}
	p.Fingerprint = fingerprint(p)
	return p, nil
}

func isDatabaseAction(a Action) bool { return a == CreateDatabase || a == DropDatabase }

// classify asks the Guard about every statement and sums up the verdict.
func (s *Service) classify(p *Plan, c domain.Connection, caller guard.Caller) error {
	for i := range p.Steps {
		st := &p.Steps[i]
		dec, err := guard.Check(caller, c.Mode, p.Dialect, st.SQL)
		if err != nil {
			return err
		}
		if len(dec.Statements) != 1 && !st.Passthrough {
			return errs.New(errs.InvalidArgument, "A value in the definition contains a statement separator, so a step would run more than one statement.").
				WithDetail("sql: " + st.SQL).WithHint("Remove the semicolon from the default, check expression or comment.")
		}
		st.Kind = dec.Statements[0].Kind
		if st.Passthrough {
			st.Kind = guard.KindDDL
		}
		if st.destructive() {
			p.Destructive = true
		}
		if dec.Verdict > p.Approval.Verdict {
			p.Approval = Approval{Verdict: dec.Verdict, Reason: dec.Reason}
			if dec.Verdict == guard.Block {
				p.Approval.Code = string(dec.BlockCode)
			}
		}
	}
	return nil
}

// ApplyRequest runs a plan. Fingerprint is the fingerprint of the plan the person reviewed.
type ApplyRequest struct {
	Request
	// Approved says the person confirmed the plan. It is needed whenever the Guard says needs-approval.
	Approved    bool
	Fingerprint string
}

// StepResult is the outcome of one step.
type StepResult struct {
	Index        int    `json:"index"` // 1-based
	SQL          string `json:"sql"`
	Status       string `json:"status"` // ok, failed, rolled_back or skipped
	DurationMs   int64  `json:"durationMs"`
	RowsAffected *int64 `json:"rowsAffected,omitempty"`
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// Applied is the result of Apply. When a step failed, Apply also returns the error; this value says what ran.
type Applied struct {
	Plan      Plan         `json:"plan"`
	Steps     []StepResult `json:"steps"`
	Completed int          `json:"completed"`
	// Failed is the 1-based index of the failed step, 0 when none failed.
	Failed int `json:"failed"`
	// RolledBack is true when the transaction was rolled back, so none of the steps changed anything.
	RolledBack bool `json:"rolledBack"`
}

// Apply runs a plan, after the Guard has allowed it on this connection. It computes the plan again and refuses to run
// one that differs from the plan the caller reviewed. It stops at the first failure.
func (s *Service) Apply(ctx context.Context, req ApplyRequest) (Applied, error) {
	if req.Fingerprint == "" {
		return Applied{}, errs.New(errs.InvalidArgument, "Plan first: Apply needs the fingerprint of the plan that was reviewed.").WithDetail("field: fingerprint").
			WithHint("Run plan, read the statements, then apply with the fingerprint it printed.")
	}
	p, c, err := s.plan(ctx, req.Request)
	if err != nil {
		return Applied{}, err
	}
	out := Applied{Plan: p, Steps: []StepResult{}}
	if p.Fingerprint != req.Fingerprint {
		return out, errs.New(errs.Conflict, "The plan is not the one that was reviewed: the definition or the database changed in between.").
			WithNextAction("replan").WithHint("Run plan again and review the new statements.")
	}
	return s.run(ctx, c, req.Caller, req.Spec.Database, p, req.Approved, out)
}

// run executes a plan the person reviewed: the Guard's verdict first, then the steps in order.
func (s *Service) run(ctx context.Context, c domain.Connection, caller guard.Caller, database string, p Plan, approved bool, out Applied) (Applied, error) {
	if p.Empty {
		return out, nil
	}
	switch p.Approval.Verdict {
	case guard.Block:
		return out, errs.New(errs.Code(p.Approval.Code), p.Approval.Reason).WithRisk("ddl").WithNextAction("change_mode").
			WithHint("Use a connection in a mode that allows schema changes.")
	case guard.NeedsApproval:
		if !approved {
			return out, errs.New(errs.NeedsApproval, p.Approval.Reason).WithRisk("ddl").WithNextAction("confirm").
				WithHint("Review the plan, then run it again with --yes.")
		}
	}

	var opts []conn.OpenOption
	if caller.IsAgent() && !approved {
		opts = append(opts, conn.ReadOnly())
	}
	_, _, sess, err := s.open(ctx, string(c.ID), database, opts...)
	if err != nil {
		return out, err
	}
	defer func() { _ = sess.Close() }()

	out.Steps = make([]StepResult, len(p.Steps))
	for i, st := range p.Steps {
		out.Steps[i] = StepResult{Index: i + 1, SQL: st.SQL, Status: "skipped"}
	}
	inTx, begun := false, 0
	for i, st := range p.Steps {
		res := &out.Steps[i]
		start := s.now()
		n, runErr := runStep(ctx, sess, st)
		res.DurationMs = s.now().Sub(start).Milliseconds()
		res.RowsAffected = n
		s.record(ctx, c, caller, p, st, *res, runErr)
		if runErr == nil {
			res.Status = "ok"
			switch st.SQL {
			case "BEGIN":
				inTx, begun = true, i
			case "COMMIT":
				inTx = false
			}
			if st.SQL != "BEGIN" && st.SQL != "COMMIT" {
				out.Completed++
			}
			continue
		}
		pe := errs.From(runErr)
		res.Status, res.ErrorCode, res.ErrorMessage = "failed", string(pe.Code), pe.Message
		out.Failed = i + 1
		hint := "Steps before it stay applied: this database commits each statement. Fix the cause and plan again; the plan only holds what is still missing."
		if inTx {
			// The transaction is dead (PostgreSQL) or half done: roll it back so nothing stays.
			// the roll back must run even when the caller cancelled (that is why the step failed)
			if _, rbErr := runStep(context.WithoutCancel(ctx), sess, Step{SQL: "ROLLBACK"}); rbErr == nil {
				out.RolledBack = true
				for j := begun + 1; j < i; j++ {
					if out.Steps[j].Status == "ok" {
						out.Steps[j].Status = "rolled_back"
					}
				}
				out.Completed = 0
				hint = "The transaction was rolled back: nothing changed."
			} else {
				hint = "The rollback failed too (" + errs.From(rbErr).Message + "); the connection was closed, which rolls the transaction back."
			}
		}
		return out, errs.Wrap(pe.Code, fmt.Sprintf("Step %d of %d failed: %s", i+1, len(p.Steps), pe.Message), runErr).
			WithDetail(pe.Detail).WithHint(hint).WithRisk("ddl")
	}
	return out, nil
}

// runStep runs one statement to its end. A Check step must return no rows.
func runStep(ctx context.Context, sess driver.Session, st Step) (*int64, error) {
	cur, err := sess.Query(ctx, driver.Statement{SQL: st.SQL})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	rowsSeen := 0
	for done := false; !done; {
		var rows []domain.Row
		if rows, done, err = cur.Next(100); err != nil {
			return nil, err
		}
		rowsSeen += len(rows)
	}
	if st.Check && rowsSeen > 0 {
		return nil, errs.Newf(errs.ConstraintViolation, "%d row(s) have no matching parent after the change.", rowsSeen).
			WithHint("Fix or remove those rows first; the whole change was rolled back.")
	}
	if n, ok := cur.RowsAffected(); ok {
		return &n, nil
	}
	return nil, nil
}

func (s *Service) record(ctx context.Context, c domain.Connection, caller guard.Caller, p Plan, st Step, res StepResult, runErr error) {
	if s.hist == nil {
		return
	}
	kind := "admin"
	if caller.IsAgent() {
		kind = "agent"
	}
	e := query.HistoryEntry{ID: s.ids.New(), At: s.now().UTC(), ConnectionID: c.ID, ConnectionName: c.Name, Catalog: p.Database, Schema: p.Schema, Kind: kind,
		SQL: st.SQL, Status: "ok", DurationMs: res.DurationMs, Rows: res.RowsAffected, Caller: string(caller.Type)}
	if runErr != nil {
		pe := errs.From(runErr)
		e.Status, e.ErrorCode, e.ErrorMessage = "failed", string(pe.Code), pe.Message
	}
	_ = s.hist.Add(context.WithoutCancel(ctx), e) // a history failure never fails the change
}
