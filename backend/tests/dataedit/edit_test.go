package dataedit_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func js(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func vals(kv ...any) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = js(kv[i+1])
	}
	return m
}

func open(t *testing.T, b *backend, mode domain.AccessMode, table string) dataedit.Info {
	t.Helper()
	info, err := svc.Open(context.Background(), dataedit.OpenRequest{Connection: b.connect(t, mode), Table: table})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Discard(info.ID) })
	return info
}

func mustStage(t *testing.T, id string, ch ...dataedit.Change) dataedit.Info {
	t.Helper()
	info, err := svc.Stage(id, ch...)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func commit(t *testing.T, id string) dataedit.CommitResult {
	t.Helper()
	res, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: id, Caller: ui})
	if err != nil {
		t.Fatalf("%v\n%+v", err, res)
	}
	return res
}

func TestDescribeFindsKeysIdentityAndGeneratedColumns(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_describe")
		info := open(t, b, domain.ModeFull, tbl)
		if got := info.Table.PrimaryKey; len(got) != 1 || got[0] != "id" || info.KeySource != "primary key" {
			t.Fatalf("key: %+v", info)
		}
		var twice dataedit.Column
		for _, c := range info.Table.Columns {
			if c.Name == "twice" {
				twice = c
			}
		}
		if !twice.Generated || twice.Writable() {
			t.Fatalf("a generated column is not writable: %+v", twice)
		}
		if info.ReadOnlyReason != "" {
			t.Fatalf("a keyed table is editable: %q", info.ReadOnlyReason)
		}
	})
}

func TestInsertUpdateDeleteRoundTripWithNastyValues(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_nasty")
		info := open(t, b, domain.ModeFull, tbl)
		huge := strings.Repeat("héllo ", 200_000) // 1.4 MB
		nasty := "it's \"q\" \\ back\\slash 😀 \u202eevil\u202c ñ"
		change := dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", nasty, "note", "", "qty", 5, "big", "9007199254740993", "price", "12345678.90")}
		second := dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 2, "name", "plain", "note", nil, "doc", map[string]any{"a": []int{1, 2}, "é": "x"}, "data", `\x00ff10`, "flag", true)}
		third := dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 3, "name", "huge", "note", huge)}
		mustStage(t, info.ID, change, second, third)
		if b.dialect == domain.DialectPostgres || b.dialect == domain.DialectMySQL {
			mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 4, "name", "ts", "at", "2024-01-05 10:30:00+05:30")})
		}
		pv, err := svc.Preview(context.Background(), info.ID, ui)
		if err != nil || pv.Verdict != "allow" {
			t.Fatalf("%+v %v", pv, err)
		}
		if !strings.Contains(pv.Rows[0].Display, "INSERT INTO") || len(pv.Rows[0].Args) == 0 {
			t.Fatalf("a preview shows the SQL and binds the values: %+v", pv.Rows[0])
		}
		res := commit(t, info.ID)
		if !res.Committed || res.Rows[0].RowsAffected != 1 {
			t.Fatalf("%+v", res)
		}

		got := b.q(t, "SELECT name, note, big, price FROM "+b.id(tbl)+" WHERE id = 1")[0]
		if got[0].Text != nasty {
			t.Errorf("text %q", got[0].Text)
		}
		if got[1].Kind == domain.CellNull || got[1].Text != "" {
			t.Errorf("the empty string must stay empty, not NULL: %+v", got[1])
		}
		if got[2].String() != "9007199254740993" {
			t.Errorf("bigint past 2^53: %v", got[2])
		}
		if f, err := strconv.ParseFloat(got[3].String(), 64); err != nil || f != 12345678.9 {
			t.Errorf("decimal: %v", got[3])
		}
		length := "length"
		if b.dialect == domain.DialectMySQL || b.dialect == domain.DialectMariaDB {
			length = "CHAR_LENGTH"
		}
		if n := b.q(t, "SELECT "+length+"(note) FROM "+b.id(tbl)+" WHERE id = 3")[0][0].Int; n != int64(len([]rune(huge))) {
			t.Errorf("huge text length %d", n)
		}
		if row := b.q(t, "SELECT note, data FROM "+b.id(tbl)+" WHERE id = 2")[0]; row[0].Kind != domain.CellNull || !strings.Contains(row[1].Text, "00ff10") {
			t.Errorf("NULL and bytes: %+v", row)
		}

		// update with old values: changes name, clears note to NULL
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Old: vals("name", nasty, "note", ""),
			Set: vals("name", "renamed", "note", nil, "qty", 7)})
		res = commit(t, info.ID)
		row := b.q(t, "SELECT name, note, qty, twice FROM "+b.id(tbl)+" WHERE id = 1")[0]
		if row[0].Text != "renamed" || row[1].Kind != domain.CellNull || row[2].Int != 7 || row[3].Int != 14 {
			t.Fatalf("after update: %+v (%+v)", row, res)
		}

		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpDelete, Key: vals("id", 2)})
		commit(t, info.ID)
		if n := b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl)+" WHERE id = 2")[0][0].Int; n != 0 {
			t.Fatalf("the row is still there")
		}
	})
}

