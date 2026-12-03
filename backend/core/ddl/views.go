package ddl

import (
	"context"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// ObjectInfo names a view, routine or trigger.
type ObjectInfo struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	// Kind is view, function, procedure or trigger.
	Kind string `json:"kind"`
	// Table is the table a trigger belongs to. Arguments are the argument types of a PostgreSQL routine.
	Table     string `json:"table,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// Definition is the text that creates an object. Select is the query of a view, for editing.
type Definition struct {
	ObjectInfo
	SQL    string `json:"sql"`
	Select string `json:"select,omitempty"`
}

// ObjectKinds are the kinds List and Get accept.
var ObjectKinds = []string{"view", "function", "procedure", "trigger"}

func validKind(kind string) bool {
	for _, k := range ObjectKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func listObjects(ctx context.Context, r Reader, schema, kind string) ([]ObjectInfo, error) {
	d := r.Dialect
	s := quoteString(d, schema)
	var sql string
	switch {
	case d == domain.DialectPostgres && kind == "view":
		sql = `SELECT viewname::text, '', '' FROM pg_views WHERE schemaname = ` + s + ` ORDER BY 1`
	case d == domain.DialectPostgres && kind == "trigger":
		sql = `SELECT t.tgname::text, c.relname::text, '' FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE NOT t.tgisinternal AND n.nspname = ` + s + ` ORDER BY 1, 2`
	case d == domain.DialectPostgres:
		sql = `SELECT p.proname::text, '', pg_get_function_identity_arguments(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
			WHERE n.nspname = ` + s + ` AND p.prokind = ` + map[string]string{"function": "'f'", "procedure": "'p'"}[kind] + `
			AND NOT EXISTS (SELECT 1 FROM pg_depend x WHERE x.objid = p.oid AND x.deptype = 'e') ORDER BY 1, 3`
	case mysqlFamily(d) && kind == "view":
		sql = `SELECT TABLE_NAME, '', '' FROM information_schema.VIEWS WHERE TABLE_SCHEMA = ` + s + ` ORDER BY 1`
	case mysqlFamily(d) && kind == "trigger":
		sql = `SELECT TRIGGER_NAME, EVENT_OBJECT_TABLE, '' FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ` + s + ` ORDER BY 1`
	case mysqlFamily(d):
		sql = `SELECT ROUTINE_NAME, '', '' FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ` + s + ` AND ROUTINE_TYPE = ` + quoteString(d, strings.ToUpper(kind)) + ` ORDER BY 1`
	case d == domain.DialectSQLite && (kind == "view" || kind == "trigger"):
		sql = `SELECT name, CASE WHEN type = 'trigger' THEN tbl_name ELSE '' END, '' FROM ` + quoteIdent(d, schema) + `.sqlite_master WHERE type = ` + quoteString(d, kind) + ` ORDER BY 1`
	default:
		return nil, errs.Newf(errs.NotSupported, "%s has no %ss.", d, kind)
	}
	rows, err := r.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	out := make([]ObjectInfo, 0, len(rows))
	for _, x := range rows {
		out = append(out, ObjectInfo{Schema: schema, Name: x.S(0), Kind: kind, Table: x.S(1), Arguments: x.S(2)})
	}
	return out, nil
}

func getDefinition(ctx context.Context, r Reader, schema, kind, name, args, onTable string) (Definition, error) {
	d := r.Dialect
	s, n := quoteString(d, schema), quoteString(d, name)
	def := Definition{ObjectInfo: ObjectInfo{Schema: schema, Name: name, Kind: kind, Table: onTable, Arguments: args}}
	switch d {
	case domain.DialectPostgres:
		switch kind {
		case "view":
			sel, err := r.One(ctx, `SELECT pg_get_viewdef(c.oid, true) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = `+s+` AND c.relname = `+n+` AND c.relkind IN ('v','m')`)
			if err != nil {
				return def, err
			}
			if sel == "" {
				return def, notFound("view", name)
			}
			def.Select = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sel), ";"))
			def.SQL = "CREATE OR REPLACE VIEW " + qualified(d, schema, name) + " AS\n" + def.Select + ";"
		case "trigger":
			cond := ""
			if onTable != "" {
				cond = ` AND c.relname = ` + quoteString(d, onTable)
			}
			rows, err := r.Query(ctx, `SELECT pg_get_triggerdef(t.oid, true), c.relname::text FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace ns ON ns.oid = c.relnamespace
				WHERE NOT t.tgisinternal AND ns.nspname = `+s+` AND t.tgname = `+n+cond)
			if err != nil {
				return def, err
			}
			if err := one(rows, "trigger", name, "onTable"); err != nil {
				return def, err
			}
			def.SQL, def.Table = rows[0].S(0)+";", rows[0].S(1)
		default:
			rows, err := r.Query(ctx, `SELECT pg_get_functiondef(p.oid), pg_get_function_identity_arguments(p.oid) FROM pg_proc p JOIN pg_namespace ns ON ns.oid = p.pronamespace
				WHERE ns.nspname = `+s+` AND p.proname = `+n+` AND p.prokind = `+map[string]string{"function": "'f'", "procedure": "'p'"}[kind]+
				ifArgs(d, args)+` AND NOT EXISTS (SELECT 1 FROM pg_depend x WHERE x.objid = p.oid AND x.deptype = 'e')`)
			if err != nil {
				return def, err
			}
			if err := one(rows, kind, name, "arguments"); err != nil {
				return def, err
			}
			def.SQL, def.Arguments = strings.TrimSpace(rows[0].S(0))+";", rows[0].S(1)
		}
	case domain.DialectSQLite:
		if kind != "view" && kind != "trigger" {
			return def, errs.Newf(errs.NotSupported, "SQLite has no %ss.", kind)
		}
		rows, err := r.Query(ctx, `SELECT sql, tbl_name FROM `+quoteIdent(d, schema)+`.sqlite_master WHERE type = `+quoteString(d, kind)+` AND name = `+n)
		if err != nil {
			return def, err
		}
		if err := one(rows, kind, name, ""); err != nil {
			return def, err
		}
		def.SQL = strings.TrimSpace(rows[0].S(0)) + ";"
		if kind == "view" {
			def.Select = sqliteViewSelect(rows[0].S(0))
		} else {
			def.Table = rows[0].S(1)
		}
	default:
		show := map[string]string{"view": "VIEW", "function": "FUNCTION", "procedure": "PROCEDURE", "trigger": "TRIGGER"}[kind]
		col := 2
		if kind == "view" {
			col = 1
		}
		rows, err := r.Query(ctx, "SHOW CREATE "+show+" "+qualified(d, schema, name))
		if err != nil {
			return def, err
		}
		if err := one(rows, kind, name, ""); err != nil {
			return def, err
		}
		def.SQL = strings.TrimSpace(rows[0].S(col)) + ";"
		if kind == "view" {
			sel, err := r.One(ctx, `SELECT VIEW_DEFINITION FROM information_schema.VIEWS WHERE TABLE_SCHEMA = `+s+` AND TABLE_NAME = `+n)
			if err != nil {
				return def, err
			}
			def.Select = sel
		}
		if kind == "trigger" {
			if def.Table, err = r.One(ctx, `SELECT EVENT_OBJECT_TABLE FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = `+s+` AND TRIGGER_NAME = `+n); err != nil {
				return def, err
			}
		}
	}
	return def, nil
}

func ifArgs(d domain.Dialect, args string) string {
	if args == "" {
		return ""
	}
	return ` AND pg_get_function_identity_arguments(p.oid) = ` + quoteString(d, args)
}

// one checks that a lookup found exactly one object; several means the caller must say which.
func one(rows []Row, kind, name, field string) error {
	switch {
	case len(rows) == 0:
		return notFound(kind, name)
	case len(rows) > 1:
		return errs.Newf(errs.InvalidArgument, "More than one %s is called %q.", kind, name).WithDetail("field: " + field).WithHint("Give " + field + " to say which one.")
	}
	return nil
}

// sqliteViewSelect returns the query of a CREATE VIEW text: everything after the first top-level AS.
func sqliteViewSelect(create string) string {
	toks := lexSQLite(create)
	depth := 0
	for _, t := range toks {
		switch {
		case t.kind == '(':
			depth++
		case t.kind == ')':
			depth--
		case depth == 0 && t.kind == 'w' && strings.EqualFold(t.text, "as"):
			return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(create[t.end:]), ";"))
		}
	}
	return ""
}

// asSelect checks that a view definition is one read-only query and returns it without a trailing semicolon.
func asSelect(d domain.Dialect, def string) (string, error) {
	def = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(def), ";"))
	if def == "" {
		return "", errs.New(errs.InvalidArgument, "A view needs a definition (a SELECT).").WithDetail("field: definition")
	}
	dec, err := guard.Check(guard.Caller{Type: guard.CallerUI}, domain.ModeReadOnly, d, def)
	if err != nil {
		return "", err
	}
	if len(dec.Statements) != 1 || dec.Statements[0].Kind != guard.KindRead {
		return "", errs.New(errs.InvalidArgument, "A view definition must be a single read-only SELECT.").WithDetail("field: definition")
	}
	return def, nil
}

var reRoutineHead = regexp.MustCompile(`(?is)^\s*(?:(?:--[^\n]*\n|/\*.*?\*/)\s*)*create\s+(?:or\s+replace\s+)?(?:definer\s*=\s*\S+\s+)?(?:sql\s+security\s+\w+\s+)?(?:constraint\s+)?(function|procedure|trigger)\b`)

// routineKind reads what a CREATE text creates.
func routineKind(def string) (RoutineKind, bool) {
	m := reRoutineHead.FindStringSubmatch(def)
	if m == nil {
		return "", false
	}
	return RoutineKind(strings.ToLower(m[1])), true
}

var reOrReplace = regexp.MustCompile(`(?is)^\s*(?:(?:--[^\n]*\n|/\*.*?\*/)\s*)*create\s+or\s+replace\b`)

func (e env) createView(ctx context.Context, replace bool) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("view", s.Name); err != nil {
		return built{}, err
	}
	sel, err := asSelect(d, s.Definition)
	if err != nil {
		return built{}, err
	}
	present, err := e.viewExists(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if present && !replace {
		return built{}, conflict("view", s.Name)
	}
	q := qualified(d, e.schema, s.Name)
	var steps []Step
	switch {
	case !present || !replace:
		steps = []Step{{SQL: "CREATE VIEW " + q + " AS " + sel, Purpose: "Create the view " + s.Name + "."}}
	case d == domain.DialectSQLite:
		steps = []Step{
			{SQL: "DROP VIEW " + q, Purpose: "Drop the old view " + s.Name + " (SQLite has no CREATE OR REPLACE).", Risks: []Risk{risk(LevelWarning, RiskBreaking, "The view does not exist between the two steps; the plan runs them in one transaction.")}},
			{SQL: "CREATE VIEW " + q + " AS " + sel, Purpose: "Create the view " + s.Name + " with the new definition."},
		}
	default:
		rs := []Risk{risk(LevelInfo, RiskLock, "Brief metadata lock.")}
		if d == domain.DialectPostgres {
			rs = append(rs, risk(LevelWarning, RiskMayFail, "PostgreSQL can only add columns at the end; renaming, removing or retyping a column makes it fail (drop the view and create it instead)."))
		}
		steps = []Step{{SQL: "CREATE OR REPLACE VIEW " + q + " AS " + sel, Purpose: "Replace the definition of the view " + s.Name + ".", Risks: rs}}
	}
	var deps []Dependency
	if present {
		if deps, err = e.in.Dependents(ctx, e.r, e.schema, s.Name); err != nil {
			return built{}, err
		}
	}
	return built{steps: steps, deps: deps, warnings: depWarnings(deps)}, nil
}

func (e env) viewExists(ctx context.Context, name string) (bool, error) {
	if e.gone[name] {
		return false, nil
	}
	d, s, n := e.d, quoteString(e.d, e.schema), quoteString(e.d, name)
	switch d {
	case domain.DialectPostgres:
		return e.exists(ctx, `SELECT 1 FROM pg_class c JOIN pg_namespace ns ON ns.oid = c.relnamespace WHERE ns.nspname = `+s+` AND c.relname = `+n+` AND c.relkind = 'v'`)
	case domain.DialectSQLite:
		return e.exists(ctx, `SELECT 1 FROM `+quoteIdent(d, e.schema)+`.sqlite_master WHERE type = 'view' AND name = `+n)
	}
	return e.exists(ctx, `SELECT 1 FROM information_schema.VIEWS WHERE TABLE_SCHEMA = `+s+` AND TABLE_NAME = `+n)
}

func (e env) dropView(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("view", s.Name); err != nil {
		return built{}, err
	}
	present, err := e.viewExists(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if !present {
		return built{}, notFound("view", s.Name)
	}
	if s.Cascade && d != domain.DialectPostgres {
		return built{}, errs.New(errs.InvalidArgument, "CASCADE on a drop works in PostgreSQL only.").WithDetail("field: cascade")
	}
	deps, err := e.in.Dependents(ctx, e.r, e.schema, s.Name)
	if err != nil {
		return built{}, err
	}
	sql := "DROP VIEW IF EXISTS " + qualified(d, e.schema, s.Name)
	rs := []Risk{risk(LevelWarning, RiskBreaking, "Queries that read the view stop working. The data stays in the tables."), risk(LevelWarning, RiskIrreversible, "The definition is lost unless you saved it; view it first.")}
	if s.Cascade {
		sql += " CASCADE"
		rs = append(rs, risk(LevelDestructive, RiskDependency, "CASCADE also drops the views that read this view."))
	}
	return built{steps: []Step{{SQL: sql, Purpose: "Drop the view " + s.Name + ".", Risks: rs}}, deps: deps, warnings: depWarnings(deps)}, nil
}

// routine builds create, replace and drop of functions, procedures and triggers. The definition is the user's own SQL.
func (e env) routine(ctx context.Context, a Action) (built, error) {
	s, d := e.spec, e.d
	if s.Routine != Function && s.Routine != Procedure && s.Routine != Trigger {
		return built{}, errs.New(errs.InvalidArgument, "The routine kind must be function, procedure or trigger.").WithDetail("field: routine")
	}
	if err := validIdent(string(s.Routine), s.Name); err != nil {
		return built{}, err
	}
	if d == domain.DialectSQLite && s.Routine != Trigger {
		return built{}, errs.Newf(errs.NotSupported, "SQLite has no %ss.", s.Routine)
	}
	kind := strings.ToUpper(string(s.Routine))
	q := qualified(d, e.schema, s.Name)
	if d == domain.DialectPostgres && s.Routine == Trigger {
		q = quoteIdent(d, s.Name) // a PostgreSQL trigger belongs to its table, so its name takes no schema
	}
	if a == DropRoutine {
		drop := "DROP " + kind + " IF EXISTS " + q
		switch {
		case d == domain.DialectPostgres && s.Routine == Trigger:
			if s.OnTable == "" {
				return built{}, errs.New(errs.InvalidArgument, "Dropping a PostgreSQL trigger needs its table.").WithDetail("field: onTable")
			}
			drop += " ON " + qualified(d, e.schema, s.OnTable)
		case d == domain.DialectPostgres && s.Arguments != "":
			drop += "(" + s.Arguments + ")" // without it PostgreSQL drops the one function of that name, or refuses when there are several
		}
		rs := []Risk{risk(LevelDestructive, RiskIrreversible, "The definition is lost unless you saved it; view it first."), risk(LevelWarning, RiskBreaking, "Code that calls it stops working.")}
		return built{steps: []Step{{SQL: drop, Purpose: "Drop the " + string(s.Routine) + " " + s.Name + ".", Risks: rs}}}, nil
	}

	def := strings.TrimSpace(s.Definition)
	got, ok := routineKind(def)
	if !ok || got != s.Routine {
		return built{}, errs.Newf(errs.InvalidArgument, "The definition must be a CREATE %s statement.", kind).WithDetail("field: definition")
	}
	dec, err := guard.Check(guard.Caller{Type: guard.CallerUI}, domain.ModeFull, d, def)
	if err != nil {
		return built{}, err
	}
	if dec.Statements[0].Kind != guard.KindDDL {
		return built{}, errs.Newf(errs.InvalidArgument, "The definition is classified as %s, not as a definition.", dec.Statements[0].Kind).WithDetail("field: definition")
	}
	create := Step{SQL: def, Purpose: "Create the " + string(s.Routine) + " " + s.Name + ".", Passthrough: true,
		Risks: []Risk{risk(LevelInfo, RiskDependency, "The text runs exactly as written; DBView does not rewrite it.")}}
	if a == CreateRoutine {
		return built{steps: []Step{create}}, nil
	}
	// Replace: one statement where the server has CREATE OR REPLACE, otherwise drop first.
	create.Purpose = "Replace the " + string(s.Routine) + " " + s.Name + " with the new definition."
	canReplace := reOrReplace.MatchString(def)
	switch {
	case d == domain.DialectPostgres && s.Routine != Trigger:
		if !canReplace {
			return built{}, errs.New(errs.InvalidArgument, "To replace a PostgreSQL function or procedure the definition must start with CREATE OR REPLACE.").WithDetail("field: definition")
		}
		create.Risks = append(create.Risks, risk(LevelWarning, RiskMayFail, "PostgreSQL cannot change the return type or argument names of a function with REPLACE."))
		return built{steps: []Step{create}}, nil
	case canReplace && d != domain.DialectSQLite:
		return built{steps: []Step{create}}, nil
	}
	drop := "DROP " + kind + " IF EXISTS " + q
	if d == domain.DialectPostgres {
		if s.OnTable == "" {
			return built{}, errs.New(errs.InvalidArgument, "Replacing a PostgreSQL trigger needs its table.").WithDetail("field: onTable")
		}
		drop += " ON " + qualified(d, e.schema, s.OnTable)
	}
	rs := []Risk{risk(LevelDestructive, RiskIrreversible, "The old definition is dropped; view it first so you can restore it.")}
	if d != domain.DialectPostgres && d != domain.DialectSQLite {
		rs = append(rs, risk(LevelWarning, RiskNotTransactions, "Not atomic: if the new definition fails, the old one is already gone."))
	}
	return built{steps: []Step{{SQL: drop, Purpose: "Drop the old " + string(s.Routine) + " " + s.Name + ".", Risks: rs}, create}}, nil
}
