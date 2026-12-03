package transfer_test

import (
	"path/filepath"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/transfer"
)

func TestSmokeSQLite(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.sql(`CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT, score REAL, note TEXT)`)
	r.sql(`INSERT INTO people VALUES (1,'Ada',1.5,'hello, "world"'),(2,'Bob',NULL,''),(3,'=cmd',2.25,'line1
line2')`)
	out := filepath.Join(t.TempDir(), "p.csv")
	tk := r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatCSV, Path: out, Options: transfer.ExportOptions{NoSafePrefix: true}})
	t.Logf("%s\n%s", readFile(t, out), tk.Result)
	r.imp(transfer.ImportSpec{Table: "people2", Create: true, Path: out})
	t.Log(r.sql(`SELECT * FROM people2`))
	t.Log(r.sql(`SELECT sql FROM sqlite_master WHERE name='people2'`))
}