func TestTypedValuesPerDialect(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_types")
		info := open(t, b, domain.ModeFull, tbl)
		set := vals("id", 1, "name", "t", "dbl", 1.5, "flag", true, "doc", `{"k": [1, 2, null]}`)
		if b.dialect == domain.DialectPostgres {
			set["tags"] = js([]any{"a b", "c,d", nil, `q"x`})
			set["at"] = js("2024-01-05 10:30:00+05:30")
		}
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: set})
		commit(t, info.ID)
		row := b.q(t, "SELECT dbl, flag, doc, tags, at FROM "+b.id(tbl)+" WHERE id = 1")[0]
		if row[0].Float != 1.5 {
			t.Errorf("double %+v", row[0])
		}
		if row[1].String() != "true" && row[1].String() != "1" {
			t.Errorf("bool %+v", row[1])
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(row[2].Text), &doc); err != nil || len(doc["k"].([]any)) != 3 {
			t.Errorf("json %q %v", row[2].Text, err)
		}
		if b.dialect == domain.DialectPostgres {
			if row[3].Text != `{"a b","c,d",NULL,"q\"x"}` {
				t.Errorf("array %q", row[3].Text)
			}
			if !strings.Contains(row[4].Text, "05:00:00") { // the same instant in UTC
				t.Errorf("timestamptz %q", row[4].Text)
			}
		}
	})
}

func TestPostgresNaNAndInfinity(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		if b.dialect != domain.DialectPostgres {
			t.Skip("only PostgreSQL stores NaN")
		}
		tbl := b.items(t, "de_nan")
		info := open(t, b, domain.ModeFull, tbl)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "n", "dbl", "NaN")})
		commit(t, info.ID)
		if got := b.q(t, "SELECT dbl FROM "+b.id(tbl))[0][0]; got.Kind != domain.CellFloat || got.Float == got.Float {
			t.Fatalf("NaN came back as %+v", got)
		}
		// the old value NaN must still find the row
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Old: vals("dbl", "NaN"), Set: vals("dbl", "Infinity")})
		commit(t, info.ID)
	})
}

func TestNULLCharacterInText(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_nul")
		info := open(t, b, domain.ModeFull, tbl)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "a\x00b")})
		_, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui})
		if b.dialect == domain.DialectPostgres {
			if err == nil {
				t.Fatal("PostgreSQL cannot store a NUL, so the commit must fail")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := b.q(t, "SELECT name FROM "+b.id(tbl))[0][0].Text; got != "a\x00b" {
			t.Fatalf("NUL lost: %q", got)
		}
	})
}

func TestRollbackOnConstraintViolationMidway(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_rollback")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (2, 'existing')")
		info := open(t, b, domain.ModeFull, tbl)
		mustStage(t, info.ID,
			dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "one")},
			dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 2, "name", "duplicate key")},
			dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 3, "name", "three")})
		res, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui})
		if err == nil {
			t.Fatal("the duplicate key must fail the commit")
		}
		if c := errs.CodeOf(err); c != errs.ConstraintViolation {
			t.Errorf("code %s: %v", c, err)
		}
		want := []string{dataedit.StatusRolledBack, dataedit.StatusFailed, dataedit.StatusSkipped}
		for i, w := range want {
			if res.Rows[i].Status != w {
				t.Errorf("row %d is %q, want %q (%+v)", i, res.Rows[i].Status, w, res.Rows[i])
			}
		}
		if res.Committed || res.Rows[1].Error == nil {
			t.Errorf("%+v", res)
		}
		if n := b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl))[0][0].Int; n != 1 {
			t.Fatalf("nothing may be written: %d rows", n)
		}
	})
}

