package sqlite_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
	"github.com/codecollab-co/dbview/driver/sqlite"
)

func TestContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "contract.db")
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE ` + contract.Table + ` (a INTEGER NOT NULL, b TEXT NOT NULL, PRIMARY KEY (b, a));
		INSERT INTO ` + contract.Table + ` VALUES (1, 'one'), (2, 'two')`)
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	contract.Run(t, contract.Harness{
		Open: func(t *testing.T, readOnly bool) driver.Session {
			return open(t, cfg(path, readOnly))
		},
		Stream100k: hundredK, Huge: huge, Slow: slow, Product: "SQLite",
		OpenMissing: func(t *testing.T) error {
			missing := filepath.Join(t.TempDir(), "missing.db")
			_, err := sqlite.Driver{}.Open(context.Background(), cfg(missing, true))
			if _, statErr := os.Stat(missing); statErr == nil {
				t.Error("a read-only open created the file")
			}
			return err
		},
		Unsupported: map[contract.Feature]string{
			contract.NaN:      "SQLite stores NaN as NULL",
			contract.Comments: "SQLite has no COMMENT ON and keeps no comments",
			contract.KeyIndex: "an INTEGER PRIMARY KEY is the rowid and has no index of its own",
		},
	})
}
