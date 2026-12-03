package ddl

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// env is what a builder knows when it turns a Spec into steps.
type env struct {
	r      Reader
	d      domain.Dialect
	info   driver.ServerInfo
	schema string // the schema or database that holds the object
	db     string // the database the session is on
	in     Inspector
	spec   Spec
	// gone holds views that an earlier spec of the same batch drops, so a later create_view of that name is not a conflict.
	gone map[string]bool
}

// built is the output of a builder.
type built struct {
	steps    []Step
	warnings []string
	deps     []Dependency
	// noTx marks statements a server refuses inside a transaction (CREATE DATABASE).
	noTx bool
	// tx is true when the steps already carry their own transaction control.
	tx bool
}

func (e env) exists(ctx context.Context, sql string) (bool, error) {
	rows, err := e.r.Query(ctx, sql)
	return len(rows) > 0, err
}

var reWordOnly = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)

func notFound(what, name string) error {
	return errs.Newf(errs.NotFound, "The %s %q does not exist.", what, name).WithHint("Check the name, and the schema or database it is in.")
}

func conflict(what, name string) error {
	return errs.Newf(errs.Conflict, "The %s %q already exists.", what, name)
}

func destructiveDrop(what string) []Risk {
	return []Risk{
		risk(LevelDestructive, RiskDataLoss, fmt.Sprintf("The %s and everything in it is deleted.", what)),
		risk(LevelDestructive, RiskIrreversible, "There is no undo; restore from a backup."),
	}
}

func depWarnings(deps []Dependency) []string {
	var out []string
	var views, fks []string
	for _, d := range deps {
		switch d.Kind {
		case "view", "trigger":
			views = append(views, d.Name)
		default:
			fks = append(fks, d.Name+" ("+d.Detail+")")
		}
	}
	if len(views) > 0 {
		out = append(out, "Views or triggers that use this table: "+joinNames(views)+".")
	}
	if len(fks) > 0 {
		out = append(out, "Foreign keys that point at this table: "+joinNames(fks)+".")
	}
	return out
}

// ---- databases and schemas ----

func (e env) createDatabase(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("database", s.Name); err != nil {
		return built{}, err
	}
	if d == domain.DialectSQLite {
		return built{}, errs.New(errs.NotSupported, "A SQLite database is a file; DBView does not create files.").WithHint("Create the file with the sqlite3 tool and add it as a connection.")
	}
	for _, w := range []string{s.Charset, s.Collation} {
		if w != "" && !reWordOnly.MatchString(w) {
			return built{}, errs.Newf(errs.InvalidArgument, "%q is not a valid character set or collation name.", w).WithDetail("field: charset")
		}
	}
	var present bool
	var err error
	if d == domain.DialectPostgres {
		present, err = e.exists(ctx, `SELECT 1 FROM pg_database WHERE datname = `+quoteString(d, s.Name))
	} else {
		present, err = e.exists(ctx, `SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = `+quoteString(d, s.Name))
	}
	if err != nil {
		return built{}, err
	}
	if present {
		if s.IfNotExists {
			return built{}, nil
		}
		return built{}, conflict("database", s.Name)
	}
	sql := "CREATE DATABASE " + quoteIdent(d, s.Name)
	if d == domain.DialectPostgres {
		if s.Collation != "" {
			return built{}, errs.New(errs.NotSupported, "PostgreSQL takes the collation of a new database from its template.").WithDetail("field: collation")
		}
		if s.Charset != "" {
			sql += " ENCODING " + quoteString(d, s.Charset) + " TEMPLATE template0"
		}
	} else {
		if s.IfNotExists {
			sql = "CREATE DATABASE IF NOT EXISTS " + quoteIdent(d, s.Name)
		}
		if s.Charset != "" {
			sql += " CHARACTER SET " + s.Charset
		}
		if s.Collation != "" {
			sql += " COLLATE " + s.Collation
		}
	}
	st := Step{SQL: sql, Purpose: "Create the database " + s.Name + ".", Risks: []Risk{risk(LevelInfo, RiskNotTransactions, "Creating a database cannot run inside a transaction.")}}
	return built{steps: []Step{st}, noTx: true}, nil
}