func TestTwoSessionsRacingTheSameRow(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_race")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name, qty) VALUES (1, 'start', 1), (2, 'other', 1)")
		a, c := open(t, b, domain.ModeFull, tbl), open(t, b, domain.ModeFull, tbl)
		change := func(name string) dataedit.Change {
			return dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Old: vals("name", "start"), Set: vals("name", name)}
		}
		other := dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 2), Set: vals("qty", 99)}
		mustStage(t, a.ID, change("from A"))
		mustStage(t, c.ID, other, change("from B")) // B also changes row 2, which must not stick when row 1 conflicts

		var wg sync.WaitGroup
		errsOut := make([]error, 2)
		for i, id := range []string{a.ID, c.ID} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errsOut[i] = svc.Commit(context.Background(), dataedit.CommitRequest{EditID: id, Caller: ui})
			}()
		}
		wg.Wait()
		wins := 0
		for _, err := range errsOut {
			if err == nil {
				wins++
			} else if errs.CodeOf(err) != errs.Conflict {
				t.Errorf("the loser must see CONFLICT: %v", err)
			}
		}
		if wins != 1 {
			t.Fatalf("exactly one commit wins, got %d (%v)", wins, errsOut)
		}
		name := b.q(t, "SELECT name FROM "+b.id(tbl)+" WHERE id = 1")[0][0].Text
		qty := b.q(t, "SELECT qty FROM "+b.id(tbl)+" WHERE id = 2")[0][0].Int
		if (name == "from A") == (errsOut[0] != nil) {
			t.Errorf("the winner's value must be stored, got %q", name)
		}
		if errsOut[1] != nil && qty == 99 {
			t.Errorf("the loser's other change must be rolled back with it")
		}
	})
}

func TestStaleOldValueIsRefusedAndPreviewShowsIt(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_stale")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (1, 'changed by someone')")
		info := open(t, b, domain.ModeFull, tbl)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Old: vals("name", "what I saw"), Set: vals("name", "mine")})
		pv, err := svc.Preview(context.Background(), info.ID, ui)
		if err != nil || pv.Ready || pv.Rows[0].Status != dataedit.StatusMissing || *pv.Rows[0].Matches != 0 {
			t.Fatalf("%+v %v", pv, err)
		}
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui}); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("%v", err)
		}
		if got := b.q(t, "SELECT name FROM "+b.id(tbl))[0][0].Text; got != "changed by someone" {
			t.Fatalf("%q", got)
		}
	})
}

// MySQL and MariaDB compare text by collation (case and trailing spaces ignored); the old-value check must not.
func TestOldValueComparisonIsExactForText(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_exact")
		for i, c := range []struct{ now, seen string }{{"A", "a"}, {"a ", "a"}, {"a", "a "}, {"\u00c9", "\u00e9"}} {
			id := i + 1
			b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES ("+strconv.Itoa(id)+", "+dataedit.Literal(b.dialect, domain.Text(c.now))+")")
			info := open(t, b, domain.ModeFull, tbl)
			mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", id), Old: vals("name", c.seen), Set: vals("name", "mine")})
			if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("%q changed to %q by someone else: %v", c.seen, c.now, err)
			}
			svc.Discard(info.ID)
		}
		// the exact value still matches, non-ASCII included
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (9, "+dataedit.Literal(b.dialect, domain.Text("h\u00e9llo \U0001F600 "))+")")
		info := open(t, b, domain.ModeFull, tbl)
		defer svc.Discard(info.ID)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 9), Old: vals("name", "h\u00e9llo \U0001F600 "), Set: vals("name", "mine")})
		if res, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui}); err != nil || !res.Committed {
			t.Fatalf("an exact old value must match: %v", err)
		}
	})
}

