package ddl

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// alterCtx is what the renderers know about the table being changed.
type alterCtx struct {
	d      domain.Dialect
	info   driver.ServerInfo
	schema string
	cur    Table
	want   Table
	df     tableDiff
	deps   []sqliteObject
}

func (a alterCtx) tbl() string { return qualified(a.d, a.schema, a.cur.Name) }

func (a alterCtx) alter(clause string) string { return "ALTER TABLE " + a.tbl() + " " + clause }

var reLen = regexp.MustCompile(`\((\d+)`)

// shrinks reports whether the new type has a smaller length than the old one.
func shrinks(oldT, newT string) bool {
	o, n := reLen.FindStringSubmatch(oldT), reLen.FindStringSubmatch(newT)
	if o == nil || n == nil {
		return false
	}
	a, _ := strconv.Atoi(o[1])
	b, _ := strconv.Atoi(n[1])
	return b < a
}

// alterSteps renders a diff for the dialect. The bool says whether the steps can run in one transaction.
func alterSteps(a alterCtx) ([]Step, bool, error) {
	switch a.d {
	case domain.DialectPostgres:
		return alterPG(a), true, nil
	case domain.DialectSQLite:
		return alterSQLite(a), true, nil
	}
	return alterMySQL(a)
}

// typeChangeRisks describes a retype for the dialect.
func typeChangeRisks(a alterCtx, c colChange) []Risk {
	var rs []Risk
	switch a.d {
	case domain.DialectPostgres:
		rs = append(rs, risk(LevelWarning, RiskRewrite, "Changing a column type rewrites the table under an ACCESS EXCLUSIVE lock (reads and writes wait) unless the types are binary compatible."))
	case domain.DialectSQLite:
		rs = append(rs, risk(LevelWarning, RiskRewrite, "SQLite rebuilds the table to change a type."))
	default:
		rs = append(rs, risk(LevelWarning, RiskRewrite, "MODIFY COLUMN usually rebuilds the table; writes wait while it copies on large tables."))
	}
	rs = append(rs, risk(LevelWarning, RiskMayFail, "Values that do not convert to the new type make the statement fail."))
	if shrinks(c.cur.Native, c.want.Native) {
		rs = append(rs, risk(LevelDestructive, RiskDataLoss, "The new type is shorter than the old one: longer values are rejected, or cut off by MySQL and MariaDB outside strict mode."))
	}
	return rs
}

func dropColumnRisks() []Risk {
	return []Risk{risk(LevelDestructive, RiskDataLoss, "Every value in the column is deleted."), risk(LevelDestructive, RiskIrreversible, "There is no undo; restore from a backup.")}
}

func renameColumnRisk() Risk {
	return risk(LevelWarning, RiskBreaking, "Queries, routines and applications that use the old column name stop working.")
}

func notNullRisk(a alterCtx) Risk {
	if a.d == domain.DialectPostgres {
		return risk(LevelWarning, RiskLock, "SET NOT NULL scans the table under an ACCESS EXCLUSIVE lock and fails if a NULL exists.")
	}
	return risk(LevelWarning, RiskMayFail, "Fails if the column holds NULL.")
}

func addColumnRisks(a alterCtx, c Column) []Risk {
	var rs []Risk
	switch a.d {
	case domain.DialectPostgres:
		if c.Default != "" && !atLeast(a.info, 11, 0) {
			rs = append(rs, risk(LevelWarning, RiskRewrite, "Before PostgreSQL 11 a column with a default rewrites the table."))
		} else {
			rs = append(rs, risk(LevelInfo, RiskLock, "Takes a brief ACCESS EXCLUSIVE lock; no rewrite for a constant default."))
		}
	case domain.DialectSQLite:
		rs = append(rs, risk(LevelInfo, RiskLock, "Takes the database write lock for a moment."))
	default:
		if a.d == domain.DialectMySQL && atLeast(a.info, 8, 0) || a.d == domain.DialectMariaDB && atLeast(a.info, 10, 3) {
			rs = append(rs, risk(LevelInfo, RiskLock, "Usually an instant, metadata-only change; waits for running transactions on the table."))
		} else {
			rs = append(rs, risk(LevelWarning, RiskRewrite, "This server version copies the table to add a column."))
		}
	}
	if c.NotNull && c.Default == "" && !c.Identity && a.d != domain.DialectMySQL && a.d != domain.DialectMariaDB {
		rs = append(rs, risk(LevelWarning, RiskMayFail, "NOT NULL without a default fails when the table already has rows."))
	}
	return rs
}

func (a alterCtx) step(sql, purpose string, rs ...Risk) Step {
	return Step{SQL: sql, Purpose: purpose, Risks: rs}
}