func (e env) dropDatabase(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("database", s.Name); err != nil {
		return built{}, err
	}
	if d == domain.DialectSQLite {
		return built{}, errs.New(errs.NotSupported, "A SQLite database is a file; DBView does not delete files.")
	}
	var present bool
	var err error
	if d == domain.DialectPostgres {
		if s.Name == e.db {
			return built{}, errs.New(errs.InvalidArgument, "PostgreSQL cannot drop the database this connection is on.").
				WithHint("Use a connection to another database (for example postgres) to drop it.")
		}
		present, err = e.exists(ctx, `SELECT 1 FROM pg_database WHERE datname = `+quoteString(d, s.Name))
	} else {
		present, err = e.exists(ctx, `SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = `+quoteString(d, s.Name))
	}
	if err != nil {
		return built{}, err
	}
	if !present {
		return built{}, notFound("database", s.Name)
	}
	rs := append(destructiveDrop("database"), risk(LevelInfo, RiskNotTransactions, "Dropping a database cannot run inside a transaction."))
	var warn []string
	if d == domain.DialectPostgres {
		rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while anyone is connected to the database."))
	} else {
		n, err := e.r.One(ctx, `SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = `+quoteString(d, s.Name))
		if err != nil {
			return built{}, err
		}
		warn = append(warn, fmt.Sprintf("The database holds %s table(s) and view(s); all are deleted.", n))
		if s.Name == e.db {
			warn = append(warn, "This connection is on that database; the session is left with no current database.")
		}
	}
	return built{steps: []Step{{SQL: "DROP DATABASE IF EXISTS " + quoteIdent(d, s.Name), Purpose: "Drop the database " + s.Name + ".", Risks: rs}}, noTx: true, warnings: warn}, nil
}

func (e env) createSchema(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("schema", s.Name); err != nil {
		return built{}, err
	}
	if d != domain.DialectPostgres {
		return built{}, schemaNotSupported(d)
	}
	present, err := e.exists(ctx, `SELECT 1 FROM pg_namespace WHERE nspname = `+quoteString(d, s.Name))
	if err != nil {
		return built{}, err
	}
	if present {
		if s.IfNotExists {
			return built{}, nil
		}
		return built{}, conflict("schema", s.Name)
	}
	return built{steps: []Step{{SQL: "CREATE SCHEMA " + quoteIdent(d, s.Name), Purpose: "Create the schema " + s.Name + "."}}}, nil
}

func schemaNotSupported(d domain.Dialect) error {
	if mysqlFamily(d) {
		return errs.New(errs.NotSupported, "In MySQL and MariaDB a schema is a database.").WithHint("Use create_database / drop_database.")
	}
	return errs.New(errs.NotSupported, "SQLite has no schemas to create; attached databases are set up by the connection.")
}