func TestModesGateTheCommit(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_modes")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (1, 'x')")
		write := dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Set: vals("name", "y")}
		name := func() string { return b.q(t, "SELECT name FROM "+b.id(tbl))[0][0].Text }

		ro := open(t, b, domain.ModeReadOnly, tbl) // a read-only connection can be inspected and staged...
		mustStage(t, ro.ID, write)
		if pv, err := svc.Preview(context.Background(), ro.ID, ui); err != nil || pv.Verdict != "block" || pv.Ready {
			t.Fatalf("preview of a read-only edit: %+v %v", pv, err)
		}
		_, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: ro.ID, Caller: ui, Confirm: true}) // ...but never committed, even confirmed
		if errs.CodeOf(err) != errs.ReadonlyBlocked || name() != "x" {
			t.Fatalf("read-only: %v (%q)", err, name())
		}

		ask := open(t, b, domain.ModeAsk, tbl)
		mustStage(t, ask.ID, write)
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: ask.ID, Caller: ui}); errs.CodeOf(err) != errs.NeedsApproval || name() != "x" {
			t.Fatalf("ask without confirm: %v", err)
		}
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: ask.ID, Caller: ui, Confirm: true}); err != nil || name() != "y" {
			t.Fatalf("ask with confirm: %v (%q)", err, name())
		}

		full := open(t, b, domain.ModeFull, tbl)
		mustStage(t, full.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Set: vals("name", "z")})
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: full.ID, Caller: guard.Caller{Type: guard.CallerCLI}}); errs.CodeOf(err) != errs.NeedsApproval {
			t.Fatalf("the CLI must confirm even on a full connection: %v", err)
		}
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: full.ID, Caller: ui}); err != nil || name() != "z" {
			t.Fatalf("the UI needs no confirmation on a full connection: %v", err)
		}
		// an agent caller is never allowed to edit through this path without a policy
		agent := open(t, b, domain.ModeFull, tbl)
		mustStage(t, agent.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("id", 1), Set: vals("name", "agent")})
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: agent.ID, Caller: guard.Caller{Type: guard.CallerMCP, Policy: guard.PolicyRead}, Confirm: true}); errs.CodeOf(err) != errs.PermissionDenied {
			t.Fatalf("agent: %v", err)
		}
	})
}

func TestTableWithoutKeyNeedsAChosenKeyAndNeverTouchesTwoRows(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.table(t, "de_nokey", "CREATE TABLE {t} (grp integer, label varchar(20))")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" VALUES (1, 'a'), (1, 'a'), (2, 'b')")
		info := open(t, b, domain.ModeFull, tbl)
		if len(info.KeyColumns) != 0 || info.ReadOnlyReason == "" {
			t.Fatalf("a table without a key says why it cannot be edited: %+v", info)
		}
		_, err := svc.Stage(info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("grp", 2), Set: vals("label", "z")})
		if errs.CodeOf(err) != errs.NoPrimaryKey {
			t.Fatalf("staging an update without a key: %v", err)
		}
		if _, err := svc.SetKey(info.ID, []string{"grp"}, false); errs.CodeOf(err) != errs.NoPrimaryKey {
			t.Fatalf("columns that are not unique need the risk accepted: %v", err)
		}
		withKey, err := svc.SetKey(info.ID, []string{"grp"}, true)
		if err != nil || withKey.Risk == "" {
			t.Fatalf("%+v %v", withKey, err)
		}
		// grp = 1 matches two rows: the preview says so and the commit refuses; grp = 2 matches one and works
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: vals("grp", 1), Set: vals("label", "changed")})
		pv, _ := svc.Preview(context.Background(), info.ID, ui)
		if pv.Ready || pv.Rows[0].Status != dataedit.StatusAmbiguous || *pv.Rows[0].Matches != 2 {
			t.Fatalf("%+v", pv.Rows[0])
		}
		if _, err := svc.Commit(context.Background(), dataedit.CommitRequest{EditID: info.ID, Caller: ui}); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("%v", err)
		}
		if n := b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl)+" WHERE label = 'changed'")[0][0].Int; n != 0 {
			t.Fatalf("no row may change, %d did", n)
		}
		// NULL in a chosen key column is found with IS NULL
		b.exec(t, "INSERT INTO "+b.id(tbl)+" VALUES (NULL, 'nul')")
		if _, err := svc.Unstage(info.ID, 0); err != nil {
			t.Fatal(err)
		}
		mustStage(t, info.ID,
			dataedit.Change{Op: dataedit.OpUpdate, Key: vals("grp", 2), Set: vals("label", "two")},
			dataedit.Change{Op: dataedit.OpUpdate, Key: vals("grp", nil), Set: vals("label", "was null")})
		commit(t, info.ID)
		if got := b.q(t, "SELECT label FROM "+b.id(tbl)+" WHERE grp IS NULL")[0][0].Text; got != "was null" {
			t.Fatalf("%q", got)
		}
	})
}

func TestUniqueNotNullKeyIsUsedWhenThereIsNoPrimaryKey(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.table(t, "de_unique", "CREATE TABLE {t} (code varchar(20) NOT NULL, other varchar(20), label varchar(20), UNIQUE (code), UNIQUE (other))")
		info := open(t, b, domain.ModeFull, tbl)
		if len(info.KeyColumns) != 1 || info.KeyColumns[0] != "code" || info.KeySource != "unique key" {
			t.Fatalf("a nullable unique column is no key, a NOT NULL one is: %+v", info)
		}
	})
}

