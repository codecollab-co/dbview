package ddl

import (
	"strings"
)

// sqliteObject is a view or trigger that a table rebuild must drop and create again.
type sqliteObject struct {
	typ, name, sql string
}

// simpleSQLiteAdd reports whether ADD COLUMN can add the column: SQLite refuses a NOT NULL column without a constant
// default, a non-constant default and a primary key or auto-increment column.
func simpleSQLiteAdd(c Column) bool {
	if c.Identity {
		return false
	}
	if c.Default != "" && !reLiteral.MatchString(strings.TrimSpace(c.Default)) {
		return false
	}
	return !c.NotNull || c.Default != ""
}

func (df tableDiff) sqliteNeedsRebuild() bool {
	if len(df.drops) > 0 || len(df.changes) > 0 || df.pkDrop != nil || df.pkAdd != nil ||
		len(df.uqDrop)+len(df.uqAdd)+len(df.ckDrop)+len(df.ckAdd)+len(df.fkDrop)+len(df.fkAdd) > 0 {
		return true
	}
	for _, c := range df.adds {
		if !simpleSQLiteAdd(c) {
			return true
		}
	}
	return false
}

func alterSQLite(a alterCtx) []Step {
	d, df := a.d, a.df
	var st []Step
	if !df.sqliteNeedsRebuild() {
		for _, p := range df.renames {
			st = append(st, a.step(a.alter("RENAME COLUMN "+quoteIdent(d, p.cur.Name)+" TO "+quoteIdent(d, p.want.Name)), "Rename column "+p.cur.Name+" to "+p.want.Name+".",
				renameColumnRisk(), risk(LevelInfo, RiskLock, "Takes the database write lock for a moment; indexes and views follow the new name.")))
		}
		for _, c := range df.adds {
			st = append(st, a.step(a.alter("ADD COLUMN "+colSQL(d, c, false)), "Add column "+c.Name+".", addColumnRisks(a, c)...))
		}
		for _, x := range df.ixDrop {
			st = append(st, a.step("DROP INDEX "+qualified(d, a.schema, x.Name), "Drop the index "+x.Name+".", risk(LevelInfo, RiskLock, "Queries that used the index may get slower.")))
		}
		for _, x := range df.ixAdd {
			st = append(st, a.step(indexSQL(d, a.schema, a.cur.Name, x), "Create the index "+x.Name+".", risk(LevelInfo, RiskLock, "Holds the database write lock while it builds.")))
		}
		return st
	}
	return rebuildSQLite(a)
}

