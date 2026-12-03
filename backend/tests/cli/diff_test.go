package cli_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"

	_ "modernc.org/sqlite"
)

func diffWorld(t *testing.T) *cli.Services {
	t.Helper()
	mk := func(script string) string {
		path := filepath.Join(t.TempDir(), "d.db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.Exec(script); err != nil {
			t.Fatal(err)
		}
		return path
	}
	src := mk(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL, nick TEXT);
		CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users (id));
		CREATE VIEW v_posts AS SELECT id FROM posts;`)
	dst := mk(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);
		CREATE TABLE old_stuff (id INTEGER PRIMARY KEY);`)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), app.Registry(), &testkit.SeqIDs{}, time.Now)
	for name, c := range map[string]struct {
		path string
		mode domain.AccessMode
	}{"src": {src, domain.ModeFull}, "dst": {dst, domain.ModeAsk}} {
		if _, err := conns.Save(t.Context(), conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "sqlite", Database: c.path, Mode: c.mode}}); err != nil {
			t.Fatal(err)
		}
	}
	return &cli.Services{Connections: conns}
}

func TestDiffCompareAndPlan(t *testing.T) {
	svc := diffWorld(t)
	for _, c := range []struct {
		golden string
		args   []string
	}{
		{"diff_compare_human", []string{"diff", "compare", "src", "dst"}},
		{"diff_compare_json", []string{"diff", "compare", "src", "dst", "--json"}},
		{"diff_plan_human", []string{"diff", "plan", "src", "dst"}},
		{"diff_plan_json", []string{"diff", "plan", "src", "dst", "--json", "--item", "table:old_stuff"}},
		{"diff_plan_reverse_sql", []string{"diff", "plan", "src", "dst", "--direction", "to-source", "--sql"}},
	} {
		out, errOut, code := runWith(t, svc, "", c.args...)
		if code != 0 {
			t.Fatalf("%v: %d\n%s\n%s", c.args, code, out, errOut)
		}
		golden(t, c.golden, scrub(out))
	}
	// identical, an unknown key and a bad direction
	out, _, code := runWith(t, svc, "", "diff", "compare", "src", "src")
	if code != 0 || !strings.Contains(out, "The schemas are the same") {
		t.Fatalf("self: %d %s", code, out)
	}
	if _, errOut, code := runWith(t, svc, "", "diff", "plan", "src", "dst", "--item", "table:ghost"); code == 0 || !strings.Contains(errOut, "NOT_FOUND") {
		t.Fatalf("unknown item: %d %s", code, errOut)
	}
	if _, errOut, code := runWith(t, svc, "", "diff", "plan", "src", "dst", "--direction", "up"); code == 0 || !strings.Contains(errOut, "INVALID_ARGUMENT") {
		t.Fatalf("direction: %d %s", code, errOut)
	}
}