func TestIdentityDefaultsAndGeneratedColumns(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		ddl := map[domain.Dialect]string{
			domain.DialectPostgres: "CREATE TABLE {t} (id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, name text DEFAULT 'dflt', always_id integer GENERATED ALWAYS AS IDENTITY)",
			domain.DialectMySQL:    "CREATE TABLE {t} (id bigint AUTO_INCREMENT PRIMARY KEY, name varchar(20) DEFAULT 'dflt', calc int GENERATED ALWAYS AS (7) VIRTUAL)",
			domain.DialectMariaDB:  "CREATE TABLE {t} (id bigint AUTO_INCREMENT PRIMARY KEY, name varchar(20) DEFAULT 'dflt', calc int GENERATED ALWAYS AS (7) VIRTUAL)",
			domain.DialectSQLite:   "CREATE TABLE {t} (id INTEGER PRIMARY KEY, name TEXT DEFAULT 'dflt', calc INTEGER GENERATED ALWAYS AS (7) VIRTUAL)",
		}[b.dialect]
		tbl := b.table(t, "de_ident", ddl)
		info := open(t, b, domain.ModeFull, tbl)
		// omitted id and name: the server fills them
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals()}, dataedit.Change{Op: dataedit.OpInsert, Set: vals("name", "given")})
		commit(t, info.ID)
		rows := b.q(t, "SELECT id, name FROM "+b.id(tbl)+" ORDER BY id")
		if len(rows) != 2 || rows[0][0].Int == 0 || rows[0][1].Text != "dflt" || rows[1][1].Text != "given" {
			t.Fatalf("%+v", rows)
		}
		// an update can ask for the default
		if b.dialect != domain.DialectSQLite {
			mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpUpdate, Key: map[string]json.RawMessage{"id": js(rows[1][0].Int)}, Set: map[string]json.RawMessage{"name": js(map[string]bool{"$default": true})}})
			commit(t, info.ID)
			if got := b.q(t, "SELECT name FROM "+b.id(tbl)+" WHERE id = "+rows[1][0].String())[0][0].Text; got != "dflt" {
				t.Fatalf("default: %q", got)
			}
		}
		// a computed column, and a PostgreSQL ALWAYS identity, cannot be set
		bad := "calc"
		if b.dialect == domain.DialectPostgres {
			bad = "always_id"
		}
		if _, err := svc.Stage(info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals(bad, 5)}); errs.CodeOf(err) != errs.InvalidArgument || !strings.Contains(err.Error(), bad) {
			t.Fatalf("%v", err)
		}
	})
}

func TestViewsAndMissingTablesAreRefused(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_base")
		b.exec(t, "DROP VIEW IF EXISTS "+b.id("de_view"), "CREATE VIEW "+b.id("de_view")+" AS SELECT id, name FROM "+b.id(tbl))
		t.Cleanup(func() { _ = b.execAll(context.Background(), "DROP VIEW IF EXISTS "+b.id("de_view")) })
		conn := b.connect(t, domain.ModeFull)
		if _, err := svc.Open(context.Background(), dataedit.OpenRequest{Connection: conn, Table: "de_view"}); errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("view: %v", err)
		}
		if _, err := svc.Open(context.Background(), dataedit.OpenRequest{Connection: conn, Table: "no_such_table"}); errs.CodeOf(err) != errs.NotFound {
			t.Errorf("missing: %v", err)
		}
		// a result that selects an expression is not a view of the table
		_, err := svc.Open(context.Background(), dataedit.OpenRequest{Connection: conn, SQL: "SELECT id, name FROM " + b.id(tbl) + " WHERE id > 0 ORDER BY id", Columns: []string{"id", "count"}})
		if errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("columns that are not the table's: %v", err)
		}
		if _, err := svc.Open(context.Background(), dataedit.OpenRequest{Connection: conn, SQL: "SELECT id, name FROM " + b.id(tbl) + " WHERE id > 0", Columns: []string{"id", "name"}}); err != nil {
			t.Errorf("a plain select resolves its table: %v", err)
		}
	})
}