func alterPG(a alterCtx) []Step {
	d, df := a.d, a.df
	var st []Step
	add := func(sql, purpose string, rs ...Risk) { st = append(st, a.step(sql, purpose, rs...)) }
	dropC := func(name string) string { return a.alter("DROP CONSTRAINT " + quoteIdent(d, name)) }

	for _, f := range df.fkDrop {
		add(dropC(f.Name), "Drop the foreign key "+f.Name+".", risk(LevelWarning, RiskDependency, "Rows are no longer checked against the referenced table."))
	}
	for _, c := range df.ckDrop {
		add(dropC(c.Name), "Drop the check "+c.Name+".", risk(LevelWarning, RiskDependency, "The condition is no longer enforced."))
	}
	for _, u := range df.uqDrop {
		add(dropC(u.Name), "Drop the unique constraint "+u.Name+".", risk(LevelWarning, RiskDependency, "Duplicates become possible; a foreign key that needs this constraint blocks the drop."))
	}
	for _, x := range df.ixDrop {
		add("DROP INDEX "+qualified(d, a.schema, x.Name), "Drop the index "+x.Name+".", risk(LevelInfo, RiskLock, "Brief lock. Queries that used the index may get slower."))
	}
	if df.pkDrop != nil {
		add(dropC(df.pkDrop.Name), "Drop the primary key.", risk(LevelWarning, RiskDependency, "Foreign keys that reference the key block the drop."), risk(LevelInfo, RiskLock, "Takes an ACCESS EXCLUSIVE lock."))
	}
	for _, p := range df.renames {
		add(a.alter("RENAME COLUMN "+quoteIdent(d, p.cur.Name)+" TO "+quoteIdent(d, p.want.Name)), "Rename column "+p.cur.Name+" to "+p.want.Name+".",
			renameColumnRisk(), risk(LevelInfo, RiskLock, "Brief ACCESS EXCLUSIVE lock; views and indexes follow the new name."))
	}
	for _, c := range df.drops {
		add(a.alter("DROP COLUMN "+quoteIdent(d, c.Name)), "Drop column "+c.Name+".", append(dropColumnRisks(), risk(LevelInfo, RiskLock, "Brief ACCESS EXCLUSIVE lock; the space is reclaimed later by VACUUM."))...)
	}
	for _, c := range df.adds {
		add(a.alter("ADD COLUMN "+colSQL(d, c, false)), "Add column "+c.Name+".", addColumnRisks(a, c)...)
		if c.Comment != "" {
			add(pgColumnComment(a, c.Name, c.Comment), "Set the comment of column "+c.Name+".")
		}
	}
	for _, ch := range df.changes {
		col := quoteIdent(d, ch.want.Name)
		curDefault := ch.cur.Default
		if (ch.typ || ch.identity && ch.want.Identity) && curDefault != "" {
			add(a.alter("ALTER COLUMN "+col+" DROP DEFAULT"), "Drop the default of "+ch.want.Name+" before the change.", risk(LevelInfo, RiskLock, "Brief lock."))
			curDefault = ""
		}
		if ch.typ {
			add(a.alter("ALTER COLUMN "+col+" TYPE "+ch.want.Native+" USING "+col+"::"+ch.want.Native), "Change the type of "+ch.want.Name+" to "+ch.want.Native+".", typeChangeRisks(a, ch)...)
		}
		if ch.nullable {
			if ch.want.NotNull {
				add(a.alter("ALTER COLUMN "+col+" SET NOT NULL"), "Make "+ch.want.Name+" required.", notNullRisk(a))
			} else {
				add(a.alter("ALTER COLUMN "+col+" DROP NOT NULL"), "Allow NULL in "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Brief lock; no scan."))
			}
		}
		if ch.identity {
			if ch.want.Identity {
				add(a.alter("ALTER COLUMN "+col+" ADD GENERATED BY DEFAULT AS IDENTITY"), "Make "+ch.want.Name+" an identity column.", risk(LevelWarning, RiskMayFail, "The column must be NOT NULL and have no default."))
			} else {
				add(a.alter("ALTER COLUMN "+col+" DROP IDENTITY"), "Remove the identity from "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Brief lock; new rows need an explicit value."))
			}
		}
		if wd := ch.want.Default; canonDefault(d, wd) != canonDefault(d, curDefault) {
			if wd == "" {
				add(a.alter("ALTER COLUMN "+col+" DROP DEFAULT"), "Remove the default of "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Brief lock."))
			} else {
				add(a.alter("ALTER COLUMN "+col+" SET DEFAULT "+defaultSQL(d, wd)), "Set the default of "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Brief lock; existing rows are not changed."))
			}
		}
		if ch.comment {
			add(pgColumnComment(a, ch.want.Name, ch.want.Comment), "Set the comment of column "+ch.want.Name+".")
		}
	}
	if df.pkAdd != nil {
		add(a.alter("ADD "+pkSQL(d, *df.pkAdd)), "Add the primary key.", risk(LevelWarning, RiskLock, "Builds a unique index and blocks writes while it does; fails on NULLs or duplicates."))
	}
	for _, u := range df.uqAdd {
		add(a.alter("ADD "+uniqueSQL(d, u)), "Add the unique constraint "+u.Name+".", risk(LevelWarning, RiskLock, "Builds a unique index and blocks writes while it does; fails on duplicates."))
	}
	for _, c := range df.ckAdd {
		add(a.alter("ADD "+checkSQL(d, c)), "Add the check "+c.Name+".", risk(LevelWarning, RiskLock, "Checks every row under an ACCESS EXCLUSIVE lock; fails if one row breaks it. Add it NOT VALID by hand to avoid the scan."))
	}
	for _, x := range df.ixAdd {
		add(indexSQL(d, a.schema, a.cur.Name, x), "Create the index "+x.Name+".", risk(LevelWarning, RiskLock, "Blocks writes while it builds (CREATE INDEX CONCURRENTLY avoids that but cannot run in a transaction)."))
	}
	for _, f := range df.fkAdd {
		add(a.alter("ADD "+fkSQL(d, a.schema, f)), "Add the foreign key "+f.Name+".", risk(LevelWarning, RiskLock, "Checks every row; takes a SHARE ROW EXCLUSIVE lock on both tables. Fails if a row has no parent."))
	}
	if df.commentChanged {
		val := "NULL"
		if a.want.Comment != "" {
			val = quoteString(d, a.want.Comment)
		}
		add("COMMENT ON TABLE "+a.tbl()+" IS "+val, "Set the table comment.")
	}
	return st
}

func pgColumnComment(a alterCtx, col, text string) string {
	val := "NULL"
	if text != "" {
		val = quoteString(a.d, text)
	}
	return "COMMENT ON COLUMN " + a.tbl() + "." + quoteIdent(a.d, col) + " IS " + val
}

func alterMySQL(a alterCtx) ([]Step, bool, error) {
	d, df := a.d, a.df
	maria := d == domain.DialectMariaDB
	if len(df.renames) > 0 && (!maria && !atLeast(a.info, 8, 0) || maria && !atLeast(a.info, 10, 5)) {
		return nil, false, errs.New(errs.NotSupported, "This server version has no RENAME COLUMN.").WithHint("Rename the column with CHANGE by hand, or upgrade to MySQL 8.0 or MariaDB 10.5.")
	}
	var st []Step
	add := func(sql, purpose string, rs ...Risk) { st = append(st, a.step(sql, purpose, rs...)) }
	inplace := risk(LevelInfo, RiskLock, "Runs in place while reads and writes continue, after a short metadata lock wait.")

	for _, f := range df.fkDrop {
		add(a.alter("DROP FOREIGN KEY "+quoteIdent(d, f.Name)), "Drop the foreign key "+f.Name+".", risk(LevelWarning, RiskDependency, "Rows are no longer checked against the referenced table."))
	}
	for _, c := range df.ckDrop {
		kw := "DROP CHECK "
		if maria {
			kw = "DROP CONSTRAINT "
		}
		add(a.alter(kw+quoteIdent(d, c.Name)), "Drop the check "+c.Name+".", risk(LevelWarning, RiskDependency, "The condition is no longer enforced."))
	}
	for _, u := range df.uqDrop {
		add("DROP INDEX "+quoteIdent(d, u.Name)+" ON "+a.tbl(), "Drop the unique constraint "+u.Name+".", risk(LevelWarning, RiskDependency, "Duplicates become possible."), inplace)
	}
	for _, x := range df.ixDrop {
		add("DROP INDEX "+quoteIdent(d, x.Name)+" ON "+a.tbl(), "Drop the index "+x.Name+".", risk(LevelInfo, RiskLock, "Queries that used the index may get slower."), inplace)
	}
	if df.pkDrop != nil {
		add(a.alter("DROP PRIMARY KEY"), "Drop the primary key.", risk(LevelWarning, RiskDependency, "Foreign keys that reference the key block the drop; the table is rebuilt."), risk(LevelWarning, RiskRewrite, "Rebuilds the table."))
	}
	for _, p := range df.renames {
		add(a.alter("RENAME COLUMN "+quoteIdent(d, p.cur.Name)+" TO "+quoteIdent(d, p.want.Name)), "Rename column "+p.cur.Name+" to "+p.want.Name+".",
			renameColumnRisk(), risk(LevelWarning, RiskDependency, "Views and routines are not updated and break if they use the old name."))
	}
	for _, c := range df.drops {
		rs := dropColumnRisks()
		if d == domain.DialectMySQL && atLeast(a.info, 8, 0) && atLeast(a.info, 8, 29) || maria && atLeast(a.info, 10, 4) {
			rs = append(rs, risk(LevelInfo, RiskLock, "Instant on this server version for most tables."))
		} else {
			rs = append(rs, risk(LevelWarning, RiskRewrite, "Rebuilds the table on this server version."))
		}
		add(a.alter("DROP COLUMN "+quoteIdent(d, c.Name)), "Drop column "+c.Name+".", rs...)
	}
	for _, c := range df.adds {
		add(a.alter("ADD COLUMN "+colSQL(d, c, false)), "Add column "+c.Name+".", addColumnRisks(a, c)...)
	}
	for _, ch := range df.changes {
		onlyDefault := ch.def && !ch.typ && !ch.nullable && !ch.identity && !ch.comment
		if onlyDefault {
			if ch.want.Default == "" {
				add(a.alter("ALTER COLUMN "+quoteIdent(d, ch.want.Name)+" DROP DEFAULT"), "Remove the default of "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Metadata only; existing rows are not changed."))
			} else {
				add(a.alter("ALTER COLUMN "+quoteIdent(d, ch.want.Name)+" SET DEFAULT "+defaultSQL(d, ch.want.Default)), "Set the default of "+ch.want.Name+".", risk(LevelInfo, RiskLock, "Metadata only; existing rows are not changed."))
			}
			continue
		}
		var rs []Risk
		switch {
		case ch.typ:
			rs = typeChangeRisks(a, ch)
		case ch.nullable && ch.want.NotNull:
			rs = []Risk{notNullRisk(a), risk(LevelWarning, RiskRewrite, "Rebuilds the table; writes wait at the start and end.")}
		default:
			rs = []Risk{inplace}
		}
		rs = append(rs, risk(LevelInfo, RiskBreaking, "MODIFY COLUMN restates the whole column: a column-level character set or collation falls back to the table default."))
		add(a.alter("MODIFY COLUMN "+colSQL(d, ch.want, false)), "Change column "+ch.want.Name+".", rs...)
	}
	if df.pkAdd != nil {
		add(a.alter("ADD "+pkSQL(d, *df.pkAdd)), "Add the primary key.", risk(LevelWarning, RiskRewrite, "Rebuilds the table; fails on NULLs or duplicates."))
	}
	for _, u := range df.uqAdd {
		add(a.alter("ADD "+uniqueSQL(d, u)), "Add the unique constraint "+u.Name+".", risk(LevelWarning, RiskMayFail, "Fails on duplicates."), inplace)
	}
	for _, c := range df.ckAdd {
		add(a.alter("ADD "+checkSQL(d, c)), "Add the check "+c.Name+".", risk(LevelWarning, RiskMayFail, "Fails if a row breaks the condition; the table is copied while it checks."))
	}
	for _, x := range df.ixAdd {
		add(indexSQL(d, a.schema, a.cur.Name, x), "Create the index "+x.Name+".", inplace)
	}
	for _, f := range df.fkAdd {
		add(a.alter("ADD "+fkSQL(d, a.schema, f)), "Add the foreign key "+f.Name+".", risk(LevelWarning, RiskLock, "Copies the table and blocks writes while it checks every row (unless foreign_key_checks is off in the session); fails if a row has no parent."))
	}
	if df.commentChanged {
		add(a.alter("COMMENT = "+quoteString(d, a.want.Comment)), "Set the table comment.", risk(LevelInfo, RiskLock, "Metadata only."))
	}
	if df.engineChanged {
		add(a.alter("ENGINE = "+a.want.Engine), "Change the storage engine to "+a.want.Engine+".", risk(LevelWarning, RiskRewrite, "Rebuilds the table; writes wait."), risk(LevelWarning, RiskLongRunning, "Time grows with the table size."))
	}
	if df.charsetChanged {
		cs := a.want.Charset
		if cs == "" {
			cs, _, _ = strings.Cut(a.want.Collation, "_")
		}
		sql := a.alter("CONVERT TO CHARACTER SET " + cs)
		if a.want.Collation != "" {
			sql += " COLLATE " + a.want.Collation
		}
		add(sql, "Convert the table to character set "+cs+".", risk(LevelDestructive, RiskDataLoss, "Characters the new character set cannot hold are replaced or rejected."),
			risk(LevelWarning, RiskRewrite, "Rebuilds the table and every text column."))
	}
	return st, false, nil
}
