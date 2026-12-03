package cli_test

import (
	"strings"
	"testing"
)

func TestDataGenerateGolden(t *testing.T) {
	r := newXferRig(t)
	r.must(t, "sql", "query", "main", "--sql",
		"CREATE TABLE shop (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE, status TEXT NOT NULL CHECK (status IN ('new','paid')), qty INTEGER, note TEXT); "+
			"CREATE TABLE line (shop_id INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (shop_id, n), FOREIGN KEY (shop_id) REFERENCES shop(id))",
		"--allow-write", "--yes", "--json")

	golden(t, "datagen_dry_run_human", r.step(t, 0, "data", "generate", "main", "--table", "shop", "--rows", "50", "--seed", "7", "--dry-run", "--rule", "qty=int:1..9"))
	golden(t, "datagen_dry_run_json", r.step(t, 0, "data", "generate", "main", "--table", "shop", "--rows", "50", "--seed", "7", "--dry-run", "--null-ratio", "0", "--json"))
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from shop", "--json"); !strings.Contains(n, `"rows":[[0]]`) {
		t.Errorf("a dry run wrote rows: %s", n)
	}
	// A real run needs --yes; a read-only connection refuses it.
	golden(t, "datagen_needs_approval", r.step(t, 4, "data", "generate", "main", "--table", "shop", "--rows", "5", "--json"))
	golden(t, "datagen_read_only", r.step(t, 4, "data", "generate", "ro", "--table", "shop", "--rows", "5", "--yes", "--json"))
	golden(t, "datagen_run_human", r.step(t, 0, "data", "generate", "main", "--table", "shop", "--rows", "50", "--seed", "7", "--yes"))
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n, count(distinct email) as e from shop", "--json"); !strings.Contains(n, `[[50,50]]`) {
		t.Errorf("rows: %s", n)
	}
	golden(t, "datagen_child_json", r.step(t, 0, "data", "generate", "main", "--table", "line", "--rows", "30", "--seed", "1", "--yes", "--json"))
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from line l join shop s on s.id = l.shop_id", "--json"); !strings.Contains(n, `[[30]]`) {
		t.Errorf("child rows: %s", n)
	}
	golden(t, "datagen_bad_rows", r.step(t, 2, "data", "generate", "main", "--table", "shop", "--rows", "0", "--json"))
	golden(t, "datagen_bad_rule", r.step(t, 2, "data", "generate", "main", "--table", "shop", "--rows", "5", "--rule", "qty", "--json"))
	golden(t, "datagen_unknown_column", r.step(t, 2, "data", "generate", "main", "--table", "shop", "--rows", "5", "--rule", "nope=word", "--json"))
	r.step(t, 5, "data", "generate", "main", "--table", "ghost", "--rows", "5", "--json")
	r.step(t, 2, "data", "generate", "--table", "shop", "--rows", "5", "--json")
}
