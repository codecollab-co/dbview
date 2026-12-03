package cli_test

import (
	"regexp"
	"strings"
	"testing"
)

var (
	historyTime = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)
	historyMs   = regexp.MustCompile(`(?m)^(\S+ +\S+ +\S+ +\S+ +)\d+( )`)
	historyGap  = regexp.MustCompile(` {2,}`) // the table is padded to its widest cell, and the milliseconds differ per machine
)

// `ddl apply` writes the statements it runs to the same history as `sql query`.
func TestDDLApplyIsRecordedInTheHistory(t *testing.T) {
	r := newAttachedRig(t)
	steps := [][]string{
		{"connections", "create", "--name", "main", "--type", "sqlite", "--database", r.home + "/data.db", "--mode", "full"},
		{"sql", "query", "main", "--sql", "CREATE TABLE doomed (id INTEGER PRIMARY KEY)", "--allow-write", "--yes"},
	}
	for _, args := range steps {
		if out, code := r.run(t, "", args...); code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, code, out)
		}
	}
	if out, code := r.run(t, "", "ddl", "apply", "main", "--action", "drop-table", "--name", "doomed", "--yes", "--json"); code != 0 {
		t.Fatalf("ddl apply: exit %d\n%s", code, out)
	}
	out, code := r.run(t, "", "history", "list", "--connection", "main")
	if code != 0 || !strings.Contains(out, "DROP TABLE") {
		t.Fatalf("the schema change is not in the history: exit %d\n%s", code, out)
	}
	out = historyTime.ReplaceAllString(out, "<time>")
	out = historyMs.ReplaceAllString(out, "${1}0${2}")
	out = historyGap.ReplaceAllString(out, "  ")
	golden(t, "ddl_apply_history_human", out)
}