func TestOddIdentifiers(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		name := `Odd "Table" with space`
		if b.dialect == domain.DialectMySQL || b.dialect == domain.DialectMariaDB {
			name = "Odd `Table` with space"
		}
		ddl := "CREATE TABLE {t} (" + b.id("select") + " integer NOT NULL PRIMARY KEY, " + b.id(`a"b`) + " varchar(20))"
		if b.dialect == domain.DialectMySQL || b.dialect == domain.DialectMariaDB {
			ddl = "CREATE TABLE {t} (" + b.id("select") + " integer NOT NULL PRIMARY KEY, " + b.id("a`b") + " varchar(20))"
		}
		tbl := b.table(t, name, ddl)
		info := open(t, b, domain.ModeFull, tbl)
		col := `a"b`
		if b.dialect == domain.DialectMySQL || b.dialect == domain.DialectMariaDB {
			col = "a`b"
		}
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals("select", 1, col, "v")},
			dataedit.Change{Op: dataedit.OpUpdate, Key: vals("select", 1), Set: vals(col, "w")})
		commit(t, info.ID)
		if got := b.q(t, "SELECT "+b.id(col)+" FROM "+b.id(tbl))[0][0].Text; got != "w" {
			t.Fatalf("%q", got)
		}
	})
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_apply")
		req := dataedit.ApplyRequest{OpenRequest: dataedit.OpenRequest{Connection: b.connect(t, domain.ModeFull), Table: tbl}, Caller: cli,
			Changes: []dataedit.Change{{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "n")}}, DryRun: true}
		res, err := svc.Apply(context.Background(), req)
		if err != nil || res.Commit != nil || !res.Preview.Ready {
			t.Fatalf("%+v %v", res, err)
		}
		if n := b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl))[0][0].Int; n != 0 {
			t.Fatal("a dry run wrote")
		}
		req.DryRun = false
		if _, err := svc.Apply(context.Background(), req); errs.CodeOf(err) != errs.NeedsApproval {
			t.Fatalf("the CLI needs --yes: %v", err)
		}
		req.Confirm = true
		if res, err = svc.Apply(context.Background(), req); err != nil || !res.Commit.Committed {
			t.Fatalf("%+v %v", res, err)
		}
	})
}

func TestCommitIsIdempotentAndHistoryHoldsNoValues(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_idem")
		info := open(t, b, domain.ModeFull, tbl)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "top-secret-value")})
		first := commit(t, info.ID)
		again := commit(t, info.ID)
		if !again.Committed || again.DurationMs != first.DurationMs {
			t.Fatalf("a repeated commit returns the stored result: %+v", again)
		}
		if n := b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl))[0][0].Int; n != 1 {
			t.Fatalf("written twice: %d", n)
		}
		list, _ := hist.List(context.Background(), queryFilter())
		for _, e := range list {
			if strings.Contains(e.SQL, "top-secret-value") {
				t.Fatalf("history holds a value: %q", e.SQL)
			}
		}
	})
}

func TestStageIsAtomicAndRejectsBadInput(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "de_bad")
		info := open(t, b, domain.ModeFull, tbl)
		good := dataedit.Change{Op: dataedit.OpInsert, Set: vals("id", 1, "name", "n")}
		cases := map[string]dataedit.Change{
			"unknown column":      {Op: dataedit.OpInsert, Set: vals("id", 2, "nope", 1)},
			"text for an integer": {Op: dataedit.OpInsert, Set: vals("id", 3, "name", "n", "qty", "twelve")},
			"fraction as integer": {Op: dataedit.OpInsert, Set: vals("id", 3, "name", "n", "qty", 1.5)},
			"NULL for NOT NULL":   {Op: dataedit.OpInsert, Set: vals("id", 4, "name", nil)},
			"bad bytes":           {Op: dataedit.OpInsert, Set: vals("id", 5, "name", "n", "data", "ff")},
			"bad json":            {Op: dataedit.OpInsert, Set: vals("id", 6, "name", "n", "doc", "{nope")},
			"key on insert":       {Op: dataedit.OpInsert, Key: vals("id", 1), Set: vals("name", "n")},
			"update without set":  {Op: dataedit.OpUpdate, Key: vals("id", 1)},
			"update without key":  {Op: dataedit.OpUpdate, Set: vals("name", "x")},
			"unknown op":          {Op: "merge", Set: vals("name", "x")},
		}
		if b.dialect == domain.DialectMariaDB {
			delete(cases, "bad json") // MariaDB's JSON is text with a check, so the server judges it
		}
		for name, ch := range cases {
			if _, err := svc.Stage(info.ID, good, ch); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		if got, _ := svc.Get(info.ID); len(got.Changes) != 0 {
			t.Fatalf("a bad batch must stage nothing, %d staged", len(got.Changes))
		}
	})
}