func (e env) dropSchema(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("schema", s.Name); err != nil {
		return built{}, err
	}
	if d != domain.DialectPostgres {
		return built{}, schemaNotSupported(d)
	}
	if s.Name == "pg_catalog" || s.Name == "information_schema" || strings.HasPrefix(s.Name, "pg_toast") {
		return built{}, errs.New(errs.InvalidArgument, "That is a system schema.").WithDetail("field: name")
	}
	n, err := e.r.One(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = `+quoteString(d, s.Name))
	if err != nil {
		return built{}, err
	}
	present, err := e.exists(ctx, `SELECT 1 FROM pg_namespace WHERE nspname = `+quoteString(d, s.Name))
	if err != nil {
		return built{}, err
	}
	if !present {
		return built{}, notFound("schema", s.Name)
	}
	sql := "DROP SCHEMA IF EXISTS " + quoteIdent(d, s.Name)
	rs := destructiveDrop("schema")
	if s.Cascade {
		sql += " CASCADE"
		rs = append(rs, risk(LevelDestructive, RiskDependency, "CASCADE also drops every object that depends on the schema's objects, in other schemas too."))
	} else {
		rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while the schema still holds objects; CASCADE would drop them."))
	}
	return built{steps: []Step{{SQL: sql, Purpose: "Drop the schema " + s.Name + ".", Risks: rs}}, warnings: []string{fmt.Sprintf("The schema holds %s relation(s) (tables, views, indexes, sequences).", n)}}, nil
}

// ---- tables ----

func (e env) table(ctx context.Context, name string) (Table, error) {
	t, ok, err := e.in.Table(ctx, e.r, e.schema, name)
	if err != nil {
		return Table{}, err
	}
	if !ok {
		return Table{}, notFound("table", name)
	}
	return t, nil
}

func (e env) createTable(ctx context.Context) (built, error) {
	if e.spec.Table == nil {
		return built{}, errs.New(errs.InvalidArgument, "create_table needs a table definition.").WithDetail("field: table")
	}
	if err := e.spec.Table.validate(e.d); err != nil {
		return built{}, err
	}
	if err := checkOptionWords(*e.spec.Table); err != nil {
		return built{}, err
	}
	want, warn, err := normalize(e.d, e.schema, *e.spec.Table)
	if err != nil {
		return built{}, err
	}
	_, exists, err := e.in.Table(ctx, e.r, e.schema, want.Name)
	if err != nil {
		return built{}, err
	}
	if exists {
		if e.spec.IfNotExists {
			return built{warnings: []string{"The table already exists; nothing to create."}}, nil
		}
		return built{}, conflict("table", want.Name)
	}
	steps := createSteps(e.d, e.schema, want, e.spec.IfNotExists)
	steps[0].Risks = append(steps[0].Risks, risk(LevelInfo, RiskLock, "A new table: nothing else is locked."))
	for _, f := range want.ForeignKeys {
		if f.RefTable != want.Name {
			steps[0].Risks = append(steps[0].Risks, risk(LevelInfo, RiskDependency, "The foreign key "+f.Name+" needs the table "+f.RefTable+" to exist and its columns to be unique."))
		}
	}
	return built{steps: steps, warnings: warn}, nil
}

func (e env) alterTable(ctx context.Context) (built, error) {
	if e.spec.Table == nil {
		return built{}, errs.New(errs.InvalidArgument, "alter_table needs the wanted table definition.").WithDetail("field: table")
	}
	if err := e.spec.Table.validate(e.d); err != nil {
		return built{}, err
	}
	if err := checkOptionWords(*e.spec.Table); err != nil {
		return built{}, err
	}
	cur, err := e.table(ctx, e.spec.Table.Name)
	if err != nil {
		return built{}, err
	}
	want, warn, err := normalize(e.d, e.schema, *e.spec.Table)
	if err != nil {
		return built{}, err
	}
	cur = normalizeActual(e.d, e.schema, cur)
	df := diffTables(e.d, cur, want)
	if df.empty() {
		return built{warnings: warn}, nil
	}
	deps, err := e.in.Dependents(ctx, e.r, e.schema, cur.Name)
	if err != nil {
		return built{}, err
	}
	a := alterCtx{d: e.d, info: e.info, schema: e.schema, cur: cur, want: want, df: df}
	if e.d == domain.DialectSQLite && df.sqliteNeedsRebuild() {
		if a.deps, err = sqliteDependents(ctx, e.r, e.schema, cur.Name); err != nil {
			return built{}, err
		}
	}
	steps, _, err := alterSteps(a)
	if err != nil {
		return built{}, err
	}
	b := built{steps: steps, warnings: warn, deps: deps}
	if len(df.drops) > 0 || len(df.renames) > 0 || len(df.changes) > 0 {
		b.warnings = append(b.warnings, depWarnings(deps)...)
	}
	b.tx = e.d == domain.DialectSQLite && df.sqliteNeedsRebuild()
	return b, nil
}

// sqliteDependents lists the views and triggers a rebuild drops and creates again, in creation order.
func sqliteDependents(ctx context.Context, r Reader, schema, name string) ([]sqliteObject, error) {
	d := r.Dialect
	rows, err := r.Query(ctx, `SELECT type, name, sql FROM `+quoteIdent(d, schema)+`.sqlite_master WHERE type IN ('view', 'trigger') AND sql IS NOT NULL
		AND (tbl_name = `+quoteString(d, name)+` OR sql LIKE `+quoteString(d, "%"+likeEscape(name)+"%")+` ESCAPE '\') ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	var out []sqliteObject
	for _, o := range rows {
		out = append(out, sqliteObject{typ: o.S(0), name: o.S(1), sql: strings.TrimSpace(o.S(2))})
	}
	return out, nil
}

func (e env) dropTable(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	cur, err := e.table(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if s.Cascade && d != domain.DialectPostgres {
		return built{}, errs.New(errs.InvalidArgument, "CASCADE on a drop works in PostgreSQL only.").WithDetail("field: cascade")
	}
	deps, err := e.in.Dependents(ctx, e.r, e.schema, cur.Name)
	if err != nil {
		return built{}, err
	}
	sql := "DROP TABLE IF EXISTS " + qualified(d, e.schema, cur.Name)
	rs := destructiveDrop("table")
	switch {
	case s.Cascade:
		sql += " CASCADE"
		rs = append(rs, risk(LevelDestructive, RiskDependency, "CASCADE also drops the views that read the table and the foreign keys that point at it."))
	case len(deps) > 0 && d == domain.DialectPostgres:
		rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while views or foreign keys depend on the table; CASCADE would drop them too."))
	case len(deps) > 0 && mysqlFamily(d):
		rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while another table has a foreign key to this one; views that read it break silently."))
	case len(deps) > 0:
		rs = append(rs, risk(LevelDestructive, RiskDependency, "With foreign keys on, SQLite deletes the rows first, which runs ON DELETE actions (including CASCADE) of tables that reference this one."))
	}
	switch d {
	case domain.DialectPostgres:
		rs = append(rs, risk(LevelInfo, RiskLock, "Takes an ACCESS EXCLUSIVE lock and waits for running queries on the table."))
	case domain.DialectSQLite:
		rs = append(rs, risk(LevelInfo, RiskLock, "Takes the database write lock."))
	default:
		rs = append(rs, risk(LevelInfo, RiskNotTransactions, "Commits at once and cannot be rolled back."), risk(LevelInfo, RiskLock, "Waits for a metadata lock behind running transactions."))
	}
	return built{steps: []Step{{SQL: sql, Purpose: "Drop the table " + cur.Name + ".", Risks: rs}}, deps: deps, warnings: depWarnings(deps)}, nil
}

func (e env) truncateTable(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	cur, err := e.table(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if s.Cascade && d != domain.DialectPostgres {
		return built{}, errs.New(errs.InvalidArgument, "CASCADE on a truncate works in PostgreSQL only.").WithDetail("field: cascade")
	}
	deps, err := e.in.Dependents(ctx, e.r, e.schema, cur.Name)
	if err != nil {
		return built{}, err
	}
	var refs []Dependency
	for _, dp := range deps {
		if dp.Kind == "foreign_key" {
			refs = append(refs, dp)
		}
	}
	q := qualified(d, e.schema, cur.Name)
	rs := []Risk{risk(LevelDestructive, RiskDataLoss, "Every row is deleted."), risk(LevelDestructive, RiskIrreversible, "There is no undo outside a transaction; restore from a backup.")}
	var sql string
	switch d {
	case domain.DialectPostgres:
		sql = "TRUNCATE TABLE " + q
		if s.Cascade {
			sql += " CASCADE"
			rs = append(rs, risk(LevelDestructive, RiskDependency, "CASCADE also empties every table that has a foreign key to this one."))
		} else if len(refs) > 0 {
			rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while other tables have a foreign key to this one; CASCADE would empty them too."))
		}
		rs = append(rs, risk(LevelInfo, RiskLock, "Takes an ACCESS EXCLUSIVE lock; fast, and it can be rolled back inside a transaction."))
	case domain.DialectSQLite:
		sql = "DELETE FROM " + q
		rs = append(rs, risk(LevelWarning, RiskLongRunning, "SQLite has no TRUNCATE: the rows are deleted one by one under the database write lock."))
		if len(refs) > 0 {
			rs = append(rs, risk(LevelDestructive, RiskDependency, "ON DELETE actions of tables that reference this one run, CASCADE included."))
		}
	default:
		sql = "TRUNCATE TABLE " + q
		rs = append(rs, risk(LevelInfo, RiskNotTransactions, "Commits at once and cannot be rolled back; resets AUTO_INCREMENT."), risk(LevelInfo, RiskLock, "Drops and re-creates the table; waits for a metadata lock."))
		if len(refs) > 0 {
			rs = append(rs, risk(LevelWarning, RiskMayFail, "Fails while another table has a foreign key to this one."))
		}
	}
	return built{steps: []Step{{SQL: sql, Purpose: "Delete every row of " + cur.Name + ".", Risks: rs}}, deps: deps, warnings: depWarnings(deps)}, nil
}

func (e env) renameTable(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("new table", s.NewName); err != nil {
		return built{}, err
	}
	cur, err := e.table(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if _, taken, err := e.in.Table(ctx, e.r, e.schema, s.NewName); err != nil {
		return built{}, err
	} else if taken {
		return built{}, conflict("table", s.NewName)
	}
	deps, err := e.in.Dependents(ctx, e.r, e.schema, cur.Name)
	if err != nil {
		return built{}, err
	}
	rs := []Risk{risk(LevelWarning, RiskBreaking, "Queries, routines and applications that use the old name stop working.")}
	switch d {
	case domain.DialectPostgres:
		rs = append(rs, risk(LevelInfo, RiskLock, "Brief ACCESS EXCLUSIVE lock; views and foreign keys follow the new name."))
	case domain.DialectSQLite:
		rs = append(rs, risk(LevelInfo, RiskLock, "Brief write lock; views, triggers and foreign keys that name the table are updated."))
	default:
		rs = append(rs, risk(LevelWarning, RiskDependency, "Views and routines are not updated and break if they use the old name."), risk(LevelInfo, RiskNotTransactions, "Commits at once."))
	}
	sql := "ALTER TABLE " + qualified(d, e.schema, cur.Name) + " RENAME TO " + quoteIdent(d, s.NewName)
	return built{steps: []Step{{SQL: sql, Purpose: "Rename " + cur.Name + " to " + s.NewName + ".", Risks: rs}}, deps: deps, warnings: depWarnings(deps)}, nil
}

func (e env) copyTable(ctx context.Context) (built, error) {
	s, d := e.spec, e.d
	if err := validIdent("new table", s.NewName); err != nil {
		return built{}, err
	}
	cur, err := e.table(ctx, s.Name)
	if err != nil {
		return built{}, err
	}
	if _, taken, err := e.in.Table(ctx, e.r, e.schema, s.NewName); err != nil {
		return built{}, err
	} else if taken {
		return built{}, conflict("table", s.NewName)
	}
	src, dst := qualified(d, e.schema, cur.Name), qualified(d, e.schema, s.NewName)
	var steps []Step
	var warn []string
	switch d {
	case domain.DialectPostgres:
		steps = append(steps, Step{SQL: "CREATE TABLE " + dst + " (LIKE " + src + " INCLUDING ALL)", Purpose: "Create " + s.NewName + " with the structure of " + cur.Name + "."})
		warn = append(warn, "Foreign keys are not copied. Columns that use a serial default keep using the original sequence.")
	case domain.DialectSQLite:
		copyT := normalizeActual(d, e.schema, cur)
		copyT.Name, copyT.Uniques, copyT.Indexes, copyT.Checks, copyT.ForeignKeys = s.NewName, nil, nil, nil, nil
		for _, u := range cur.Uniques {
			copyT.Uniques = append(copyT.Uniques, Unique{Columns: u.Columns})
		}
		for _, c := range cur.Checks {
			copyT.Checks = append(copyT.Checks, Check{Expr: c.Expr})
		}
		for _, f := range cur.ForeignKeys {
			f.Name = ""
			copyT.ForeignKeys = append(copyT.ForeignKeys, f)
		}
		for _, x := range cur.Indexes {
			if x.Raw == "" {
				x.Name = ""
				copyT.Indexes = append(copyT.Indexes, x)
			}
		}
		norm, _, err := normalize(d, e.schema, copyT)
		if err != nil {
			return built{}, err
		}
		steps = createSteps(d, e.schema, norm, false)
		warn = append(warn, "Partial and expression indexes are not copied.")
	default:
		steps = append(steps, Step{SQL: "CREATE TABLE " + dst + " LIKE " + src, Purpose: "Create " + s.NewName + " with the structure of " + cur.Name + "."})
		warn = append(warn, "Foreign keys are not copied.")
	}
	if s.WithData {
		cp := Step{SQL: "INSERT INTO " + dst + " SELECT * FROM " + src, Purpose: "Copy every row of " + cur.Name + " into " + s.NewName + ".",
			Risks: []Risk{risk(LevelWarning, RiskLongRunning, "Copies every row; time and disk use grow with the table size."),
				risk(LevelWarning, RiskMayFail, "Fails if the copy would break a constraint of the new table.")}}
		steps = append(steps, cp)
		if d == domain.DialectPostgres {
			for _, c := range cur.Columns {
				if c.Identity {
					col := quoteIdent(d, c.Name)
					steps = append(steps, Step{Purpose: "Move the identity counter of " + c.Name + " past the copied rows.",
						SQL: "SELECT setval(pg_get_serial_sequence(" + quoteString(d, dst) + ", " + quoteString(d, c.Name) + "), COALESCE((SELECT max(" + col + ") FROM " + dst + "), 0) + 1, false)"})
				}
			}
		}
	}
	if d != domain.DialectPostgres && d != domain.DialectSQLite {
		steps[0].Risks = append(steps[0].Risks, risk(LevelInfo, RiskNotTransactions, "Commits at once."))
	}
	return built{steps: steps, warnings: warn}, nil
}