// rebuildSQLite is SQLite's documented way to change a table's structure: build the new table, copy, drop, rename.
func rebuildSQLite(a alterCtx) []Step {
	d, df := a.d, a.df
	tmp := a.cur.Name + "__dbview_new"
	var st []Step
	ctl := func(sql, purpose string) { st = append(st, Step{SQL: sql, Purpose: purpose}) }

	ctl("PRAGMA foreign_keys = OFF", "Stop foreign keys from firing while the table is swapped (this cannot change inside a transaction).")
	ctl("BEGIN", "Start the transaction: if any step fails, nothing changes.")
	for _, o := range a.deps {
		st = append(st, a.step("DROP "+strings.ToUpper(o.typ)+" "+qualified(d, a.schema, o.name), "Drop the "+o.typ+" "+o.name+"; it is created again after the swap.",
			risk(LevelInfo, RiskDependency, "Created again from its saved text below.")))
	}

	nt := a.want
	nt.Name = tmp
	create := createSteps(d, a.schema, nt, false)[0]
	create.Purpose = "Create the new version of " + a.cur.Name + " under a temporary name."
	create.Risks = append(create.Risks, risk(LevelWarning, RiskRewrite, "SQLite copies every row into the new table."))
	st = append(st, create)

	var dst, src []string
	for _, p := range df.pairs {
		dst, src = append(dst, quoteIdent(d, p.want.Name)), append(src, quoteIdent(d, p.cur.Name))
	}
	copyStep := a.step("INSERT INTO "+qualified(d, a.schema, tmp)+" ("+strings.Join(dst, ", ")+") SELECT "+strings.Join(src, ", ")+" FROM "+a.tbl(),
		"Copy the rows into the new table.", risk(LevelWarning, RiskLongRunning, "Copies every row; time grows with the table size, and the database is write-locked meanwhile."))
	for _, c := range df.drops {
		copyStep.Risks = append(copyStep.Risks, risk(LevelDestructive, RiskDataLoss, "The values of the dropped column "+c.Name+" are not copied."))
	}
	for _, c := range df.adds {
		if c.NotNull && c.Default == "" {
			copyStep.Risks = append(copyStep.Risks, risk(LevelWarning, RiskMayFail, "Column "+c.Name+" is NOT NULL without a default: fails when the table has rows."))
		}
	}
	for _, ch := range df.changes {
		if ch.nullable && ch.want.NotNull {
			copyStep.Risks = append(copyStep.Risks, risk(LevelWarning, RiskMayFail, "Column "+ch.want.Name+" becomes NOT NULL: fails if it holds NULL."))
		}
		if ch.typ {
			copyStep.Risks = append(copyStep.Risks, risk(LevelWarning, RiskMayFail, "Column "+ch.want.Name+" changes type; SQLite converts values by the new column affinity and may change them."))
		}
	}
	for _, f := range df.fkAdd {
		copyStep.Risks = append(copyStep.Risks, risk(LevelWarning, RiskMayFail, "The foreign key "+f.Name+" is checked after the copy; a row without a parent fails the plan and it is rolled back."))
	}
	for _, u := range df.uqAdd {
		copyStep.Risks = append(copyStep.Risks, risk(LevelWarning, RiskMayFail, "Duplicates in "+joinNames(u.Columns)+" make the copy fail."))
	}
	for _, c := range a.want.Columns {
		if c.Identity {
			copyStep.Risks = append(copyStep.Risks, risk(LevelInfo, RiskBreaking, "The auto-increment counter continues from the largest id that is copied."))
		}
	}
	st = append(st, copyStep)

	st = append(st, a.step("DROP TABLE "+a.tbl(), "Drop the old table.", risk(LevelDestructive, RiskIrreversible, "The old table is gone once the transaction commits; a failure before that rolls everything back.")))
	st = append(st, a.step("ALTER TABLE "+qualified(d, a.schema, tmp)+" RENAME TO "+quoteIdent(d, a.cur.Name), "Give the new table the old name."))
	for _, x := range a.want.Indexes {
		if x.Raw == "" {
			st = append(st, a.step(indexSQL(d, a.schema, a.cur.Name, x), "Create the index "+x.Name+"."))
		}
	}
	for _, x := range a.cur.Indexes {
		if x.Raw != "" { // an index SQLite cannot be told about field by field is created again from its own text
			st = append(st, Step{SQL: x.Raw, Purpose: "Create the index " + x.Name + " again from its saved definition."})
		}
	}
	for _, o := range a.deps {
		st = append(st, Step{SQL: o.sql, Purpose: "Create the " + o.typ + " " + o.name + " again from its saved definition.", Passthrough: o.typ == "trigger"})
	}
	if len(a.want.ForeignKeys) > 0 || len(a.cur.ForeignKeys) > 0 {
		st = append(st, Step{SQL: "PRAGMA " + quoteIdent(d, a.schema) + ".foreign_key_check(" + quoteIdent(d, a.cur.Name) + ")", Check: true,
			Purpose: "Check that every row still has its parent; a row that does not fails the plan and rolls it back."})
	}
	ctl("COMMIT", "Make the change permanent.")
	ctl("PRAGMA foreign_keys = ON", "Turn foreign keys back on.")
	return st
}
